package config

import (
	"os"
	"path/filepath"
	"testing"
)

func TestParseDefaultsAndEnv(t *testing.T) {
	tmp := t.TempDir()
	env := map[string]string{
		"TELAIO_LISTEN":       "0.0.0.0:9000",
		"TELAIO_TOKEN":        "s3cret",
		"TELAIO_DATA_DIR":     filepath.Join(tmp, "data"),
		"TELA_MODELS":         filepath.Join(tmp, "models"),
		"COMFYUI_MODELS":      filepath.Join(tmp, "comfy-models"),
		"TELAIO_MOCK":         "1",
		"TELAIO_MOCK_PROFILE": "rtx5090",
	}
	cfg, err := Parse(nil, func(k string) string { return env[k] })
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if cfg.Listen != "0.0.0.0:9000" {
		t.Fatalf("unexpected listen: %s", cfg.Listen)
	}
	if cfg.IsLoopbackListen() {
		t.Fatalf("expected 0.0.0.0:9000 to be non-loopback")
	}
	if cfg.Token != "s3cret" || !cfg.Mock || cfg.MockProfile != "rtx5090" {
		t.Fatalf("unexpected env overrides: %+v", cfg)
	}
	if len(cfg.ModelRoots()) != 2 {
		t.Fatalf("expected 2 model roots, got %v", cfg.ModelRoots())
	}
}

func TestParseFlagsOverrideEnvAndEnsureDirs(t *testing.T) {
	tmp := t.TempDir()
	dataDir := filepath.Join(tmp, "d")
	modelsDir := filepath.Join(tmp, "m")
	extraDir := filepath.Join(tmp, "extra")

	cfg, err := Parse([]string{
		"--listen", "127.0.0.1:0",
		"--data-dir", dataDir,
		"--models-dir", modelsDir,
		"--extra-models-dir", extraDir,
		"--device", "1",
		"--mock-profile", "unsupported-a100",
	}, func(string) string { return "" })
	if err != nil {
		t.Fatalf("Parse failed: %v", err)
	}
	if !cfg.IsLoopbackListen() {
		t.Fatalf("expected 127.0.0.1:0 to be loopback")
	}
	if cfg.Device != 1 {
		t.Fatalf("expected device 1, got %d", cfg.Device)
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatalf("EnsureDirs failed: %v", err)
	}
	for _, check := range []string{
		filepath.Join(dataDir, "db"),
		filepath.Join(dataDir, "uploads"),
		filepath.Join(dataDir, "outputs"),
		filepath.Join(modelsDir, "diffusion_models"),
		filepath.Join(modelsDir, "refmods"),
		filepath.Join(modelsDir, "plato_keys"),
		filepath.Join(modelsDir, "model_patches"),
		filepath.Join(modelsDir, "latent_upscale_models"),
	} {
		if info, err := os.Stat(check); err != nil || !info.IsDir() {
			t.Fatalf("expected directory %s to exist", check)
		}
	}
}

func TestParseValidationErrors(t *testing.T) {
	cases := [][]string{
		{"--listen", "not-a-hostport"},
		{"--listen", "127.0.0.1:99999"},
		{"--token", "bad\ntoken"},
		{"--cors-origin", "http://a\r\nb"},
		{"--device", "-1"},
		{"--mock-profile", "unknown-gpu"},
	}
	for _, args := range cases {
		if _, err := Parse(args, func(string) string { return "" }); err == nil {
			t.Fatalf("expected error for args %v, got nil", args)
		}
	}
}
