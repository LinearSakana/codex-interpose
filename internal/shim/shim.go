package shim

import (
	"fmt"
	"os"
	"os/exec"
	"strings"
	"time"

	"codex-interpose/internal/config"
	"codex-interpose/internal/filter"
	"codex-interpose/internal/hook"
	"codex-interpose/internal/winproc"
)

// Run executes the transparent CLI Shim:
//   - For serving `app-server` invocations (unless disabled or --code-mode-host is already set),
//     starts the in-process Host Hook proxy and injects `--code-mode-host <proxyURL>`.
//   - For all other invocations (exec-server, --startup-oauth, --version, etc.), forwards args verbatim.
//   - Attaches child processes to a Windows Job Object so nothing leaks on exit/kill.
func Run(cfg *config.Config, args []string) int {
	logShim(cfg.ShimLogPath, "invoke pid=%d args=%q", os.Getpid(), args)

	job, _ := winproc.NewKillOnCloseJob()
	if job != nil {
		defer job.Close()
	}

	forwardArgs := append([]string(nil), args...)
	var proxy *hook.Proxy

	if !cfg.Disabled {
		if idx, ok := findServingAppServer(forwardArgs); ok {
			var chain hook.Chain
			if cfg.MutateSuffix != "" {
				chain = append(chain, hook.SuffixInterceptor{Suffix: cfg.MutateSuffix})
			}
			var ic hook.Interceptor
			if len(chain) > 0 {
				ic = chain
			}

			engine := filter.Open(cfg.Rules, config.CachePath(cfg.CacheDir, cfg.TraceLogPath))
			if w := engine.Warning(); w != "" {
				logShim(cfg.ShimLogPath, "rules unavailable (passing through): %s", w)
			}
			p, err := hook.Start(hook.Options{
				Filter:       engine,
				HostBin:      cfg.RealHost,
				ListenAddr:   "127.0.0.1:0",
				TraceLogPath: cfg.TraceLogPath,
				TapePath:     cfg.TapeLogPath,
				Interceptor:  ic,
				Job:          job,
			})
			if err != nil {
				logShim(cfg.ShimLogPath, "host-hook start failed (falling back to passthrough): %v", err)
			} else {
				proxy = p
				defer proxy.Close()
				injected := make([]string, 0, len(forwardArgs)+2)
				injected = append(injected, forwardArgs[:idx+1]...)
				injected = append(injected, "--code-mode-host", proxy.URL())
				injected = append(injected, forwardArgs[idx+1:]...)
				forwardArgs = injected
				logShim(cfg.ShimLogPath, "injected --code-mode-host %s (upstream=%s)", proxy.URL(), proxy.UpstreamURL())
			}
		}
	}

	cmd := exec.Command(cfg.RealCLI, forwardArgs...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	if err := cmd.Start(); err != nil {
		logShim(cfg.ShimLogPath, "start real CLI failed: %v", err)
		fmt.Fprintf(os.Stderr, "codex-interpose: failed to start %s: %v\n", cfg.RealCLI, err)
		return 1
	}
	if job != nil {
		_ = job.AssignProcess(cmd.Process)
	}
	if err := cmd.Wait(); err != nil {
		if exitErr, ok := err.(*exec.ExitError); ok {
			return exitErr.ExitCode()
		}
		return 1
	}
	return 0
}

// findServingAppServer returns the index of the `app-server` subcommand if this invocation
// is a long-lived serving app-server that should receive `--code-mode-host`.
func findServingAppServer(args []string) (int, bool) {
	appIdx := -1
	for i, a := range args {
		if a == "app-server" && appIdx == -1 {
			appIdx = i
			continue
		}
		if appIdx >= 0 {
			// Already explicitly configured
			if a == "--code-mode-host" || strings.HasPrefix(a, "--code-mode-host=") {
				return -1, false
			}
			// Short-lived helper / subcommand modes that do not run a code-mode host
			switch a {
			case "--startup-oauth", "--print-startup-config", "--startup-sign-out",
				"daemon", "proxy", "generate-ts", "generate-json-schema", "help",
				"-h", "--help", "-V", "--version":
				return -1, false
			}
		}
	}
	return appIdx, appIdx >= 0
}

func logShim(path, format string, a ...any) {
	if path == "" {
		return
	}
	f, err := os.OpenFile(path, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o644)
	if err != nil {
		return
	}
	defer f.Close()
	fmt.Fprintf(f, "%s %s\n", time.Now().Format(time.RFC3339Nano), fmt.Sprintf(format, a...))
}
