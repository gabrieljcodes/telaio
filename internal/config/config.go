package config

import (
	"errors"
	"flag"
	"fmt"
	"io"
	"net"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
)

const (
	DefaultListen      = "127.0.0.1:7860"
	DefaultMockProfile = "colab-l4"
)

var ValidMockProfiles = map[string]bool{
	"colab-l4":         true,
	"rtx4060":          true,
	"rtx5090":          true,
	"unsupported-a100": true,
}

type stringSliceFlag []string

func (s *stringSliceFlag) String() string { return strings.Join(*s, ",") }
func (s *stringSliceFlag) Set(v string) error {
	trimmed := strings.TrimSpace(v)
	if trimmed != "" {
		*s = append(*s, trimmed)
	}
	return nil
}

// Config holds runtime configuration for the telaio server.
type Config struct {
	Listen          string
	Token           string
	DataDir         string
	ModelsDir       string
	ExtraModelsDirs []string
	OutputDir       string
	TelaBin         string
	CORSOrigin      string
	Device          int
	Mock            bool
	MockProfile     string
}

// Parse resolves configuration from CLI flags and environment variables.
func Parse(args []string, getenv func(string) string) (*Config, error) {
	if getenv == nil {
		getenv = os.Getenv
	}

	home, _ := os.UserHomeDir()
	defaultDataDir := "~/.telaio"
	defaultModelsDir := "~/.tela/models"
	if home != "" {
		defaultDataDir = filepath.Join(home, ".telaio")
		defaultModelsDir = filepath.Join(home, ".tela", "models")
	}

	cfg := &Config{
		Listen:      envOrDefault(getenv, "TELAIO_LISTEN", DefaultListen),
		Token:       getenv("TELAIO_TOKEN"),
		DataDir:     expandHome(envOrDefault(getenv, "TELAIO_DATA_DIR", defaultDataDir), home),
		ModelsDir:   expandHome(envOrDefault(getenv, "TELA_MODELS", defaultModelsDir), home),
		OutputDir:   expandHome(strings.TrimSpace(getenv("TELA_OUTPUT_DIR")), home),
		TelaBin:     expandHome(strings.TrimSpace(getenv("TELA_BIN")), home),
		CORSOrigin:  strings.TrimSpace(getenv("TELAIO_CORS_ORIGIN")),
		Device:      0,
		Mock:        parseBoolEnv(getenv("TELAIO_MOCK")),
		MockProfile: strings.ToLower(strings.TrimSpace(envOrDefault(getenv, "TELAIO_MOCK_PROFILE", DefaultMockProfile))),
	}

	if devStr := strings.TrimSpace(getenv("TELAIO_DEVICE")); devStr != "" {
		if d, err := strconv.Atoi(devStr); err == nil {
			cfg.Device = d
		}
	}

	var extraDirs stringSliceFlag
	fs := newFlagSet(cfg, &extraDirs)
	if err := fs.Parse(args); err != nil {
		return nil, err
	}

	cfg.Listen = strings.TrimSpace(cfg.Listen)
	if cfg.Listen == "" {
		return nil, errors.New("listen address must not be empty")
	}
	if _, portStr, err := net.SplitHostPort(cfg.Listen); err != nil {
		return nil, fmt.Errorf("invalid --listen address %q: %w", cfg.Listen, err)
	} else {
		p, perr := strconv.Atoi(portStr)
		if perr != nil || p < 0 || p > 65535 {
			return nil, fmt.Errorf("invalid --listen port %q", portStr)
		}
	}

	if hasCRLF(cfg.Token) {
		return nil, errors.New("token must not contain CR or LF characters")
	}
	if hasCRLF(cfg.CORSOrigin) {
		return nil, errors.New("cors-origin must not contain CR or LF characters")
	}
	if cfg.Device < 0 {
		return nil, fmt.Errorf("device index must be >= 0, got %d", cfg.Device)
	}

	cfg.MockProfile = strings.ToLower(strings.TrimSpace(cfg.MockProfile))
	if cfg.MockProfile == "" {
		cfg.MockProfile = DefaultMockProfile
	}
	if !ValidMockProfiles[cfg.MockProfile] {
		return nil, fmt.Errorf("invalid --mock-profile %q (allowed: colab-l4, rtx4060, rtx5090, unsupported-a100)", cfg.MockProfile)
	}

	cfg.DataDir = cleanAbs(expandHome(cfg.DataDir, home))
	cfg.ModelsDir = cleanAbs(expandHome(cfg.ModelsDir, home))
	if strings.TrimSpace(cfg.OutputDir) == "" {
		cfg.OutputDir = filepath.Join(cfg.DataDir, "outputs")
	} else {
		cfg.OutputDir = cleanAbs(expandHome(cfg.OutputDir, home))
	}

	seen := map[string]bool{cfg.ModelsDir: true}
	for _, raw := range extraDirs {
		p := cleanAbs(expandHome(raw, home))
		if p != "" && !seen[p] {
			seen[p] = true
			cfg.ExtraModelsDirs = append(cfg.ExtraModelsDirs, p)
		}
	}
	if comfy := strings.TrimSpace(getenv("COMFYUI_MODELS")); comfy != "" {
		low := strings.ToLower(comfy)
		if low != "off" && low != "none" {
			p := cleanAbs(expandHome(comfy, home))
			if p != "" && !seen[p] {
				seen[p] = true
				cfg.ExtraModelsDirs = append(cfg.ExtraModelsDirs, p)
			}
		}
	}

	if cfg.TelaBin != "" {
		cfg.TelaBin = expandHome(cfg.TelaBin, home)
	} else {
		cfg.TelaBin = discoverTelaBin(home)
	}

	return cfg, nil
}

