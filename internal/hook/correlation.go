package hook

import (
	"slices"
	"sync"

	"codex-interpose/internal/filter"
	"codex-interpose/internal/proto"
)

// Session, execution, cell and invocation IDs belong to independent
// streams. Never infer ownership from arrival order, JS text or the last
// tool. A cell can yield many times and CellClosed can precede its outcome.
type correlation struct {
	mu       sync.Mutex
	sessions map[string]*session
}

type session struct {
	executions map[string]*execution
	cells      map[string]string
	pending    map[string]invocation
}

type execution struct {
	source, cell string
	tools        []string
	failed       bool
}

type invocation struct{ execution, tool string }

func (c *correlation) drop(id string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	delete(c.sessions, id)
}

func (c *correlation) request(rpc string, b []byte) filter.Meta {
	m := filter.Meta{RPC: rpc}
	switch rpc {
	case "OpenSession", "GetProcessMetrics":
		return m
	case "Execute":
		req := proto.DecodeExecuteRequest(b)
		m.Session, m.Execution, m.Source = req.SessionID, req.ExecutionID, req.Source
	case "Wait", "Terminate":
		m.Session, m.Cell = proto.ExtractStringField(b, 1), proto.ExtractStringField(b, 2)
	case "CompleteToolCall":
		raw := proto.DecodeCompleteToolCallRequest(b)
		m.Session, m.Invocation, m.Failed = raw.SessionID, raw.InvocationID, !raw.Succeeded || filter.FailedResult(raw.OutputJSON)
		m.Stage = "raw"
	case "SubscribeToToolCalls", "CloseSession", "AcknowledgeNotification", "CancelWait", "YieldObservation":
		m.Session = proto.ExtractStringField(b, 1)
	default:
		return m
	}
	if m.Session == "" {
		return m
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.sessions == nil {
		c.sessions = map[string]*session{}
	}
	s := c.sessions[m.Session]
	if s == nil && rpc == "Execute" {
		s = &session{map[string]*execution{}, map[string]string{}, map[string]invocation{}}
		c.sessions[m.Session] = s
	}
	if s == nil {
		return m
	}
	switch rpc {
	case "Execute":
		if m.Execution != "" {
			s.executions[m.Execution] = &execution{source: m.Source}
		}
	case "CompleteToolCall":
		inv, ok := s.pending[m.Invocation]
		if !ok {
			return m
		}
		delete(s.pending, m.Invocation)
		m.Execution = inv.execution
		if inv.tool != "" {
			m.Tools = []string{inv.tool}
		}
		if x := s.executions[m.Execution]; x != nil {
			x.failed = x.failed || m.Failed
			m.Cell, m.Source = x.cell, x.source
		}
	case "Wait", "Terminate":
		m.Execution = s.cells[m.Cell]
	}
	return m
}

func (c *correlation) response(m filter.Meta, b []byte) filter.Meta {
	var tool string
	switch m.RPC {
	case "OpenSession":
		ev := proto.DecodeSessionEvent(b)
		if ev.SessionID != "" {
			m.Session = ev.SessionID
		}
		m.Execution, m.Cell, m.Invocation = ev.ExecutionID, ev.CellID, ev.InvocationID
	case "SubscribeToToolCalls":
		tc := proto.DecodeToolCall(b)
		if tc.IsHeartbeat {
			return m
		}
		m.Session, m.Execution, m.Cell, m.Invocation = tc.SessionID, tc.ExecutionID, tc.CellID, tc.InvocationID
		tool = tc.ToolName
		if tc.Namespace != "" {
			tool = tc.Namespace + "." + tool
		}
		m.Tools = []string{tool}
	case "Execute", "Wait", "Terminate":
		var outcome []byte
		var ok bool
		if m.RPC == "Execute" {
			var started bool
			outcome, ok, started = proto.ExtractExecuteEventOutcome(b)
			if started {
				st := []byte(proto.ExtractStringField(b, 1))
				m.Cell = proto.ExtractStringField(st, 2)
			}
		} else {
			outcome, ok = proto.ExtractWaitResponseOutcome(b)
		}
		if ok {
			info := proto.DecodeExecutionOutcome(outcome)
			m.Stage, m.State = "outcome", info.State
			m.Failed = info.ErrorText != "" || info.State == "terminated" || info.State == ""
			if m.RPC != "Execute" && proto.IsMissingCell(b) {
				m.State = "missing_cell"
				m.Failed = true
			}
			if info.CellID != "" {
				m.Cell = info.CellID
			}
		}
	default:
		m.Stage = ""
		return m
	}
	c.mu.Lock()
	defer c.mu.Unlock()
	s := c.sessions[m.Session]
	if s == nil {
		return m
	}
	if m.RPC == "OpenSession" && m.Invocation != "" {
		delete(s.pending, m.Invocation)
	}
	if m.Execution == "" {
		m.Execution = s.cells[m.Cell]
	}
	x := s.executions[m.Execution]
	if x == nil {
		return m
	}
	if m.Cell != "" {
		x.cell = m.Cell
		s.cells[m.Cell] = m.Execution
	}
	if tool != "" {
		if m.Invocation != "" {
			s.pending[m.Invocation] = invocation{m.Execution, tool}
		}
		if !slices.Contains(x.tools, tool) {
			x.tools = append(x.tools, tool)
		}
	} else {
		m.Tools = slices.Clone(x.tools)
	}
	m.Source = x.source
	if m.Stage == "outcome" {
		m.Failed = m.Failed || x.failed
		if m.State != "yielded" {
			delete(s.executions, m.Execution)
			delete(s.cells, x.cell)
			for id, inv := range s.pending {
				if inv.execution == m.Execution {
					delete(s.pending, id)
				}
			}
		}
	}
	return m
}
