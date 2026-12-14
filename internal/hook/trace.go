package hook

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"

	"codex-interpose/internal/filter"
	"codex-interpose/internal/proto"
)

// Per-session index for opt-in cache hits only. Global tracing can be
// disabled. Neither raw payloads nor previews are duplicated in this file.
func indexCached(dir string, ev TraceEvent) error {
	d := *ev.Hook
	d.Preview = ""
	ev.Hook = &d
	ev.Decoded = nil
	ev.RawBase64 = ""
	f, err := os.OpenFile(filepath.Join(dir, "trajectory.jsonl"), os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	err = json.NewEncoder(f).Encode(ev)
	closeErr := f.Close()
	if err != nil {
		return err
	}
	return closeErr
}

// The ordinary diagnostic trace is not a second copy of the cache/tape.
// Bound the text of each message and omit media bytes from the observer.
func tracePreview(decoded any) any {
	const maxBytes = 8192
	switch d := decoded.(type) {
	case proto.ExecuteReqInfo:
		d.Source = filter.Preview(d.Source, maxBytes)
		return d
	case proto.SessionEventInfo:
		d.Text = filter.Preview(d.Text, maxBytes)
		return d
	case proto.ToolCallInfo:
		d.InputJSON = filter.Preview(d.InputJSON, maxBytes)
		return d
	case proto.CompleteToolCallInfo:
		d.OutputJSON = filter.Preview(d.OutputJSON, maxBytes)
		d.FailedMsg = filter.Preview(d.FailedMsg, maxBytes)
		return d
	case proto.OutcomeInfo:
		remaining := maxBytes
		for i, it := range d.ContentItems {
			switch it.Kind {
			case "image":
				d.ContentItems[i].ImageURL = fmt.Sprintf("[image · %d B]", len(it.ImageURL))
			case "audio":
				d.ContentItems[i].AudioURL = fmt.Sprintf("[audio · %d B]", len(it.AudioURL))
			case "text":
				d.ContentItems[i].Text = filter.Preview(it.Text, remaining)
				remaining = max(0, remaining-len(it.Text))
			}
		}
		d.ErrorText = filter.Preview(d.ErrorText, maxBytes)
		return d
	}
	return decoded
}
