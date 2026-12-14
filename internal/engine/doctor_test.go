package engine

import (
	"context"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"testing"

	"github.com/telaio/telaio/internal/config"
)

func TestParseDoctorJSON051And0520(t *testing.T) {
	raw051 := `{
		"abi_version": 4,
		"gpu": {"cc": 89, "device": 0, "name": "RTX 4060", "ok": true, "support": "supported", "vram_free_mb": 5416, "vram_total_mb": 7804},
		"host": {"ram_avail_mb": 17414, "ram_total_mb": 31987},
		"media": {"codec_gazer": true, "ffmpeg": true, "ffprobe": true},
		"models": {"checkpoints": [], "dir": "/home/baka/.tela/models", "write_dir": "/home/baka/.tela/models"},
		"ok": false
	}`
	rep, err := ParseDoctorJSON([]byte(raw051))
	if err != nil {
		t.Fatalf("ParseDoctorJSON 0.5.1 failed: %v", err)
	}
	if rep.OK || rep.GPU.Name != "RTX 4060" || rep.GPU.CC != 89 {
		t.Fatalf("unexpected 0.5.1 parsed report: %+v", rep)
	}

	raw0520 := `{
		"ok": true,
		"version": "0.5.20",
		"abi_version": 4,
		"build": {"cuda_toolkit": "12.9", "l2_hints": false, "l2_hints_reason": "needs CUDA 13.4+"},
		"gpu": {"cc": 120, "device": 0, "name": "RTX 5090", "ok": true, "support": "supported", "vram_free_mb": 31000, "vram_total_mb": 32607},
		"host": {"os": "linux", "ram_avail_mb": 52000, "ram_total_mb": 65536, "allow_pin": true},
		"media": {"codec_gazer": true, "ffmpeg": true, "ffprobe": true},
		"models": {"dir": "/m", "write_dir": "/m", "checkpoints": [{"name": "ideogram_4.6_int8_convrot.safetensors", "family": "ideogram4", "format": "INT8", "bytes": 9663676416}], "free_bytes": 107374182400},
		"spill": {"dir": "/tmp/spill", "writable": true, "free_bytes": 107374182400}
	}`
	rep2, err := ParseDoctorJSON([]byte(raw0520))
	if err != nil {
		t.Fatalf("ParseDoctorJSON 0.5.20 failed: %v", err)
	}
	if !rep2.OK || rep2.Version != "0.5.20" || len(rep2.Models.Checkpoints) != 1 || rep2.Spill == nil {
		t.Fatalf("unexpected 0.5.20 parsed report: %+v", rep2)
	}
}

func TestParseVersionAndArchSupport(t *testing.T) {
	ver, abi := ParseTelaVersion("sfumato tela 0.5.1 (abi v4)\n")
	if ver != "0.5.1" || abi != 4 {
		t.Fatalf("unexpected version parse: ver=%q abi=%d", ver, abi)
	}
	if CompareSemver("0.5.20", "0.5.1") <= 0 {
		t.Fatalf("expected 0.5.20 > 0.5.1")
	}

	if ok, _ := CheckArchSupport(true, 89, "NVIDIA L4"); !ok {
		t.Fatalf("expected sm_89 L4 to be supported")
	}
	if ok, warn := CheckArchSupport(true, 75, "Tesla T4"); ok || !strings.Contains(warn, "L4") {
		t.Fatalf("expected sm_75 T4 unsupported with L4 guidance, got ok=%v warn=%q", ok, warn)
	}
	if ok, warn := CheckArchSupport(true, 80, "A100"); ok || !strings.Contains(warn, "sm_80") {
		t.Fatalf("expected sm_80 A100 unsupported, got ok=%v warn=%q", ok, warn)
	}
}

func TestLiveBackendHandlesExitCode1DoctorJSON(t *testing.T) {
	if runtime.GOOS == "windows" {
		t.Skip("shell stub test")
	}
	tmp := t.TempDir()
	fakeTela := filepath.Join(tmp, "tela")
	script := `#!/bin/sh
case "$1" in
  --version)
    echo "sfumato tela 0.5.1 (abi v4)"
    exit 0
    ;;
  doctor)
    cat <<'EOF'
{
  "abi_version": 4,
  "gpu": {"cc": 89, "device": 0, "name": "RTX 4060", "ok": true, "support": "supported", "vram_free_mb": 5000, "vram_total_mb": 7804},
  "host": {"ram_avail_mb": 16000, "ram_total_mb": 32000},
  "media": {"codec_gazer": true, "ffmpeg": true, "ffprobe": true},
  "models": {"checkpoints": [], "dir": "/tmp/m", "write_dir": "/tmp/m"},
  "ok": false
}
EOF
    exit 1
    ;;
  serve)
    echo "tela serve [--listen host:port]"
    exit 0
    ;;
  *)
    echo "tela render refmod quantize serve"
    exit 0
    ;;
esac
`
	if err := os.WriteFile(fakeTela, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}

	modelsDir := filepath.Join(tmp, "models")
	if err := os.MkdirAll(filepath.Join(modelsDir, "refmods"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(modelsDir, "refmods", "hero.safetensors"), []byte("x"), 0o644); err != nil {
		t.Fatal(err)
	}

	cfg := &config.Config{ModelsDir: modelsDir, TelaBin: fakeTela}
	lb := NewLiveBackend(cfg, nil)
	diag, err := lb.Diagnose(context.Background(), true)
	if err != nil {
		t.Fatalf("Diagnose failed: %v", err)
	}
	if !diag.TelaFound || diag.TelaVersion != "0.5.1" || diag.ABIVersion != 4 {
		t.Fatalf("unexpected version info: %+v", diag)
	}
	if !diag.ArchSupported || diag.Doctor == nil || diag.Doctor.GPU.Name != "RTX 4060" {
		t.Fatalf("expected valid parsed GPU despite exit code 1: %+v", diag)
	}
	if len(diag.Inventory.RefMods) != 1 || diag.Inventory.RefMods[0] != "hero.safetensors" {
		t.Fatalf("expected scanned refmod hero.safetensors, got %v", diag.Inventory.RefMods)
	}
}