// PrintUsage writes CLI flags help to w cleanly without side effects.
func PrintUsage(w io.Writer) {
	cfg := &Config{
		Listen:      DefaultListen,
		Device:      0,
		MockProfile: DefaultMockProfile,
	}
	var extraDirs stringSliceFlag
	fs := newFlagSet(cfg, &extraDirs)
	fs.SetOutput(w)
	fs.PrintDefaults()
}

func newFlagSet(cfg *Config, extraDirs *stringSliceFlag) *flag.FlagSet {
	fs := flag.NewFlagSet("telaio", flag.ContinueOnError)
	fs.SetOutput(io.Discard)

	fs.StringVar(&cfg.Listen, "listen", cfg.Listen, "HTTP listen address (host:port)")
	fs.StringVar(&cfg.Token, "token", cfg.Token, "Optional bearer/session auth token")
	fs.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, "Persistent state directory (SQLite, uploads, thumbs)")
	fs.StringVar(&cfg.ModelsDir, "models-dir", cfg.ModelsDir, "Primary tela models directory ($TELA_MODELS)")
	fs.Var(extraDirs, "extra-models-dir", "Additional read-only models root (repeatable)")
	fs.StringVar(&cfg.OutputDir, "output-dir", cfg.OutputDir, "Output media directory")
	fs.StringVar(&cfg.TelaBin, "tela-bin", cfg.TelaBin, "Path to tela binary")
	fs.StringVar(&cfg.CORSOrigin, "cors-origin", cfg.CORSOrigin, "Allowed CORS origin")
	fs.IntVar(&cfg.Device, "device", cfg.Device, "CUDA device index")
	fs.BoolVar(&cfg.Mock, "mock", cfg.Mock, "Enable mock engine simulator (no GPU/weights required)")
	fs.StringVar(&cfg.MockProfile, "mock-profile", cfg.MockProfile, "Mock hardware profile (colab-l4|rtx4060|rtx5090|unsupported-a100)")
	return fs
}

func (c *Config) DBPath() string     { return filepath.Join(c.DataDir, "db", "telaio.db") }
func (c *Config) UploadsDir() string { return filepath.Join(c.DataDir, "uploads") }
func (c *Config) ThumbsDir() string  { return filepath.Join(c.DataDir, "thumbs") }
func (c *Config) TmpDir() string     { return filepath.Join(c.DataDir, "tmp") }

// ModelRoots returns ordered deduplicated model search roots (primary first).
func (c *Config) ModelRoots() []string {
	roots := make([]string, 0, 1+len(c.ExtraModelsDirs))
	if c.ModelsDir != "" {
		roots = append(roots, c.ModelsDir)
	}
	roots = append(roots, c.ExtraModelsDirs...)
	return roots
}

// EnsureDirs creates required data, output, and primary model directories.
func (c *Config) EnsureDirs() error {
	dirs := []string{
		filepath.Join(c.DataDir, "db"),
		c.UploadsDir(),
		c.ThumbsDir(),
		c.TmpDir(),
		c.OutputDir,
		filepath.Join(c.ModelsDir, "diffusion_models"),
		filepath.Join(c.ModelsDir, "text_encoders"),
		filepath.Join(c.ModelsDir, "vae"),
		filepath.Join(c.ModelsDir, "loras"),
		filepath.Join(c.ModelsDir, "refmods"),
		filepath.Join(c.ModelsDir, "plato_keys"),
		filepath.Join(c.ModelsDir, "model_patches"),
		filepath.Join(c.ModelsDir, "latent_upscale_models"),
	}
	for _, d := range dirs {
		if err := os.MkdirAll(d, 0o755); err != nil {
			return fmt.Errorf("create directory %s: %w", d, err)
		}
	}
	return nil
}

// IsLoopbackListen reports whether the configured listen address binds loopback only.
func (c *Config) IsLoopbackListen() bool {
	host, _, err := net.SplitHostPort(c.Listen)
	if err != nil {
		return false
	}
	if host == "" {
		return false
	}
	if strings.EqualFold(host, "localhost") {
		return true
	}
	ip := net.ParseIP(host)
	return ip != nil && ip.IsLoopback()
}

func envOrDefault(getenv func(string) string, key, fallback string) string {
	if v := strings.TrimSpace(getenv(key)); v != "" {
		return v
	}
	return fallback
}

func parseBoolEnv(raw string) bool {
	switch strings.ToLower(strings.TrimSpace(raw)) {
	case "1", "true", "on", "yes":
		return true
	default:
		return false
	}
}

func hasCRLF(s string) bool {
	return strings.ContainsAny(s, "\r\n")
}

func expandHome(p, home string) string {
	if p == "" || home == "" {
		return p
	}
	if p == "~" {
		return home
	}
	if strings.HasPrefix(p, "~/") || strings.HasPrefix(p, `~\`) {
		return filepath.Join(home, p[2:])
	}
	return p
}

func cleanAbs(p string) string {
	if p == "" {
		return ""
	}
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	return abs
}

func discoverTelaBin(home string) string {
	if p, err := exec.LookPath("tela"); err == nil {
		return p
	}
	if home != "" {
		candidates := []string{
			filepath.Join(home, ".local", "bin", "tela"),
			filepath.Join(home, ".local", "bin", "tela.exe"),
		}
		for _, c := range candidates {
			if info, err := os.Stat(c); err == nil && !info.IsDir() {
				return c
			}
		}
	}
	return ""
}
