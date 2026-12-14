package engine

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/procguard"
	"github.com/telaio/telaio/internal/sse"
)

const doctorCacheTTL = 3 * time.Second

// LiveBackend probes the host `tela` binary and NVIDIA GPU via `tela doctor --json` and `nvidia-smi`.
type LiveBackend struct {
	cfg *config.Config
	hub *sse.Hub

	mu         sync.Mutex
	state      EngineStateSnapshot
	cachedDiag *SystemDiagnosis
	cachedAt   time.Time

	capOnce sync.Once
	capVer  string
	capABI  int
	caps    BinaryCapabilities
}

func NewLiveBackend(cfg *config.Config, hub *sse.Hub) *LiveBackend {
	return &LiveBackend{
		cfg: cfg,
		hub: hub,
		state: EngineStateSnapshot{
			State:     "idle",
			MockMode:  false,
			UpdatedAt: time.Now().Unix(),
		},
	}
}

func (b *LiveBackend) State() EngineStateSnapshot {
	b.mu.Lock()
	defer b.mu.Unlock()
	return b.state
}

func (b *LiveBackend) setState(st, msg string) {
	b.mu.Lock()
	b.state.State = st
	b.state.Message = msg
	b.state.UpdatedAt = time.Now().Unix()
	snap := b.state
	b.mu.Unlock()
	if b.hub != nil {
		b.hub.Publish("engine.state", snap)
	}
}

func (b *LiveBackend) Diagnose(ctx context.Context, refresh bool) (*SystemDiagnosis, error) {
	b.mu.Lock()
	if !refresh && b.cachedDiag != nil && time.Since(b.cachedAt) < doctorCacheTTL {
		cp := *b.cachedDiag
		b.mu.Unlock()
		return &cp, nil
	}
	b.mu.Unlock()

	inv := scanModelInventory(b.cfg.ModelRoots(), b.cfg.ModelsDir)
	diag := &SystemDiagnosis{
		MockMode:  false,
		TelaBin:   b.cfg.TelaBin,
		Inventory: inv,
		CheckedAt: time.Now().Unix(),
	}

	if b.cfg.TelaBin == "" {
		diag.TelaFound = false
		diag.ArchSupported = false
		diag.ArchWarning = "tela binary not found in PATH or ~/.local/bin/tela. Install via sfumato-ai/tela install script or pass --tela-bin."
		b.cacheDiagnosis(diag)
		return diag, nil
	}

	if _, err := os.Stat(b.cfg.TelaBin); err != nil {
		if resolved, lerr := exec.LookPath(b.cfg.TelaBin); lerr == nil {
			diag.TelaBin = resolved
			diag.TelaFound = true
		} else {
			diag.TelaFound = false
			diag.ArchWarning = fmt.Sprintf("configured tela binary %q not found", b.cfg.TelaBin)
			b.cacheDiagnosis(diag)
			return diag, nil
		}
	} else {
		diag.TelaFound = true
	}

	b.capOnce.Do(func() {
		b.capVer, b.capABI, b.caps = ProbeBinaryCapabilities(ctx, diag.TelaBin)
	})
	diag.Capabilities = b.caps
	diag.TelaVersion = b.capVer
	diag.ABIVersion = b.capABI

	report, err := runTelaDoctorJSON(ctx, diag.TelaBin, b.cfg.ModelsDir, b.cfg.Device)
	if err == nil && report != nil {
		diag.Doctor = report
		if report.Version != "" {
			diag.TelaVersion = report.Version
		}
		if report.ABIVersion > 0 {
			diag.ABIVersion = report.ABIVersion
		}
		if report.Models.FreeBytes > 0 {
			diag.Inventory.FreeBytes = report.Models.FreeBytes
		}
		diag.ArchSupported, diag.ArchWarning = CheckArchSupport(report.GPU.OK, report.GPU.CC, report.GPU.Name)
	} else if err != nil {
		diag.ArchSupported = false
		diag.ArchWarning = fmt.Sprintf("tela doctor failed: %v", err)
	}

	b.cacheDiagnosis(diag)
	return diag, nil
}

func (b *LiveBackend) cacheDiagnosis(diag *SystemDiagnosis) {
	b.mu.Lock()
	cp := *diag
	b.cachedDiag = &cp
	b.cachedAt = time.Now()
	b.mu.Unlock()
}

func (b *LiveBackend) Telemetry(ctx context.Context) (*GPUTelemetry, error) {
	if tel, err := queryNvidiaSMI(ctx, b.cfg.Device); err == nil && tel != nil {
		if diag, derr := b.Diagnose(ctx, false); derr == nil && diag.Doctor != nil {
			tel.CC = diag.Doctor.GPU.CC
			tel.RAMAvailMB = diag.Doctor.Host.RAMAvailMB
			tel.RAMTotalMB = diag.Doctor.Host.RAMTotalMB
		}
		return tel, nil
	}

	diag, err := b.Diagnose(ctx, false)
	if err != nil {
		return nil, err
	}
	if diag.Doctor != nil && diag.Doctor.GPU.OK {
		used := uint64(0)
		if diag.Doctor.GPU.VRAMTotalMB >= diag.Doctor.GPU.VRAMFreeMB {
			used = diag.Doctor.GPU.VRAMTotalMB - diag.Doctor.GPU.VRAMFreeMB
		}
		return &GPUTelemetry{
			GPUName:     diag.Doctor.GPU.Name,
			CC:          diag.Doctor.GPU.CC,
			VRAMUsedMB:  used,
			VRAMFreeMB:  diag.Doctor.GPU.VRAMFreeMB,
			VRAMTotalMB: diag.Doctor.GPU.VRAMTotalMB,
			RAMAvailMB:  diag.Doctor.Host.RAMAvailMB,
			RAMTotalMB:  diag.Doctor.Host.RAMTotalMB,
			Source:      "doctor",
		}, nil
	}
	return &GPUTelemetry{GPUName: "No GPU", Source: "doctor"}, nil
}

