package engine

import (
	"context"
	"fmt"
	"sort"
	"sync"
	"time"

	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/sse"
)

type mockSpec struct {
	GPUName      string
	CC           int
	VRAMTotalMB  uint64
	VRAMWarmedMB uint64
	VRAMIdleMB   uint64
	RAMTotalMB   uint64
	RAMAvailMB   uint64
	Checkpoints  []DoctorCheckpoint
}

var mockProfiles = map[string]mockSpec{
	"colab-l4": {
		GPUName:      "NVIDIA L4",
		CC:           89,
		VRAMTotalMB:  23034,
		VRAMWarmedMB: 13420,
		VRAMIdleMB:   310,
		RAMTotalMB:   54272,
		RAMAvailMB:   46120,
		Checkpoints: []DoctorCheckpoint{
			{Name: "minimax-h3-ref2va-int4.safetensors", Family: "h3", Format: "INT4", Bytes: 12638000000, Capabilities: &CheckpointAbility{Image: true, Video: true, Audio: true}},
			{Name: "minimax-h3-fl2va-int4.safetensors", Family: "h3", Format: "INT4", Bytes: 12648000000, Capabilities: &CheckpointAbility{Image: true, Video: true, Audio: true}},
			{Name: "ideogram_4.6_int8_convrot.safetensors", Family: "ideogram4", Format: "INT8", Bytes: 9663676416, Capabilities: &CheckpointAbility{Image: true}},
			{Name: "relayvsr_x2_lightx2v_int8_convrot.safetensors", Family: "relayvsr", Format: "INT8", Bytes: 5164698112, Upscaler: true, Capabilities: &CheckpointAbility{Image: true, Video: true}},
		},
	},
	"rtx4060": {
		GPUName:      "RTX 4060",
		CC:           89,
		VRAMTotalMB:  8188,
		VRAMWarmedMB: 5820,
		VRAMIdleMB:   290,
		RAMTotalMB:   32768,
		RAMAvailMB:   19400,
		Checkpoints: []DoctorCheckpoint{
			{Name: "minimax-h3-ref2va-int4.safetensors", Family: "h3", Format: "INT4", Bytes: 12638000000, Capabilities: &CheckpointAbility{Image: true, Video: true, Audio: true}},
			{Name: "ideogram_4.6_int8_convrot.safetensors", Family: "ideogram4", Format: "INT8", Bytes: 9663676416, Capabilities: &CheckpointAbility{Image: true}},
			{Name: "relayvsr_x2_lightx2v_int8_convrot.safetensors", Family: "relayvsr", Format: "INT8", Bytes: 5164698112, Upscaler: true, Capabilities: &CheckpointAbility{Image: true, Video: true}},
		},
	},
	"rtx5090": {
		GPUName:      "RTX 5090",
		CC:           120,
		VRAMTotalMB:  32607,
		VRAMWarmedMB: 14850,
		VRAMIdleMB:   340,
		RAMTotalMB:   65536,
		RAMAvailMB:   55200,
		Checkpoints: []DoctorCheckpoint{
			{Name: "minimax-h3-ref2va-nvfp4.safetensors", Family: "h3", Format: "NVFP4", Bytes: 13776000000, Capabilities: &CheckpointAbility{Image: true, Video: true, Audio: true}},
			{Name: "minimax-h3-fl2va-nvfp4.safetensors", Family: "h3", Format: "NVFP4", Bytes: 13776000000, Capabilities: &CheckpointAbility{Image: true, Video: true, Audio: true}},
			{Name: "minimax-h3-image-nvfp4.safetensors", Family: "h3", Format: "NVFP4", Bytes: 13786000000, Capabilities: &CheckpointAbility{Image: true}},
			{Name: "ideogram_4.6_int8_convrot.safetensors", Family: "ideogram4", Format: "INT8", Bytes: 9663676416, Capabilities: &CheckpointAbility{Image: true}},
			{Name: "relayvsr_x2_lightx2v_int8_convrot.safetensors", Family: "relayvsr", Format: "INT8", Bytes: 5164698112, Upscaler: true, Capabilities: &CheckpointAbility{Image: true, Video: true}},
		},
	},
	"unsupported-a100": {
		GPUName:      "NVIDIA A100-SXM4-40GB",
		CC:           80,
		VRAMTotalMB:  40960,
		VRAMWarmedMB: 420,
		VRAMIdleMB:   420,
		RAMTotalMB:   85500,
		RAMAvailMB:   78200,
		Checkpoints:  []DoctorCheckpoint{},
	},
}

