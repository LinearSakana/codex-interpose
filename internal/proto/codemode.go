package proto

import (
	"google.golang.org/protobuf/encoding/protowire"
)

// Lightweight, forward-compatible wire-format helpers for codex.code_mode.v1.
// Unknown fields are always preserved verbatim during mutations.

type SessionEventInfo struct {
	Event                 string `json:"event"`
	SessionID             string `json:"session_id,omitempty"`
	ExecutionID           string `json:"execution_id,omitempty"`
	CellID                string `json:"cell_id,omitempty"`
	InvocationID          string `json:"invocation_id,omitempty"`
	NotificationID        string `json:"notification_id,omitempty"`
	Text                  string `json:"text,omitempty"`
	FinalToolCallSequence uint64 `json:"final_tool_call_sequence,omitempty"`
}

func DecodeSessionEvent(data []byte) SessionEventInfo {
	var info SessionEventInfo
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if typ != protowire.BytesType {
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				break
			}
			b = b[m:]
			continue
		}
		v, m := protowire.ConsumeBytes(b)
		if m < 0 {
			break
		}
		b = b[m:]
		switch num {
		case 1:
			info.Event = "SessionOpened"
			info.SessionID = extractStringField(v, 1)
		case 2:
			info.Event = "ToolCallCancelled"
			info.InvocationID = extractStringField(v, 1)
		case 3:
			info.Event = "Notification"
			info.NotificationID = extractStringField(v, 1)
			info.ExecutionID = extractStringField(v, 2)
			info.CellID = extractStringField(v, 3)
			info.Text = extractStringField(v, 5)
		case 4:
			info.Event = "NotificationCancelled"
			info.NotificationID = extractStringField(v, 1)
		case 5:
			info.Event = "CellClosed"
			info.ExecutionID = extractStringField(v, 1)
			info.CellID = extractStringField(v, 2)
			info.FinalToolCallSequence = extractVarintField(v, 3)
		case 6:
			info.Event = "StreamHeartbeat"
		}
	}
	return info
}

func extractVarintField(data []byte, target protowire.Number) uint64 {
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == target && typ == protowire.VarintType {
			v, m := protowire.ConsumeVarint(b)
			if m >= 0 {
				return v
			}
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			break
		}
		b = b[m:]
	}
	return 0
}

type ContentItem struct {
	Kind     string `json:"kind"` // "text", "image", "audio", "unknown"
	Text     string `json:"text,omitempty"`
	ImageURL string `json:"image_url,omitempty"`
	AudioURL string `json:"audio_url,omitempty"`
	Raw      []byte `json:"-"`
}

type ExecuteReqInfo struct {
	SessionID       string `json:"session_id,omitempty"`
	ExecutionID     string `json:"execution_id,omitempty"`
	ToolCallID      string `json:"tool_call_id,omitempty"`
	Source          string `json:"source,omitempty"`
	EnabledToolsCnt int    `json:"enabled_tools_count,omitempty"`
}

type OutcomeInfo struct {
	CellID       string        `json:"cell_id,omitempty"`
	State        string        `json:"state,omitempty"` // "yielded", "terminated", "completed"
	ErrorText    string        `json:"error_text,omitempty"`
	DurationNS   uint64        `json:"duration_ns,omitempty"`
	ContentItems []ContentItem `json:"content_items,omitempty"`
}

type ToolCallInfo struct {
	SessionID    string `json:"session_id,omitempty"`
	ExecutionID  string `json:"execution_id,omitempty"`
	CellID       string `json:"cell_id,omitempty"`
	InvocationID string `json:"invocation_id,omitempty"`
	ToolName     string `json:"tool_name,omitempty"`
	Namespace    string `json:"namespace,omitempty"`
	InputJSON    string `json:"input_json,omitempty"`
	Sequence     uint64 `json:"sequence,omitempty"`
	IsHeartbeat  bool   `json:"is_heartbeat,omitempty"`
}

type CompleteToolCallInfo struct {
	SessionID    string `json:"session_id,omitempty"`
	InvocationID string `json:"invocation_id,omitempty"`
	Succeeded    bool   `json:"succeeded"`
	OutputJSON   string `json:"output_json,omitempty"`
	FailedMsg    string `json:"failed_msg,omitempty"`
}

func DecodeExecuteRequest(data []byte) ExecuteReqInfo {
	var info ExecuteReqInfo
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.SessionID = v
			b = b[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.ExecutionID = v
			b = b[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.ToolCallID = v
			b = b[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.Source = v
			b = b[m:]
		case num == 5 && typ == protowire.BytesType:
			_, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			info.EnabledToolsCnt++
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return info
			}
			b = b[m:]
		}
	}
	return info
}

func DecodeToolCall(data []byte) ToolCallInfo {
	var info ToolCallInfo
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.SessionID = v
			b = b[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.ExecutionID = v
			b = b[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.CellID = v
			b = b[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.InvocationID = v
			b = b[m:]
		case num == 6 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			info.ToolName = extractStringField(v, 1)
			info.Namespace = extractStringField(v, 2)
			b = b[m:]
		case num == 8 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			info.InputJSON = string(v)
			b = b[m:]
		case num == 9 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return info
			}
			info.Sequence = v
			b = b[m:]
		case num == 11 && typ == protowire.BytesType:
			info.IsHeartbeat = true
			_, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return info
			}
			b = b[m:]
		}
	}
	return info
}