// FreeVRAM in M1 reports live VRAM and broadcasts idle state (M2 wires `POST /free` on the warm daemon).
func (b *LiveBackend) FreeVRAM(ctx context.Context) (*GPUTelemetry, error) {
	b.setState("idle", "no active tela serve process; reporting current VRAM")
	tel, err := b.Telemetry(ctx)
	if err == nil && b.hub != nil {
		b.hub.Publish("telemetry.gpu", tel)
	}
	return tel, err
}

// runTelaDoctorJSON executes `tela doctor --json` and parses stdout JSON even when exit code is 1
// (which tela returns whenever no checkpoints are installed yet, while still outputting valid JSON).
func runTelaDoctorJSON(ctx context.Context, telaBin, modelsDir string, device int) (*DoctorReport, error) {
	cctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()

	args := []string{"doctor", "--json"}
	if device > 0 {
		args = append(args, "--device", strconv.Itoa(device))
	}

	cmd := exec.CommandContext(cctx, telaBin, args...)
	env := os.Environ()
	if modelsDir != "" {
		env = append(env, "TELA_MODELS="+modelsDir)
	}
	cmd.Env = env

	var stdout, stderr bytes.Buffer
	cmd.Stdout = &stdout
	cmd.Stderr = &stderr

	mc := procguard.Wrap(cmd)
	if err := mc.Start(); err != nil {
		return nil, err
	}
	waitErr := mc.Wait()

	trimmed := bytes.TrimSpace(stdout.Bytes())
	if bytes.HasPrefix(trimmed, []byte("{")) {
		rep, perr := ParseDoctorJSON(trimmed)
		if perr == nil {
			return rep, nil
		}
		return nil, fmt.Errorf("parse doctor JSON: %w", perr)
	}
	if waitErr != nil {
		msg := strings.TrimSpace(stderr.String())
		if msg == "" {
			msg = waitErr.Error()
		}
		return nil, fmt.Errorf("%s", msg)
	}
	return nil, fmt.Errorf("empty output from tela doctor --json")
}

// ParseDoctorJSON parses `tela doctor --json` bytes into a DoctorReport.
func ParseDoctorJSON(raw []byte) (*DoctorReport, error) {
	var rep DoctorReport
	if err := json.Unmarshal(raw, &rep); err != nil {
		return nil, err
	}
	return &rep, nil
}

func queryNvidiaSMI(ctx context.Context, device int) (*GPUTelemetry, error) {
	smiBin, err := exec.LookPath("nvidia-smi")
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 3*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cctx, smiBin,
		"--query-gpu=name,memory.used,memory.free,memory.total,utilization.gpu,temperature.gpu",
		"--format=csv,noheader,nounits",
		"-i", strconv.Itoa(device),
	)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout

	mc := procguard.Wrap(cmd)
	if err := mc.Start(); err != nil {
		return nil, err
	}
	if err := mc.Wait(); err != nil {
		return nil, err
	}
	return parseNvidiaSMILine(stdout.String())
}

func parseNvidiaSMILine(raw string) (*GPUTelemetry, error) {
	line := strings.TrimSpace(raw)
	if idx := strings.IndexByte(line, '\n'); idx >= 0 {
		line = strings.TrimSpace(line[:idx])
	}
	parts := strings.Split(line, ",")
	if len(parts) < 6 {
		return nil, fmt.Errorf("unexpected nvidia-smi csv output: %q", line)
	}
	parseU64 := func(s string) uint64 {
		v, _ := strconv.ParseUint(strings.TrimSpace(s), 10, 64)
		return v
	}
	parseInt := func(s string) int {
		v, _ := strconv.Atoi(strings.TrimSpace(s))
		return v
	}
	return &GPUTelemetry{
		GPUName:     strings.TrimSpace(parts[0]),
		VRAMUsedMB:  parseU64(parts[1]),
		VRAMFreeMB:  parseU64(parts[2]),
		VRAMTotalMB: parseU64(parts[3]),
		UtilPct:     parseInt(parts[4]),
		TempC:       parseInt(parts[5]),
		Source:      "nvidia_smi",
	}, nil
}

func scanModelInventory(roots []string, primaryDir string) ModelInventory {
	scan := func(subdir string) []string {
		seen := make(map[string]struct{})
		var out []string
		for _, root := range roots {
			dir := filepath.Join(root, subdir)
			entries, err := os.ReadDir(dir)
			if err != nil {
				continue
			}
			for _, e := range entries {
				if e.IsDir() {
					continue
				}
				name := e.Name()
				if strings.HasSuffix(strings.ToLower(name), ".safetensors") {
					if _, ok := seen[name]; !ok {
						seen[name] = struct{}{}
						out = append(out, name)
					}
				}
			}
		}
		sort.Strings(out)
		if out == nil {
			out = []string{}
		}
		return out
	}

	return ModelInventory{
		DiffusionModels:     scan("diffusion_models"),
		UpscaleModels:       scan("upscale_models"),
		TextEncoders:        scan("text_encoders"),
		VAEs:                scan("vae"),
		LoRAs:               scan("loras"),
		RefMods:             scan("refmods"),
		PlatoKeys:           scan("plato_keys"),
		ModelPatches:        scan("model_patches"),
		LatentUpscaleModels: scan("latent_upscale_models"),
		Dials:               scan("dials"),
		FreeBytes:           diskFreeBytes(primaryDir),
	}
}