// MockBackend implements a realistic first-class tela simulator for GPU-free development and testing.
type MockBackend struct {
	cfg *config.Config
	hub *sse.Hub

	mu          sync.Mutex
	profileName string
	vramUsedMB  uint64
	state       EngineStateSnapshot
}

func NewMockBackend(cfg *config.Config, hub *sse.Hub) *MockBackend {
	prof := cfg.MockProfile
	spec, ok := mockProfiles[prof]
	if !ok {
		prof = config.DefaultMockProfile
		spec = mockProfiles[prof]
	}
	activeModel := ""
	if len(spec.Checkpoints) > 0 {
		activeModel = spec.Checkpoints[0].Name
	}
	return &MockBackend{
		cfg:         cfg,
		hub:         hub,
		profileName: prof,
		vramUsedMB:  spec.VRAMWarmedMB,
		state: EngineStateSnapshot{
			State:       "ready",
			ProfileHash: "mock_" + prof,
			ActiveModel: activeModel,
			MockMode:    true,
			MockProfile: prof,
			Message:     "mock engine warm",
			UpdatedAt:   time.Now().Unix(),
		},
	}
}

func (m *MockBackend) State() EngineStateSnapshot {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.state
}

// SetProfile switches the simulated GPU profile at runtime and broadcasts updated state + telemetry.
func (m *MockBackend) SetProfile(profile string) (*SystemDiagnosis, error) {
	spec, ok := mockProfiles[profile]
	if !ok {
		return nil, fmt.Errorf("unknown mock profile %q (valid: colab-l4, rtx4060, rtx5090, unsupported-a100)", profile)
	}
	activeModel := ""
	if len(spec.Checkpoints) > 0 {
		activeModel = spec.Checkpoints[0].Name
	}

	m.mu.Lock()
	m.profileName = profile
	m.vramUsedMB = spec.VRAMWarmedMB
	m.state = EngineStateSnapshot{
		State:       "ready",
		ProfileHash: "mock_" + profile,
		ActiveModel: activeModel,
		MockMode:    true,
		MockProfile: profile,
		Message:     "switched mock profile to " + profile,
		UpdatedAt:   time.Now().Unix(),
	}
	snap := m.state
	tel := m.buildTelemetryLocked(spec)
	m.mu.Unlock()

	if m.hub != nil {
		m.hub.Publish("engine.state", snap)
		m.hub.Publish("telemetry.gpu", tel)
	}
	return m.Diagnose(context.Background(), true)
}

