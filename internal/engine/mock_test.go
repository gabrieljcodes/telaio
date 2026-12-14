package engine

import (
	"context"
	"strings"
	"testing"

	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/sse"
)

func TestMockBackendProfilesAndFreeVRAM(t *testing.T) {
	hub := sse.NewHub()
	ch, unsub := hub.Subscribe(context.Background())
	defer unsub()

	cfg := &config.Config{
		ModelsDir:   t.TempDir(),
		Mock:        true,
		MockProfile: "colab-l4",
	}
	mb := NewMockBackend(cfg, hub)

	diag, err := mb.Diagnose(context.Background(), true)
	if err != nil {
		t.Fatalf("Diagnose failed: %v", err)
	}
	if !diag.MockMode || !diag.ArchSupported || diag.Doctor.GPU.Name != "NVIDIA L4" {
		t.Fatalf("unexpected L4 mock diagnosis: %+v", diag)
	}

	telBefore, err := mb.Telemetry(context.Background())
	if err != nil {
		t.Fatalf("Telemetry failed: %v", err)
	}
	if telBefore.VRAMUsedMB < 10000 {
		t.Fatalf("expected warmed L4 VRAM usage > 10GB, got %d MB", telBefore.VRAMUsedMB)
	}

	telAfter, err := mb.FreeVRAM(context.Background())
	if err != nil {
		t.Fatalf("FreeVRAM failed: %v", err)
	}
	if telAfter.VRAMUsedMB >= 1000 {
		t.Fatalf("expected parked VRAM < 1GB after FreeVRAM, got %d MB", telAfter.VRAMUsedMB)
	}

	// Verify SSE events emitted by FreeVRAM.
	seenTelemetry := false
	for len(ch) > 0 {
		ev := <-ch
		if ev.Type == "telemetry.gpu" {
			seenTelemetry = true
		}
	}
	if !seenTelemetry {
		t.Fatalf("expected telemetry.gpu event published after FreeVRAM")
	}

	// Switch to unsupported-a100 profile and verify warning.
	diagA100, err := mb.SetProfile("unsupported-a100")
	if err != nil {
		t.Fatalf("SetProfile failed: %v", err)
	}
	if diagA100.ArchSupported {
		t.Fatalf("expected unsupported-a100 to report ArchSupported=false")
	}
	if !strings.Contains(diagA100.ArchWarning, "sm_80") {
		t.Fatalf("expected actionable sm_80 warning, got %q", diagA100.ArchWarning)
	}
}
