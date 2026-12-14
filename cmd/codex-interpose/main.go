package main

import (
	"bufio"
	"encoding/json"
	"flag"
	"fmt"
	"io"
	"os"
	"os/signal"
	"path/filepath"
	"strings"
	"syscall"
	"time"
	"unsafe"

	"golang.org/x/sys/windows"
	"golang.org/x/sys/windows/registry"

	"codex-interpose/internal/config"
	"codex-interpose/internal/filter"
	"codex-interpose/internal/hook"
	"codex-interpose/internal/shim"
	"codex-interpose/internal/winproc"
)

func main() {
	if len(os.Args) > 1 && strings.HasPrefix(os.Args[1], "interpose-") {
		switch os.Args[1] {
		case "interpose-status":
			os.Exit(cmdStatus())
		case "interpose-rules":
			os.Exit(cmdRules(os.Args[2:]))
		case "interpose-host":
			os.Exit(cmdHost(os.Args[2:]))
		case "interpose-observe":
			os.Exit(cmdObserve(os.Args[2:]))
		case "interpose-record":
			os.Exit(cmdRecord(os.Args[2:]))
		case "interpose-mock-host":
			os.Exit(cmdMockHost(os.Args[2:]))
		case "interpose-mock-core":
			os.Exit(cmdMockCore(os.Args[2:]))
		case "interpose-replay":
			os.Exit(cmdReplay(os.Args[2:]))
		case "interpose-install":
			os.Exit(cmdInstall())
		case "interpose-uninstall":
			os.Exit(cmdUninstall())
		default:
			fmt.Fprintf(os.Stderr, "Unknown interpose command: %s\nAvailable: interpose-status, interpose-rules, interpose-host, interpose-observe, interpose-record, interpose-mock-host, interpose-mock-core, interpose-replay, interpose-install, interpose-uninstall\n", os.Args[1])
			os.Exit(2)
		}
	}

	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "codex-interpose: %v\n", err)
		os.Exit(1)
	}
	os.Exit(shim.Run(cfg, os.Args[1:]))
}

func cmdStatus() int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	self, _ := os.Executable()
	userEnv, _ := getUserEnv("CODEX_CLI_PATH")
	fmt.Printf("Interpose Bin  : %s\n", self)
	fmt.Printf("CODEX_CLI_PATH : %s\n", emptyOr(userEnv, "(not set)"))
	fmt.Printf("Real CLI       : %s\n", cfg.RealCLI)
	fmt.Printf("Real Host      : %s\n", cfg.RealHost)
	fmt.Printf("Trace Log      : %s\n", cfg.TraceLogPath)
	fmt.Printf("Filter rules   : %s\n", cfg.Rules)
	fmt.Printf("Cache dir      : %s\n", config.CachePath(cfg.CacheDir, cfg.TraceLogPath))
	fmt.Printf("Shim Log       : %s\n", cfg.ShimLogPath)
	fmt.Printf("Disabled       : %v\n", cfg.Disabled)
	return 0
}

func cmdRules(args []string) int {
	fs := flag.NewFlagSet("interpose-rules", flag.ExitOnError)
	initPath := fs.String("init", "", "write embedded rules to a new JSON file")
	check := fs.String("check", "", "validate rules and sibling strategy files")
	_ = fs.Parse(args)
	if *initPath != "" {
		if err := os.MkdirAll(filepath.Dir(*initPath), 0700); err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		f, err := os.OpenFile(*initPath, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		_, err = f.Write(filter.Defaults)
		closeErr := f.Close()
		if err == nil {
			err = closeErr
		}
		if err != nil {
			fmt.Fprintln(os.Stderr, err)
			return 1
		}
		if *check == "" {
			*check = *initPath
		}
	}
	if *check != "" {
		engine := filter.Open(*check, "")
		if w := engine.Warning(); w != "" {
			fmt.Fprintln(os.Stderr, w)
			return 1
		}
		fmt.Println("OK", *check)
	} else {
		fmt.Print(string(filter.Defaults))
	}
	return 0
}

func cmdHost(args []string) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	fs := flag.NewFlagSet("interpose-host", flag.ExitOnError)
	listen := fs.String("listen", "127.0.0.1:0", "gRPC proxy listen address")
	upstream := fs.String("upstream", "", "optional upstream Host/MockHost URL (skips spawning codex-code-mode-host.exe)")
	traceLog := fs.String("trace-log", cfg.TraceLogPath, "JSONL trace log path")
	rules := fs.String("rules", cfg.Rules, "policy JSON, builtin or off")
	cache := fs.String("cache-dir", cfg.CacheDir, "opt-in route cache (default <trace-log>.cache)")
	recordTape := fs.String("record", cfg.TapeLogPath, "optional lossless .tape.jsonl recording path")
	includeRaw := fs.Bool("raw", false, "include raw base64 protobuf payload in JSONL")
	mutateSuffix := fs.String("mutate-suffix", cfg.MutateSuffix, "optional suffix to append to ExecutionOutcome TextContent")
	_ = fs.Parse(args)

	job, _ := winproc.NewKillOnCloseJob()
	if job != nil {
		defer job.Close()
	}

	var ic hook.Interceptor
	if *mutateSuffix != "" {
		ic = hook.SuffixInterceptor{Suffix: *mutateSuffix}
	}

	engine := filter.Open(*rules, config.CachePath(*cache, *traceLog))
	if w := engine.Warning(); w != "" {
		fmt.Fprintln(os.Stderr, w)
		return 1
	}
	p, err := hook.Start(hook.Options{
		Filter:       engine,
		HostBin:      cfg.RealHost,
		UpstreamURL:  *upstream,
		ListenAddr:   *listen,
		TraceLogPath: *traceLog,
		TapePath:     *recordTape,
		IncludeRaw:   *includeRaw,
		Interceptor:  ic,
		Job:          job,
	})
	if err != nil {
		fmt.Fprintf(os.Stderr, "start host-hook: %v\n", err)
		return 1
	}
	defer p.Close()

	fmt.Println(p.URL())
	fmt.Fprintf(os.Stderr, "host-hook listening on %s -> %s (trace: %s)\n", p.URL(), p.UpstreamURL(), *traceLog)

	sigCh := make(chan os.Signal, 1)
	signal.Notify(sigCh, os.Interrupt, syscall.SIGTERM)
	<-sigCh
	return 0
}