func (m *MockBackend) Diagnose(_ context.Context, _ bool) (*SystemDiagnosis, error) {
	m.mu.Lock()
	prof := m.profileName
	spec := mockProfiles[prof]
	used := m.vramUsedMB
	m.mu.Unlock()

	free := uint64(0)
	if spec.VRAMTotalMB >= used {
		free = spec.VRAMTotalMB - used
	}
	archOK, archWarn := CheckArchSupport(true, spec.CC, spec.GPUName)
	supportStr := "supported"
	if !archOK {
		supportStr = "unsupported"
	}

	diffModels := make([]string, 0, len(spec.Checkpoints))
	for _, c := range spec.Checkpoints {
		diffModels = append(diffModels, c.Name)
	}

	textEncoders := []string{
		"qwen3vl_32b_minimax_h3_int4.safetensors",
		"qwen3vl_8b_int8_convrot.safetensors",
	}
	if prof == "rtx5090" {
		textEncoders = append([]string{"qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors"}, textEncoders...)
	}
	vaes := []string{
		"minimax_h3_video_vae_int8_convrot.safetensors",
		"minimax_h3_audio_vae_fp32.safetensors",
		"ostris_h3_image_vae_fp16.safetensors",
		"flux2-vae.safetensors",
		"relayvsr_flash_vae_x2_fp32.safetensors",
	}
	loras := []string{
		"anyflow2_h3_ref2va_33b_4step_bf16.safetensors",
		"pika_h3_flex_ref2va_v1_bf16.safetensors",
		"minimax_h3_fl2v_turbo_8step_v1.0_768p_comfyui_bf16.safetensors",
	}
	refmods := []string{"la_dama_1mp.safetensors"}

	freeDisk := uint64(84) << 30 // 84 GiB mock disk headroom

	doc := &DoctorReport{
		OK:         archOK && len(spec.Checkpoints) > 0,
		Version:    "0.5.20-mock",
		ABIVersion: 4,
		Build:      &DoctorBuild{CUDAToolkit: "12.9", L2Hints: false, L2HintsReason: "mock mode"},
		GPU: DoctorGPU{
			OK:             true,
			Device:         0,
			Name:           spec.GPUName,
			CC:             spec.CC,
			Support:        supportStr,
			VRAMFreeMB:     free,
			VRAMTotalMB:    spec.VRAMTotalMB,
			DriverVersion:  13020,
			RuntimeVersion: 12090,
		},
		Host: DoctorHost{
			OS:         "linux",
			RAMTotalMB: spec.RAMTotalMB,
			RAMAvailMB: spec.RAMAvailMB,
			AllowPin:   true,
		},
		Media: DoctorMedia{
			FFmpeg:     true,
			FFprobe:    true,
			CodecGazer: true,
			Version:    "ffmpeg mock",
		},
		Assets: DoctorAssets{
			DefaultPreset: "presets/default.txt",
			Presets:       []string{"anyflow2-ref2va.txt", "anyflow2-t2va.txt", "default.txt", "ideogram4.6.txt", "viggle-remake.txt"},
		},
		Models: DoctorModels{
			Dir:          m.cfg.ModelsDir,
			WriteDir:     m.cfg.ModelsDir,
			Roots:        []DoctorModelRoot{{Path: m.cfg.ModelsDir, Source: "mock", Exists: true}},
			Checkpoints:  spec.Checkpoints,
			TextEncoders: textEncoders,
			VAEs:         vaes,
			LoRAs:        loras,
			FreeBytes:    freeDisk,
		},
		Cache: DoctorCache{
			Dir:       "/tmp/telaio-mock-cache",
			Writable:  true,
			Keys:      []DoctorCacheKey{},
			FreeBytes: freeDisk,
		},
	}

	inv := ModelInventory{
		DiffusionModels:     diffModels,
		UpscaleModels:       []string{},
		TextEncoders:        textEncoders,
		VAEs:                vaes,
		LoRAs:               loras,
		RefMods:             refmods,
		PlatoKeys:           []string{"qwen3vl_4b_to_h3_32b_ridge.safetensors"},
		ModelPatches:        []string{"minimax_h3_fun_controlnet_union_2.0_pruned_int8_convrot.safetensors"},
		LatentUpscaleModels: []string{"minimax_h3_latent_upscaler_3d_conv_v1_bf16.safetensors"},
		Dials:               []string{},
		FreeBytes:           freeDisk,
	}
	// Merge any real .safetensors files on disk (e.g., created by mock downloads or local test fixtures).
	diskInv := scanModelInventory(m.cfg.ModelRoots(), m.cfg.ModelsDir)
	inv.DiffusionModels = mergeUniqueSorted(inv.DiffusionModels, diskInv.DiffusionModels)
	inv.UpscaleModels = mergeUniqueSorted(inv.UpscaleModels, diskInv.UpscaleModels)
	inv.TextEncoders = mergeUniqueSorted(inv.TextEncoders, diskInv.TextEncoders)
	inv.VAEs = mergeUniqueSorted(inv.VAEs, diskInv.VAEs)
	inv.LoRAs = mergeUniqueSorted(inv.LoRAs, diskInv.LoRAs)
	inv.RefMods = mergeUniqueSorted(inv.RefMods, diskInv.RefMods)
	inv.PlatoKeys = mergeUniqueSorted(inv.PlatoKeys, diskInv.PlatoKeys)
	inv.ModelPatches = mergeUniqueSorted(inv.ModelPatches, diskInv.ModelPatches)
	inv.LatentUpscaleModels = mergeUniqueSorted(inv.LatentUpscaleModels, diskInv.LatentUpscaleModels)
	inv.Dials = mergeUniqueSorted(inv.Dials, diskInv.Dials)

	return &SystemDiagnosis{
		MockMode:      true,
		MockProfile:   prof,
		TelaFound:     true,
		TelaBin:       "mock://tela",
		TelaVersion:   "0.5.20-mock",
		ABIVersion:    4,
		ArchSupported: archOK,
		ArchWarning:   archWarn,
		Capabilities: BinaryCapabilities{
			HasServe:                true,
			HasServeAPIKeyFile:      true,
			HasServeAllowLocalPaths: true,
			HasServeEventsSSE:       true,
			HasIdeogram:             true,
			HasUpscaler:             true,
			HasLatentUpscaler:       true,
			HasPlatoKey:             true,
			HasControlNet:           true,
			HasDials:                true,
			HasRefMod:               true,
			HasQuantize:             true,
		},
		Doctor:    doc,
		Inventory: inv,
		CheckedAt: time.Now().Unix(),
	}, nil
}

