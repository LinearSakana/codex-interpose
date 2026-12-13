package hook

import (
	"context"

	"codex-interpose/internal/proto"
)

// Interceptor is the extension point for observing or transforming tool outputs
// flowing between Codex Core and Code Mode Host.
//
// Implementations may mutate:
//   - OnRawToolOutput: raw tool output JSON in CompleteToolCall (Core -> Host, before JS runtime)
//   - OnExecutionOutcome: final ContentItems in Execute/Wait/Terminate (Host -> Core, entering model context)
type Interceptor interface {
	OnRawToolOutput(ctx context.Context, info proto.CompleteToolCallInfo, outputJSON []byte) (modified []byte, changed bool)
	OnExecutionOutcome(ctx context.Context, rpc string, info proto.OutcomeInfo, items []proto.ContentItem) (modified []proto.ContentItem, changed bool)
}

// Chain runs multiple Interceptors in order.
type Chain []Interceptor

func (c Chain) OnRawToolOutput(ctx context.Context, info proto.CompleteToolCallInfo, outputJSON []byte) ([]byte, bool) {
	cur := outputJSON
	anyChanged := false
	for _, ic := range c {
		if next, ok := ic.OnRawToolOutput(ctx, info, cur); ok {
			cur = next
			anyChanged = true
		}
	}
	return cur, anyChanged
}

func (c Chain) OnExecutionOutcome(ctx context.Context, rpc string, info proto.OutcomeInfo, items []proto.ContentItem) ([]proto.ContentItem, bool) {
	cur := items
	anyChanged := false
	for _, ic := range c {
		if next, ok := ic.OnExecutionOutcome(ctx, rpc, info, cur); ok {
			cur = next
			anyChanged = true
		}
	}
	return cur, anyChanged
}

// SuffixInterceptor is a minimal built-in interceptor (used for smoke tests / debugging)
// that appends a fixed string to every TextContent item in ExecutionOutcome.
type SuffixInterceptor struct {
	Suffix string
}

func (s SuffixInterceptor) OnRawToolOutput(_ context.Context, _ proto.CompleteToolCallInfo, outputJSON []byte) ([]byte, bool) {
	return outputJSON, false
}

func (s SuffixInterceptor) OnExecutionOutcome(_ context.Context, _ string, _ proto.OutcomeInfo, items []proto.ContentItem) ([]proto.ContentItem, bool) {
	if s.Suffix == "" || len(items) == 0 {
		return items, false
	}
	out := make([]proto.ContentItem, len(items))
	changed := false
	for i, it := range items {
		if it.Kind == "text" {
			it.Text += s.Suffix
			changed = true
		}
		out[i] = it
	}
	return out, changed
}
