package engine

import (
	"context"
	"fmt"
)

// DoctorReport mirrors `tela doctor --json` across tela v0.5.1 and v0.5.20+.
type DoctorReport struct {
	OK         bool         `json:"ok"`
	Version    string       `json:"version,omitempty"`
	ABIVersion int          `json:"abi_version"`
	Build      *DoctorBuild `json:"build,omitempty"`
	GPU        DoctorGPU    `json:"gpu"`
	Host       DoctorHost   `json:"host"`
	Media      DoctorMedia  `json:"media"`
	Assets     DoctorAssets `json:"assets"`
	Models     DoctorModels `json:"models"`
	Cache      DoctorCache  `json:"cache"`
	Spill      *DoctorSpill `json:"spill,omitempty"`
}

type DoctorBuild struct {
	CUDAToolkit   string `json:"cuda_toolkit,omitempty"`
	L2Hints       bool   `json:"l2_hints"`
	L2HintsReason string `json:"l2_hints_reason,omitempty"`
}

type DoctorGPU struct {
	OK             bool   `json:"ok"`
	Device         int    `json:"device"`
	Name           string `json:"name"`
	CC             int    `json:"cc"`
	Support        string `json:"support"`
	VRAMFreeMB     uint64 `json:"vram_free_mb"`
	VRAMTotalMB    uint64 `json:"vram_total_mb"`
	DriverVersion  int    `json:"driver_version"`
	RuntimeVersion int    `json:"runtime_version"`
	Unified        bool   `json:"unified,omitempty"`
}

type DoctorHost struct {
	OS                      string            `json:"os,omitempty"`
	RAMTotalMB              uint64            `json:"ram_total_mb"`
	RAMAvailMB              uint64            `json:"ram_avail_mb"`
	EffectiveAvailableBytes uint64            `json:"effective_available_bytes,omitempty"`
	PinFreeBytes            uint64            `json:"pin_free_bytes,omitempty"`
	AllowPin                bool              `json:"allow_pin,omitempty"`
	RAMBudgetBytes          uint64            `json:"ram_budget_bytes,omitempty"`
	Unified                 bool              `json:"unified,omitempty"`
	Env                     map[string]string `json:"env,omitempty"`
}

type DoctorMedia struct {
	FFmpeg     bool   `json:"ffmpeg"`
	FFprobe    bool   `json:"ffprobe"`
	CodecGazer bool   `json:"codec_gazer"`
	Version    string `json:"version,omitempty"`
}

type DoctorAssets struct {
	DefaultPreset string   `json:"default_preset,omitempty"`
	Presets       []string `json:"presets,omitempty"`
}

type DoctorModels struct {
	Dir               string             `json:"dir"`
	WriteDir          string             `json:"write_dir"`
	Roots             []DoctorModelRoot  `json:"roots"`
	Checkpoints       []DoctorCheckpoint `json:"checkpoints"`
	TextEncoders      []string           `json:"text_encoders,omitempty"`
	VAEs              []string           `json:"vaes,omitempty"`
	LoRAs             []string           `json:"loras,omitempty"`
	MissingComponents []string           `json:"missing_components,omitempty"`
	FreeBytes         uint64             `json:"free_bytes,omitempty"`
}

type DoctorModelRoot struct {
	Path   string `json:"path"`
	Source string `json:"source"`
	Exists bool   `json:"exists"`
}

type DoctorCheckpoint struct {
	Name         string             `json:"name"`
	Family       string             `json:"family,omitempty"`
	Format       string             `json:"format,omitempty"`
	Bytes        uint64             `json:"bytes"`
	Upscaler     bool               `json:"upscaler,omitempty"`
	Source       string             `json:"source,omitempty"`
	Shadows      []string           `json:"shadows,omitempty"`
	Capabilities *CheckpointAbility `json:"capabilities,omitempty"`
}

type CheckpointAbility struct {
	Image bool `json:"image"`
	Video bool `json:"video"`
	Audio bool `json:"audio"`
}

type DoctorCache struct {
	Dir       string              `json:"dir"`
	Writable  bool                `json:"writable"`
	Keys      []DoctorCacheKey    `json:"keys"`
	Subdirs   []DoctorCacheSubdir `json:"subdirs,omitempty"`
	FreeBytes uint64              `json:"free_bytes,omitempty"`
}

type DoctorCacheKey struct {
	Key   string `json:"key"`
	Bytes uint64 `json:"bytes"`
}

type DoctorCacheSubdir struct {
	Name  string `json:"name"`
	Files int    `json:"files"`
	Bytes uint64 `json:"bytes"`
}

type DoctorSpill struct {
	Dir       string `json:"dir"`
	Writable  bool   `json:"writable"`
	FreeBytes uint64 `json:"free_bytes"`
}

// BinaryCapabilities captures features supported by the installed tela binary version.
type BinaryCapabilities struct {
	HasServe                bool `json:"has_serve"`
	HasServeAPIKeyFile      bool `json:"has_serve_api_key_file"`
	HasServeAllowLocalPaths bool `json:"has_serve_allow_local_paths"`
	HasServeEventsSSE       bool `json:"has_serve_events_sse"`
	HasIdeogram             bool `json:"has_ideogram"`
	HasUpscaler             bool `json:"has_upscaler"`
	HasLatentUpscaler       bool `json:"has_latent_upscaler"`
	HasPlatoKey             bool `json:"has_plato_key"`
	HasControlNet           bool `json:"has_controlnet"`
	HasDials                bool `json:"has_dials"`
	HasRefMod               bool `json:"has_refmod"`
	HasQuantize             bool `json:"has_quantize"`
}

