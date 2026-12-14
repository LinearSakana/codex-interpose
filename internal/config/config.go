package config

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"

	"golang.org/x/sys/windows/registry"
)

const (
	EnvRealCLI      = "CODEX_INTERPOSE_REAL_CLI"
	EnvRealHost     = "CODEX_INTERPOSE_REAL_HOST"
	EnvTraceLog     = "CODEX_INTERPOSE_TRACE_LOG"
	EnvTapeLog      = "CODEX_INTERPOSE_TAPE_LOG"
	EnvShimLog      = "CODEX_INTERPOSE_SHIM_LOG"
	EnvDisabled     = "CODEX_INTERPOSE_DISABLE"
	EnvMutateSuffix = "CODEX_INTERPOSE_MUTATE_SUFFIX"
	EnvRules        = "CODEX_INTERPOSE_RULES"
	EnvCacheDir     = "CODEX_INTERPOSE_CACHE_DIR"
)

// Config holds runtime paths and options resolved from environment variables
// and the local WindowsApp package registry.
type Config struct {
	RealCLI      string
	RealHost     string
	TraceLogPath string
	TapeLogPath  string
	ShimLogPath  string
	Disabled     bool
	MutateSuffix string
	Rules        string
	CacheDir     string
}

// DefaultDataDir returns %LOCALAPPDATA%\codex-interpose.
func DefaultDataDir() string {
	if base := os.Getenv("LOCALAPPDATA"); base != "" {
		return filepath.Join(base, "codex-interpose")
	}
	return filepath.Join(os.TempDir(), "codex-interpose")
}

// Load resolves runtime configuration. Explicit env vars always take precedence;
// otherwise the installed OpenAI.Codex WindowsApp resources directory is discovered
// dynamically from the HKCU AppModel package repository so store updates work seamlessly.
func Load() (*Config, error) {
	dataDir := DefaultDataDir()
	_ = os.MkdirAll(dataDir, 0o755)

	cfg := &Config{
		RealCLI:      strings.TrimSpace(os.Getenv(EnvRealCLI)),
		RealHost:     strings.TrimSpace(os.Getenv(EnvRealHost)),
		TraceLogPath: strings.TrimSpace(os.Getenv(EnvTraceLog)),
		TapeLogPath:  strings.TrimSpace(os.Getenv(EnvTapeLog)),
		ShimLogPath:  strings.TrimSpace(os.Getenv(EnvShimLog)),
		Disabled:     os.Getenv(EnvDisabled) == "1" || strings.EqualFold(os.Getenv(EnvDisabled), "true"),
		MutateSuffix: os.Getenv(EnvMutateSuffix),
		Rules:        strings.TrimSpace(os.Getenv(EnvRules)),
		CacheDir:     strings.TrimSpace(os.Getenv(EnvCacheDir)),
	}

	if cfg.TraceLogPath == "" {
		cfg.TraceLogPath = filepath.Join(dataDir, "trace.jsonl")
	}
	if cfg.ShimLogPath == "" {
		cfg.ShimLogPath = filepath.Join(dataDir, "shim.log")
	}
	if cfg.Rules == "" {
		cfg.Rules = filepath.Join(dataDir, "rules.json")
		if _, err := os.Stat(cfg.Rules); os.IsNotExist(err) {
			cfg.Rules = "builtin"
		}
	}

	if cfg.RealCLI == "" || cfg.RealHost == "" {
		resDir, err := DiscoverWindowsAppResources()
		if err != nil && cfg.RealCLI == "" {
			return nil, fmt.Errorf("resolve real codex.exe: %w (set %s to override)", err, EnvRealCLI)
		}
		if resDir != "" {
			if cfg.RealCLI == "" {
				cfg.RealCLI = filepath.Join(resDir, "codex.exe")
			}
			if cfg.RealHost == "" {
				cfg.RealHost = filepath.Join(resDir, "codex-code-mode-host.exe")
			}
		}
	}

	// Fallback: derive host path next to RealCLI if still empty
	if cfg.RealHost == "" && cfg.RealCLI != "" {
		cfg.RealHost = filepath.Join(filepath.Dir(cfg.RealCLI), "codex-code-mode-host.exe")
	}

	return cfg, nil
}

func CachePath(dir, trace string) string {
	if dir == "" {
		dir = trace + ".cache"
	}
	if p, err := filepath.Abs(dir); err == nil {
		return p
	}
	return dir
}

// DiscoverWindowsAppResources finds the latest installed OpenAI.Codex MSIX package's
// app\resources directory via HKCU AppModel registry (works without admin rights).
func DiscoverWindowsAppResources() (string, error) {
	const repoKeyPath = `Software\Classes\Local Settings\Software\Microsoft\Windows\CurrentVersion\AppModel\Repository\Packages`
	k, err := registry.OpenKey(registry.CURRENT_USER, repoKeyPath, registry.READ)
	if err != nil {
		return "", fmt.Errorf("open AppModel packages key: %w", err)
	}
	defer k.Close()

	names, err := k.ReadSubKeyNames(-1)
	if err != nil {
		return "", fmt.Errorf("read AppModel package names: %w", err)
	}

	var candidates []string
	for _, name := range names {
		if strings.HasPrefix(name, "OpenAI.Codex_") {
			candidates = append(candidates, name)
		}
	}
	if len(candidates) == 0 {
		return "", fmt.Errorf("no OpenAI.Codex_* WindowsApp package found in registry")
	}
	sort.Strings(candidates)

	// Check newest version first
	for i := len(candidates) - 1; i >= 0; i-- {
		sub, err := registry.OpenKey(k, candidates[i], registry.READ)
		if err != nil {
			continue
		}
		root, _, err := sub.GetStringValue("PackageRootFolder")
		sub.Close()
		if err != nil || root == "" {
			continue
		}
		resDir := filepath.Join(root, "app", "resources")
		if _, err := os.Stat(filepath.Join(resDir, "codex.exe")); err == nil {
			return resDir, nil
		}
	}
	return "", fmt.Errorf("OpenAI.Codex package found in registry but app\\resources\\codex.exe missing")
}