func cmdObserve(args []string) int {
	cfg, err := config.Load()
	if err != nil {
		fmt.Fprintf(os.Stderr, "config error: %v\n", err)
		return 1
	}
	fs := flag.NewFlagSet("interpose-observe", flag.ExitOnError)
	traceLog := fs.String("file", cfg.TraceLogPath, "JSONL trace file to observe")
	follow := fs.Bool("follow", true, "follow new events (tail -f)")
	rawJSON := fs.Bool("json", false, "print raw JSONL lines")
	_ = fs.Parse(args)

	fmt.Fprintf(os.Stderr, "Observing %s (Ctrl+C to stop)...\n", *traceLog)
	for {
		if _, err := os.Stat(*traceLog); err == nil {
			break
		}
		if !*follow {
			fmt.Fprintf(os.Stderr, "trace file does not exist: %s\n", *traceLog)
			return 1
		}
		time.Sleep(250 * time.Millisecond)
	}

	f, err := os.Open(*traceLog)
	if err != nil {
		fmt.Fprintf(os.Stderr, "open trace file: %v\n", err)
		return 1
	}
	defer f.Close()

	reader := bufio.NewReader(f)
	for {
		line, err := reader.ReadString('\n')
		if len(line) > 0 {
			line = strings.TrimSpace(line)
			if line != "" {
				if *rawJSON {
					fmt.Println(line)
				} else {
					printPrettyEvent(line)
				}
			}
		}
		if err == io.EOF {
			if !*follow {
				return 0
			}
			time.Sleep(150 * time.Millisecond)
			continue
		}
		if err != nil {
			fmt.Fprintf(os.Stderr, "read error: %v\n", err)
			return 1
		}
	}
}

func printPrettyEvent(line string) {
	var ev hook.TraceEvent
	if err := json.Unmarshal([]byte(line), &ev); err != nil {
		fmt.Println(line)
		return
	}
	mut := ""
	if ev.Mutated {
		mut = " [MUTATED]"
	}
	if d := ev.Hook; d != nil {
		mut += fmt.Sprintf(" [%s %d→%d B %s]", d.Route, d.Before, d.After, d.Cache)
	}
	ts := ev.Time
	if len(ts) >= 19 {
		ts = ts[11:19]
	}
	decoded := ""
	if ev.Decoded != nil {
		if b, err := json.Marshal(ev.Decoded); err == nil {
			decoded = string(b)
			if len(decoded) > 400 {
				decoded = decoded[:400] + "..."
			}
		}
	}
	fmt.Printf("[%s] #%d %-10s %-22s (%dB)%s %s\n", ts, ev.Seq, ev.Direction, ev.RPC, ev.Size, mut, decoded)
}

func cmdInstall() int {
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "resolve executable: %v\n", err)
		return 1
	}
	self, _ = filepath.Abs(self)
	if err := setUserEnv("CODEX_CLI_PATH", self); err != nil {
		fmt.Fprintf(os.Stderr, "set CODEX_CLI_PATH: %v\n", err)
		return 1
	}
	broadcastEnvChange()
	fmt.Printf("Installed User CODEX_CLI_PATH = %s\nRestart Codex Desktop for it to take effect.\n", self)
	return 0
}

func cmdUninstall() int {
	if err := deleteUserEnv("CODEX_CLI_PATH"); err != nil {
		fmt.Fprintf(os.Stderr, "delete CODEX_CLI_PATH: %v\n", err)
		return 1
	}
	broadcastEnvChange()
	fmt.Println("Removed User CODEX_CLI_PATH.\nRestart Codex Desktop to restore direct bundled CLI.")
	return 0
}

func getUserEnv(name string) (string, error) {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.READ)
	if err != nil {
		return "", err
	}
	defer k.Close()
	v, _, err := k.GetStringValue(name)
	return v, err
}

func setUserEnv(name, val string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	return k.SetStringValue(name, val)
}

func deleteUserEnv(name string) error {
	k, err := registry.OpenKey(registry.CURRENT_USER, `Environment`, registry.SET_VALUE)
	if err != nil {
		return err
	}
	defer k.Close()
	err = k.DeleteValue(name)
	if err == registry.ErrNotExist {
		return nil
	}
	return err
}

func broadcastEnvChange() {
	user32 := windows.NewLazySystemDLL("user32.dll")
	proc := user32.NewProc("SendMessageTimeoutW")
	envPtr, _ := syscall.UTF16PtrFromString("Environment")
	var result uintptr
	_, _, _ = proc.Call(
		uintptr(0xffff), // HWND_BROADCAST
		uintptr(0x001A), // WM_SETTINGCHANGE
		0,
		uintptr(unsafe.Pointer(envPtr)),
		uintptr(0x0002), // SMTO_ABORTIFHUNG
		uintptr(5000),
		uintptr(unsafe.Pointer(&result)),
	)
}

func emptyOr(v, fallback string) string {
	if strings.TrimSpace(v) == "" {
		return fallback
	}
	return v
}
