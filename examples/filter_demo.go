//go:build ignore

// Generates synthetic protocol traffic for interpose-replay. It never runs
// the example commands or contacts Codex.
package main

import (
	"encoding/json"
	"flag"
	"fmt"
	"strings"

	"codex-interpose/internal/tape"
	"google.golang.org/protobuf/encoding/protowire"
)

const base = "/codex.code_mode.v1.CodeModeHost/"

func field(n protowire.Number, v string) string {
	return string(protowire.AppendString(protowire.AppendTag(nil, n, protowire.BytesType), v))
}
func main() {
	dest := flag.String("out", "scratch/demo.tape.jsonl", "synthetic tape path")
	flag.Parse()
	rec, err := tape.NewRecorder(*dest)
	if err != nil {
		panic(err)
	}
	start := func(rpc, request string) int64 {
		id := rec.NextStreamID()
		rec.RecordOpen(id, base+rpc)
		rec.RecordFrame(id, base+rpc, tape.DirCoreToHost, []byte(request))
		return id
	}
	reply := func(id int64, rpc, response string) {
		rec.RecordFrame(id, base+rpc, tape.DirHostToCore, []byte(response))
	}
	closeStream := func(id int64, rpc string) { rec.RecordClose(id, base+rpc, 200, "0", "") }
	sid := "demo-project"
	session := field(1, sid)
	opened := start("OpenSession", "")
	reply(opened, "OpenSession", field(1, session))
	sub := start("SubscribeToToolCalls", session)
	run := func(cell, tool, source, raw string) {
		exec, inv := "demo-"+cell, "tool-"+cell
		id := start("Execute", session+field(2, exec)+field(3, "call-"+cell)+field(4, source))
		reply(id, "Execute", field(1, field(1, exec)+field(2, cell)))
		if tool != "" {
			reply(sub, "SubscribeToToolCalls", session+field(2, exec)+field(3, cell)+field(4, inv)+field(6, field(1, tool))+field(8, "{}"))
			complete := start("CompleteToolCall", session+field(2, inv)+field(3, field(1, raw)))
			reply(complete, "CompleteToolCall", "")
			closeStream(complete, "CompleteToolCall")
		}
		reply(opened, "OpenSession", field(5, field(1, exec)+field(2, cell)))
		reply(id, "Execute", field(2, field(1, cell)+field(2, field(1, field(1, raw)))+field(5, "")))
		closeStream(id, "Execute")
	}
	run("1", "write_stdin", "text(await tools.write_stdin({session_id:123,chars:''}))", `{"session_id":123,"wall_time_seconds":1,"output":""}`)
	run("2", "mcp__demo__summary", "text(await tools.mcp__demo__summary({}))", `{"content":[{"type":"text","text":"Running summary updated."}],"isError":false}`)
	run("3", "", "// interpose:pass\ntext(message)", "浣犲ソ")
	run("4", "", "text(longText)", "第一行\n"+strings.Repeat("abcdefghijklmnopqrstuvwxyz0123456789", 980)+"\n最后一行")
	run("5", "exec_command", "text(await tools.exec_command({cmd:'demo'}))", `{"exit_code":1,"output":"ParserError: missing expression"}`)
	var lines []string
	for _, id := range []string{"04", "07", "0e"} {
		for _, suffix := range []string{"", "abc"} {
			lines = append(lines, `[STDOUT] D:\OtherGitRepos\codex-interpose\.git\objects\`+id+`\`+suffix)
		}
	}
	h := strings.Repeat("acf139e2", 5)
	lines = append(lines, "sha1 "+h, "sha1 "+h, "浣犲ソ，涓\ue15f枃娴嬭瘯")
	result, _ := json.Marshal(map[string]any{"exit_code": 0, "output": strings.Join(lines, "\n")})
	run("6", "exec_command", "text(await tools.exec_command({cmd:'demo'}))", string(result))
	var catalog []map[string]string
	for i := range 10 {
		catalog = append(catalog, map[string]string{"name": fmt.Sprintf("demo_%d", i), "description": strings.Repeat("example ", 100)})
	}
	data, _ := json.Marshal(catalog)
	run("7", "", "text(ALL_TOOLS)", string(data))
	run("8", "", "text(ALL_TOOLS.find(t => t.name === 'demo_1'))", "example")
	done := start("CloseSession", session)
	reply(done, "CloseSession", "")
	closeStream(done, "CloseSession")
	closeStream(sub, "SubscribeToToolCalls")
	closeStream(opened, "OpenSession")
	if err := rec.Close(); err != nil {
		panic(err)
	}
	fmt.Println(*dest)
}