func DecodeCompleteToolCallRequest(data []byte) CompleteToolCallInfo {
	var info CompleteToolCallInfo
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.SessionID = v
			b = b[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.InvocationID = v
			b = b[m:]
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			info.Succeeded = true
			info.OutputJSON = extractStringField(v, 1)
			b = b[m:]
		case num == 4 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			info.Succeeded = false
			info.FailedMsg = extractStringField(v, 1)
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return info
			}
			b = b[m:]
		}
	}
	return info
}

// MutateCompleteToolCallOutput replaces ToolCallSucceeded.output_json (field 3 -> field 1)
// while preserving all other fields verbatim.
func MutateCompleteToolCallOutput(data []byte, transform func(outputJSON []byte) ([]byte, bool)) ([]byte, bool) {
	var out []byte
	changed := false
	b := data
	for len(b) > 0 {
		start := b
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return data, false
		}
		b = b[n:]
		if num == 3 && typ == protowire.BytesType {
			succBytes, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return data, false
			}
			b = b[m:]
			newSucc, ok := replaceBytesField(succBytes, 1, transform)
			if ok {
				changed = true
				out = protowire.AppendTag(out, 3, protowire.BytesType)
				out = protowire.AppendBytes(out, newSucc)
			} else {
				out = append(out, start[:n+m]...)
			}
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return data, false
		}
		b = b[m:]
		out = append(out, start[:n+m]...)
	}
	if !changed {
		return data, false
	}
	return out, true
}

func DecodeExecutionOutcome(data []byte) OutcomeInfo {
	var info OutcomeInfo
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeString(b)
			if m < 0 {
				return info
			}
			info.CellID = v
			b = b[m:]
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			info.ContentItems = append(info.ContentItems, decodeContentItem(v))
			b = b[m:]
		case num == 3 && typ == protowire.BytesType:
			info.State = "yielded"
			_, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			b = b[m:]
		case num == 4 && typ == protowire.BytesType:
			info.State = "terminated"
			_, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			b = b[m:]
		case num == 5 && typ == protowire.BytesType:
			info.State = "completed"
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return info
			}
			info.ErrorText = extractStringField(v, 1)
			b = b[m:]
		case num == 6 && typ == protowire.VarintType:
			v, m := protowire.ConsumeVarint(b)
			if m < 0 {
				return info
			}
			info.DurationNS = v
			b = b[m:]
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return info
			}
			b = b[m:]
		}
	}
	return info
}

// ExtractExecuteEventOutcome returns (outcomeBytes, isOutcome, isStarted).
func ExtractExecuteEventOutcome(data []byte) ([]byte, bool, bool) {
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == 1 && typ == protowire.BytesType {
			return nil, false, true
		}
		if num == 2 && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(b)
			if m >= 0 {
				return v, true, false
			}
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			break
		}
		b = b[m:]
	}
	return nil, false, false
}

// IsMissingCell distinguishes the two WaitResponse branches even when the
// nested outcome has the same state and text in both.
func IsMissingCell(data []byte) bool {
	for len(data) > 0 {
		n, typ, k := protowire.ConsumeField(data)
		if k < 0 {
			return false
		}
		if typ == protowire.BytesType && (n == 1 || n == 2) {
			return n == 2
		}
		data = data[k:]
	}
	return false
}

// ExtractWaitResponseOutcome returns (outcomeBytes, ok) for live_cell (1) or missing_cell (2).
func ExtractWaitResponseOutcome(data []byte) ([]byte, bool) {
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if (num == 1 || num == 2) && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(b)
			if m >= 0 {
				return v, true
			}
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			break
		}
		b = b[m:]
	}
	return nil, false
}

// MutateExecuteEventOutcome applies transform to ExecutionOutcome (field 2 of ExecuteEvent).
func MutateExecuteEventOutcome(data []byte, transform func(items []ContentItem) ([]ContentItem, bool)) ([]byte, bool) {
	return mutateOutcomeField(data, func(num protowire.Number) bool { return num == 2 }, transform)
}

// MutateWaitResponseOutcome applies transform to ExecutionOutcome (field 1 or 2 of WaitResponse).
func MutateWaitResponseOutcome(data []byte, transform func(items []ContentItem) ([]ContentItem, bool)) ([]byte, bool) {
	return mutateOutcomeField(data, func(num protowire.Number) bool { return num == 1 || num == 2 }, transform)
}

func mutateOutcomeField(data []byte, matchField func(protowire.Number) bool, transform func(items []ContentItem) ([]ContentItem, bool)) ([]byte, bool) {
	var out []byte
	changed := false
	b := data
	for len(b) > 0 {
		start := b
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return data, false
		}
		b = b[n:]
		if matchField(num) && typ == protowire.BytesType {
			outcomeBytes, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return data, false
			}
			b = b[m:]
			newOutcome, ok := mutateExecutionOutcomeItems(outcomeBytes, transform)
			if ok {
				changed = true
				out = protowire.AppendTag(out, num, protowire.BytesType)
				out = protowire.AppendBytes(out, newOutcome)
			} else {
				out = append(out, start[:n+m]...)
			}
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return data, false
		}
		b = b[m:]
		out = append(out, start[:n+m]...)
	}
	if !changed {
		return data, false
	}
	return out, true
}

