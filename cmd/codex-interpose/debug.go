package main

import (
	"context"
	"encoding/json"
	"flag"
	"fmt"
	"net"
	"os"
	"os/exec"
	"os/signal"
	"syscall"
	"time"

	"codex-interpose/internal/config"
	"codex-interpose/internal/filter"
	"codex-interpose/internal/hook"
	"codex-interpose/internal/tape"
	"codex-interpose/internal/winproc"
)

func cmdRecord(args []string) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	fs := flag.NewFlagSet("interpose-record", flag.ExitOnError)
	outPath := fs.String("out", "scratch/recorded.tape.jsonl", "output .tape.jsonl path")
	traceLog := fs.String("trace-log", "", "optional JSONL trace log path (disabled by default in record mode)")
	listen := fs.String("listen", "127.0.0.1:0", "gRPC proxy listen address")
	prompt := fs.String("prompt", "", "optional one-shot prompt to run via an isolated ephemeral codex app-server + exec")
	cwd := fs.String("cd", ".", "working directory for one-shot --prompt run")
	sandbox := fs.String("sandbox", "read-only", "sandbox mode for one-shot --prompt run (read-only, workspace-write, danger-full-access)")
	timeout := fs.Duration("timeout", 3*time.Minute, "timeout for one-shot --prompt run")
	_ = fs.Parse(args)

	job, _ := winproc.NewKillOnCloseJob()
	if job != nil {
		defer job.Close()
	}

	p, err := hook.Start(hook.Options{
		HostBin:      cfg.RealHost,
		ListenAddr:   *listen,
		TraceLogPath: *traceLog,
		TapePath:     *outPath,
		Job:          job,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "start recording proxy: %v\n", err)
		return 1
	}
	defer p.Close()

	if *prompt == "" {
		fmt.Println(p.URL())
		fmt.Fprintf(os.Stderr, "recording proxy listening on %s -> %s (tape: %s, Ctrl+C to stop)\n", p.URL(), p.UpstreamURL(), *outPath)
		sigCh := make(chan os.Signal, 1)
		signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
		<-sigCh
		p.Close()
		printTapeSummary(*outPath)
		return 0
	}

	// Isolated one-shot recording: spin up a private app-server on an ephemeral localhost WS port
	// pointing at our recording proxy, then run an ephemeral `codex exec --remote` against it.
	wsPort, err := pickFreePort()
	if err != nil {
		fmt.Fprintf(os.Stderr, "pick ws port: %v\n", err)
		return 1
	}
	wsAddr := fmt.Sprintf("127.0.0.1:%d", wsPort)
	wsURL := "ws://" + wsAddr

	appArgs := []string{"app-server", "--listen", wsURL, "--code-mode-host", p.URL()}
	if *sandbox != "" {
		appArgs = append(appArgs, "-c", fmt.Sprintf(`sandbox_mode="%s"`, *sandbox))
	}
	appCmd := exec.Command(cfg.RealCLI, appArgs...)
	appCmd.Dir = *cwd
	appCmd.SysProcAttr = winproc.NoWindowSysProcAttr()
	appCmd.Stderr = os.Stderr
	if err := appCmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start isolated app-server: %v\n", err)
		return 1
	}
	if job != nil {
		_ = job.AssignProcess(appCmd.Process)
	}
	defer func() {
		if appCmd.Process != nil {
			_ = appCmd.Process.Kill()
		}
	}()

	if err := waitTCPReady(wsAddr, 15*time.Second); err != nil {
		fmt.Fprintf(os.Stderr, "isolated app-server did not become ready on %s: %v\n", wsAddr, err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	execArgs := []string{
		"exec",
		"--remote", wsURL,
		*prompt,
	}

	execCmd := exec.CommandContext(ctx, cfg.RealCLI, execArgs...)
	execCmd.Dir = *cwd
	execCmd.Stdout = os.Stdout
	execCmd.Stderr = os.Stderr
	if err := execCmd.Start(); err != nil {
		fmt.Fprintf(os.Stderr, "start codex exec: %v\n", err)
		return 1
	}
	if job != nil {
		_ = job.AssignProcess(execCmd.Process)
	}
	execErr := execCmd.Wait()

	// Give trailing frames (e.g. CloseSession/CellClosed) a brief moment to flush before closing.
	time.Sleep(250 * time.Millisecond)
	p.Close()
	printTapeSummary(*outPath)

	if execErr != nil {
		fmt.Fprintf(os.Stderr, "codex exec exited with error: %v\n", execErr)
		return 1
	}
	return 0
}

func cmdMockHost(args []string) int {
	fs := flag.NewFlagSet("interpose-mock-host", flag.ExitOnError)
	tapePath := fs.String("tape", "", "path to recorded .tape.jsonl file")
	listen := fs.String("listen", "grpc://127.0.0.1:0", "listen address (accepts grpc://host:port or host:port)")
	dumpPath := fs.String("dump-received", "", "optional JSONL path to dump core->host frames received on exit")
	_ = fs.Parse(args)

	if *tapePath == "" {
		fmt.Fprintln(os.Stderr, "interpose-mock-host: --tape is required")
		return 2
	}
	tp, err := tape.Load(*tapePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load tape: %v\n", err)
		return 1
	}
	mh, err := tape.StartMockHost(tp, *listen)
	if err != nil {
		fmt.Fprintf(os.Stderr, "start mock host: %v\n", err)
		return 1
	}
	defer mh.Close()

	// Line 1 of stdout matches codex-code-mode-host.exe's URL publication contract.
	fmt.Println(mh.URL())
	fmt.Fprintf(os.Stderr, "mock-host listening on %s (tape: %s, streams: %d)\n", mh.URL(), *tapePath, len(tp.Streams))

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh

	if *dumpPath != "" {
		if err := tape.DumpCaptured(*dumpPath, mh.Received()); err != nil {
			fmt.Fprintf(os.Stderr, "dump received frames: %v\n", err)
			return 1
		}
	}
	return 0
}

func cmdMockCore(args []string) int {
	fs := flag.NewFlagSet("interpose-mock-core", flag.ExitOnError)
	tapePath := fs.String("tape", "", "path to recorded .tape.jsonl file")
	target := fs.String("target", "", "target HTTP/2 h2c gRPC URL (e.g. http://127.0.0.1:12345)")
	dumpPath := fs.String("dump-received", "", "optional JSONL path to dump host->core frames received")
	asJSON := fs.Bool("json", false, "print replay report as JSON")
	timeout := fs.Duration("timeout", 30*time.Second, "replay timeout")
	_ = fs.Parse(args)

	if *tapePath == "" || *target == "" {
		fmt.Fprintln(os.Stderr, "interpose-mock-core: --tape and --target are required")
		return 2
	}
	tp, err := tape.Load(*tapePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load tape: %v\n", err)
		return 1
	}

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	rep, err := tape.RunMockCore(ctx, tp, *target)
	if err != nil {
		fmt.Fprintf(os.Stderr, "mock-core replay failed: %v\n", err)
		return 1
	}
	if *dumpPath != "" {
		if err := tape.DumpCaptured(*dumpPath, rep.Received); err != nil {
			fmt.Fprintf(os.Stderr, "dump received frames: %v\n", err)
			return 1
		}
	}
	if *asJSON {
		b, _ := json.MarshalIndent(rep, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("MockCore replay complete -> %s\n", rep.TargetURL)
	fmt.Printf("  Streams sent        : %d\n", rep.StreamsSent)
	fmt.Printf("  Request frames sent : %d\n", rep.ReqFramesSent)
	fmt.Printf("  Response frames     : %d (changed from tape: %d)\n", rep.RespFramesRecvd, rep.RespFramesChanged)
	return 0
}

func cmdReplay(args []string) int {
	fs := flag.NewFlagSet("interpose-replay", flag.ExitOnError)
	tapePath := fs.String("tape", "", "path to recorded .tape.jsonl file")
	traceLog := fs.String("trace-log", "", "optional JSONL trace log path for visual workbench")
	rules := fs.String("rules", "builtin", "policy JSON, builtin or off")
	cache := fs.String("cache-dir", "", "opt-in route cache (default <trace-log or tape>.cache)")
	includeRaw := fs.Bool("raw", false, "include raw_b64 in trace log")
	mutateSuffix := fs.String("mutate-suffix", "", "optional SuffixInterceptor text to smoke-test mutations")
	asJSON := fs.Bool("json", false, "print summary as JSON")
	timeout := fs.Duration("timeout", 30*time.Second, "replay timeout")
	_ = fs.Parse(args)

	if *tapePath == "" {
		fmt.Fprintln(os.Stderr, "interpose-replay: --tape is required")
		return 2
	}
	engine := filter.Open(*rules, config.CachePath(*cache, emptyOr(*traceLog, *tapePath)))
	if w := engine.Warning(); w != "" {
		fmt.Fprintln(os.Stderr, w)
		return 1
	}
	tp, err := tape.Load(*tapePath)
	if err != nil {
		fmt.Fprintf(os.Stderr, "load tape: %v\n", err)
		return 1
	}

	mh, err := tape.StartMockHost(tp, "127.0.0.1:0")
	if err != nil {
		fmt.Fprintf(os.Stderr, "start mock host: %v\n", err)
		return 1
	}
	defer mh.Close()

	var ic hook.Interceptor
	if *mutateSuffix != "" {
		ic = hook.SuffixInterceptor{Suffix: *mutateSuffix}
	}
	p, err := hook.Start(hook.Options{
		Filter:       engine,
		UpstreamURL:  mh.URL(),
		ListenAddr:   "127.0.0.1:0",
		TraceLogPath: *traceLog,
		IncludeRaw:   *includeRaw,
		Interceptor:  ic,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "start proxy: %v\n", err)
		return 1
	}
	defer p.Close()

	ctx, cancel := context.WithTimeout(context.Background(), *timeout)
	defer cancel()

	coreRep, err := tape.RunMockCore(ctx, tp, p.URL())
	if err != nil {
		fmt.Fprintf(os.Stderr, "replay failed: %v\n", err)
		return 1
	}
	hostRecvd := mh.Received()
	hostChanged := 0
	for _, fr := range hostRecvd {
		if fr.ChangedFromTape {
			hostChanged++
		}
	}

	summary := struct {
		Tape              string `json:"tape"`
		StreamsSent       int    `json:"streams_sent"`
		CoreToHostFrames  int    `json:"core_to_host_frames"`
		CoreToHostChanged int    `json:"core_to_host_changed"`
		HostToCoreFrames  int    `json:"host_to_core_frames"`
		HostToCoreChanged int    `json:"host_to_core_changed"`
		TraceLog          string `json:"trace_log,omitempty"`
	}{
		Tape:              *tapePath,
		StreamsSent:       coreRep.StreamsSent,
		CoreToHostFrames:  len(hostRecvd),
		CoreToHostChanged: hostChanged,
		HostToCoreFrames:  coreRep.RespFramesRecvd,
		HostToCoreChanged: coreRep.RespFramesChanged,
		TraceLog:          *traceLog,
	}

	if *asJSON {
		b, _ := json.MarshalIndent(summary, "", "  ")
		fmt.Println(string(b))
		return 0
	}
	fmt.Printf("Replay complete: %s\n", *tapePath)
	fmt.Printf("  Streams replayed   : %d\n", summary.StreamsSent)
	fmt.Printf("  Core -> Host frames: %d (mutated: %d)\n", summary.CoreToHostFrames, summary.CoreToHostChanged)
	fmt.Printf("  Host -> Core frames: %d (mutated: %d)\n", summary.HostToCoreFrames, summary.HostToCoreChanged)
	if *traceLog != "" {
		fmt.Printf("  Trace log written  : %s\n", *traceLog)
	}
	return 0
}

func printTapeSummary(path string) {
	tp, err := tape.Load(path)
	if err != nil {
		fmt.Fprintf(os.Stderr, "tape summary unavailable: %v\n", err)
		return
	}
	fmt.Fprintf(os.Stderr, "Recorded tape: %s (%d events, %d streams)\n", path, len(tp.Events), len(tp.Streams))
}

func pickFreePort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func waitTCPReady(addr string, timeout time.Duration) error {
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		c, err := net.DialTimeout("tcp", addr, 250*time.Millisecond)
		if err == nil {
			_ = c.Close()
			return nil
		}
		time.Sleep(100 * time.Millisecond)
	}
	return fmt.Errorf("timeout waiting for %s", addr)
}