// ModelInventory summarizes installed safetensors files discovered across configured roots.
type ModelInventory struct {
	DiffusionModels     []string `json:"diffusion_models"`
	UpscaleModels       []string `json:"upscale_models"`
	TextEncoders        []string `json:"text_encoders"`
	VAEs                []string `json:"vaes"`
	LoRAs               []string `json:"loras"`
	RefMods             []string `json:"refmods"`
	PlatoKeys           []string `json:"plato_keys"`
	ModelPatches        []string `json:"model_patches"`
	LatentUpscaleModels []string `json:"latent_upscale_models"`
	Dials               []string `json:"dials"`
	FreeBytes           uint64   `json:"free_bytes"`
}

// SystemDiagnosis is returned by GET /api/v1/system/doctor.
type SystemDiagnosis struct {
	TelaioVersion string             `json:"telaio_version,omitempty"`
	MockMode      bool               `json:"mock_mode"`
	MockProfile   string             `json:"mock_profile,omitempty"`
	TelaFound     bool               `json:"tela_found"`
	TelaBin       string             `json:"tela_bin,omitempty"`
	TelaVersion   string             `json:"tela_version,omitempty"`
	ABIVersion    int                `json:"abi_version"`
	ArchSupported bool               `json:"arch_supported"`
	ArchWarning   string             `json:"arch_warning,omitempty"`
	Capabilities  BinaryCapabilities `json:"capabilities"`
	Doctor        *DoctorReport      `json:"doctor,omitempty"`
	Inventory     ModelInventory     `json:"inventory"`
	CheckedAt     int64              `json:"checked_at"`
}

// EngineStateSnapshot describes the live daemon/worker lifecycle state broadcast over SSE.
type EngineStateSnapshot struct {
	State       string `json:"state"` // idle | starting | ready | switching_profile | parking_vram | stopped | error
	ProfileHash string `json:"profile_hash,omitempty"`
	ActiveModel string `json:"active_model,omitempty"`
	MockMode    bool   `json:"mock_mode"`
	MockProfile string `json:"mock_profile,omitempty"`
	Message     string `json:"message,omitempty"`
	UpdatedAt   int64  `json:"updated_at"`
}

// GPUTelemetry captures live VRAM/GPU stats for the Top Bar meter and SSE stream.
type GPUTelemetry struct {
	GPUName     string `json:"gpu_name"`
	CC          int    `json:"cc"`
	VRAMUsedMB  uint64 `json:"vram_used_mb"`
	VRAMFreeMB  uint64 `json:"vram_free_mb"`
	VRAMTotalMB uint64 `json:"vram_total_mb"`
	RAMAvailMB  uint64 `json:"ram_avail_mb"`
	RAMTotalMB  uint64 `json:"ram_total_mb"`
	UtilPct     int    `json:"util_pct"`
	TempC       int    `json:"temp_c"`
	Source      string `json:"source"` // tela_health | nvidia_smi | doctor | mock
}

// Backend abstracts live tela diagnostics/telemetry and the first-class mock simulator.
type Backend interface {
	Diagnose(ctx context.Context, refresh bool) (*SystemDiagnosis, error)
	Telemetry(ctx context.Context) (*GPUTelemetry, error)
	FreeVRAM(ctx context.Context) (*GPUTelemetry, error)
	State() EngineStateSnapshot
}

// CheckArchSupport validates whether a CUDA compute capability is supported by sfumato-ai/tela.
func CheckArchSupport(gpuOK bool, cc int, gpuName string) (bool, string) {
	if !gpuOK || cc == 0 {
		return false, "No compatible NVIDIA CUDA GPU detected. tela requires RTX 30/40/50 series, L4, L40S, or RTX PRO 6000 (sm_86, sm_89, sm_120, sm_121)."
	}
	switch cc {
	case 86, 89, 120, 121:
		return true, ""
	case 75:
		return false, fmt.Sprintf("Unsupported GPU %s (sm_75 / Turing). On Google Colab, switch from T4 to an L4 (sm_89) runtime; on RunPod/Vast.ai select L4, L40S, RTX 3090/4090/5090, or RTX PRO 6000.", gpuName)
	case 80:
		return false, fmt.Sprintf("Unsupported GPU %s (sm_80 / A100). tela targets consumer/workstation Ampere/Ada/Blackwell kernels (sm_86, sm_89, sm_120, sm_121); select Colab L4, RTX 4090, L40S, or RTX PRO 6000 instead.", gpuName)
	case 90:
		return false, fmt.Sprintf("Unsupported GPU %s (sm_90 / Hopper H100). tela supports sm_86, sm_89, sm_120, and sm_121 only; select L4, L40S, RTX 4090/5090, or RTX PRO 6000 instead.", gpuName)
	default:
		return false, fmt.Sprintf("Unsupported GPU %s (sm_%d). tela supports NVIDIA sm_86 (Ampere RTX 30xx), sm_89 (Ada RTX 40xx/L4/L40S), and sm_120/sm_121 (Blackwell RTX 50xx/PRO 6000).", gpuName, cc)
	}
}