func (m *MockBackend) Telemetry(_ context.Context) (*GPUTelemetry, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	spec := mockProfiles[m.profileName]
	tel := m.buildTelemetryLocked(spec)
	return &tel, nil
}

func (m *MockBackend) FreeVRAM(_ context.Context) (*GPUTelemetry, error) {
	m.mu.Lock()
	spec := mockProfiles[m.profileName]
	m.state.State = "parking_vram"
	m.state.Message = "parking mock VRAM"
	m.state.UpdatedAt = time.Now().Unix()
	parkingSnap := m.state

	m.vramUsedMB = spec.VRAMIdleMB
	m.state.State = "idle"
	m.state.Message = "VRAM parked (mock)"
	m.state.UpdatedAt = time.Now().Unix()
	idleSnap := m.state
	tel := m.buildTelemetryLocked(spec)
	m.mu.Unlock()

	if m.hub != nil {
		m.hub.Publish("engine.state", parkingSnap)
		m.hub.Publish("engine.state", idleSnap)
		m.hub.Publish("telemetry.gpu", tel)
	}
	return &tel, nil
}

func (m *MockBackend) buildTelemetryLocked(spec mockSpec) GPUTelemetry {
	free := uint64(0)
	if spec.VRAMTotalMB >= m.vramUsedMB {
		free = spec.VRAMTotalMB - m.vramUsedMB
	}
	return GPUTelemetry{
		GPUName:     spec.GPUName,
		CC:          spec.CC,
		VRAMUsedMB:  m.vramUsedMB,
		VRAMFreeMB:  free,
		VRAMTotalMB: spec.VRAMTotalMB,
		RAMAvailMB:  spec.RAMAvailMB,
		RAMTotalMB:  spec.RAMTotalMB,
		UtilPct:     0,
		TempC:       41,
		Source:      "mock",
	}
}

func mergeUniqueSorted(a, b []string) []string {
	seen := make(map[string]struct{}, len(a)+len(b))
	out := make([]string, 0, len(a)+len(b))
	for _, s := range a {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	for _, s := range b {
		if _, ok := seen[s]; !ok {
			seen[s] = struct{}{}
			out = append(out, s)
		}
	}
	sort.Strings(out)
	return out
}