func mutateExecutionOutcomeItems(data []byte, transform func(items []ContentItem) ([]ContentItem, bool)) ([]byte, bool) {
	info := DecodeExecutionOutcome(data)
	newItems, ok := transform(info.ContentItems)
	if !ok {
		return data, false
	}

	// Rebuild ExecutionOutcome preserving all non-content_items fields verbatim
	var out []byte
	b := data
	for len(b) > 0 {
		start := b
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return data, false
		}
		b = b[n:]
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return data, false
		}
		b = b[m:]
		if num == 2 && typ == protowire.BytesType {
			continue // replace content_items below
		}
		out = append(out, start[:n+m]...)
	}
	for _, item := range newItems {
		encoded := encodeContentItem(item)
		out = protowire.AppendTag(out, 2, protowire.BytesType)
		out = protowire.AppendBytes(out, encoded)
	}
	return out, true
}

func decodeContentItem(data []byte) ContentItem {
	item := ContentItem{Kind: "unknown", Raw: append([]byte(nil), data...)}
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		switch {
		case num == 1 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m >= 0 {
				item.Kind = "text"
				item.Text = extractStringField(v, 1)
				b = b[m:]
			}
		case num == 2 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m >= 0 {
				item.Kind = "image"
				item.ImageURL = extractStringField(v, 1)
				b = b[m:]
			}
		case num == 3 && typ == protowire.BytesType:
			v, m := protowire.ConsumeBytes(b)
			if m >= 0 {
				item.Kind = "audio"
				item.AudioURL = extractStringField(v, 1)
				b = b[m:]
			}
		default:
			m := protowire.ConsumeFieldValue(num, typ, b)
			if m < 0 {
				return item
			}
			b = b[m:]
		}
	}
	return item
}

func encodeContentItem(item ContentItem) []byte {
	if item.Kind == "text" {
		// Preserve extension fields at both levels, including for text
		// siblings of a changed block. An empty proto3 string can be absent.
		if len(item.Raw) > 0 {
			ci, ok := replaceBytesField(item.Raw, 1, func(tc []byte) ([]byte, bool) {
				if extractStringField(tc, 1) == item.Text {
					return tc, false
				}
				if next, replaced := RewriteStringField(tc, 1, item.Text); replaced {
					return next, true
				}
				next := protowire.AppendTag(append([]byte(nil), tc...), 1, protowire.BytesType)
				return protowire.AppendString(next, item.Text), true
			})
			if ok {
				return ci
			}
			return item.Raw
		}
		var tc []byte
		tc = protowire.AppendTag(tc, 1, protowire.BytesType)
		tc = protowire.AppendString(tc, item.Text)
		var ci []byte
		ci = protowire.AppendTag(ci, 1, protowire.BytesType)
		ci = protowire.AppendBytes(ci, tc)
		return ci
	}
	// Preserve non-text items (image, audio, unknown) losslessly
	return item.Raw
}

func extractStringField(data []byte, target protowire.Number) string {
	b := data
	for len(b) > 0 {
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			break
		}
		b = b[n:]
		if num == target && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(b)
			if m >= 0 {
				return string(v)
			}
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			break
		}
		b = b[m:]
	}
	return ""
}

func replaceBytesField(data []byte, target protowire.Number, transform func([]byte) ([]byte, bool)) ([]byte, bool) {
	var out []byte
	changed := false
	b := data
	for len(b) > 0 {
		start := b
		num, typ, n := protowire.ConsumeTag(b)
		if n < 0 {
			return data, false
		}
		b = b[n:]
		if num == target && typ == protowire.BytesType {
			v, m := protowire.ConsumeBytes(b)
			if m < 0 {
				return data, false
			}
			b = b[m:]
			nv, ok := transform(v)
			if ok {
				changed = true
				out = protowire.AppendTag(out, target, protowire.BytesType)
				out = protowire.AppendBytes(out, nv)
			} else {
				out = append(out, start[:n+m]...)
			}
			continue
		}
		m := protowire.ConsumeFieldValue(num, typ, b)
		if m < 0 {
			return data, false
		}
		b = b[m:]
		out = append(out, start[:n+m]...)
	}
	return out, changed
}

// ExtractStringField returns the string value of the first matching protobuf string field.
func ExtractStringField(data []byte, fieldNum int32) string {
	return extractStringField(data, protowire.Number(fieldNum))
}

// RewriteStringField replaces a top-level protobuf string field in place while preserving all other fields.
func RewriteStringField(data []byte, fieldNum int32, newVal string) ([]byte, bool) {
	return replaceBytesField(data, protowire.Number(fieldNum), func(old []byte) ([]byte, bool) {
		if string(old) == newVal {
			return old, false
		}
		return []byte(newVal), true
	})
}
