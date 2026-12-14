package catalog

import (
	"fmt"
	"path"
	"strings"

	"github.com/telaio/telaio/internal/engine"
)

const (
	giB = uint64(1) << 30
	miB = uint64(1) << 20
)

// CatalogItem describes a verified model weight available from Hugging Face and its exact
// remapped target location under $TELA_MODELS/<Category>/<Filename>.
type CatalogItem struct {
	ID           string   `json:"id"`
	Name         string   `json:"name"`
	Category     string   `json:"category"` // diffusion_models | text_encoders | vae | loras | plato_keys | model_patches | latent_upscale_models
	Filename     string   `json:"filename"`
	AltFilenames []string `json:"alt_filenames,omitempty"`
	SizeBytes    uint64   `json:"size_bytes"`
	Group        string   `json:"group"` // core | dit_int4 | dit_nvfp4 | dit_int8 | ideogram | remake | lora | upscaler | advanced
	Family       string   `json:"family"`
	Role         string   `json:"role,omitempty"`
	Precision    string   `json:"precision,omitempty"`
	Gated        bool     `json:"gated"`
	HFRepo       string   `json:"hf_repo"`
	HFPath       string   `json:"hf_path"`
	RepoType     string   `json:"repo_type,omitempty"` // model (default) | dataset
	MinCC        int      `json:"min_cc,omitempty"`
	Badge        string   `json:"badge,omitempty"`
	Description  string   `json:"description"`
}

// TargetRelPath returns the remapped relative path under $TELA_MODELS (e.g. diffusion_models/foo.safetensors).
func (c CatalogItem) TargetRelPath() string {
	return path.Join(c.Category, c.Filename)
}

// ResolveURL constructs the Hugging Face download URL for this item given a base host URL.
func (c CatalogItem) ResolveURL(baseURL string) string {
	base := strings.TrimRight(strings.TrimSpace(baseURL), "/")
	if base == "" {
		base = "https://huggingface.co"
	}
	cleanPath := strings.TrimLeft(c.HFPath, "/")
	if strings.EqualFold(c.RepoType, "dataset") {
		return fmt.Sprintf("%s/datasets/%s/resolve/main/%s", base, c.HFRepo, cleanPath)
	}
	return fmt.Sprintf("%s/%s/resolve/main/%s", base, c.HFRepo, cleanPath)
}

// CatalogItemView enriches a CatalogItem with live installation & GPU compatibility status.
type CatalogItemView struct {
	CatalogItem
	Installed          bool   `json:"installed"`
	Compatible         bool   `json:"compatible"`
	IncompatibleReason string `json:"incompatible_reason,omitempty"`
	Recommended        bool   `json:"recommended"`
}

// SmartBundle groups coherent model weights for one-click cloud/local setup.
type SmartBundle struct {
	ID          string   `json:"id"`
	Name        string   `json:"name"`
	Family      string   `json:"family"`
	Tagline     string   `json:"tagline"`
	Description string   `json:"description"`
	ItemIDs     []string `json:"item_ids"`
	MinCC       int      `json:"min_cc,omitempty"`
	Gated       bool     `json:"gated"`
}

// SmartBundleView enriches a SmartBundle with installation, missing-bytes, and disk-fit status.
type SmartBundleView struct {
	SmartBundle
	Installed          bool     `json:"installed"`
	Compatible         bool     `json:"compatible"`
	IncompatibleReason string   `json:"incompatible_reason,omitempty"`
	Recommended        bool     `json:"recommended"`
	TotalBytes         uint64   `json:"total_bytes"`
	MissingBytes       uint64   `json:"missing_bytes"`
	MissingItemIDs     []string `json:"missing_item_ids"`
	FitsDisk           bool     `json:"fits_disk"`
}

// CatalogView is returned by GET /api/v1/models alongside installed inventory and HF token state.
type CatalogView struct {
	Items     []CatalogItemView `json:"items"`
	Bundles   []SmartBundleView `json:"bundles"`
	FreeBytes uint64            `json:"free_bytes"`
	GPUName   string            `json:"gpu_name,omitempty"`
	GPUCC     int               `json:"gpu_cc,omitempty"`
	VRAMMB    uint64            `json:"vram_total_mb,omitempty"`
}

func gb(v float64) uint64 { return uint64(v * float64(giB)) }
func mb(v float64) uint64 { return uint64(v * float64(miB)) }

var curatedItems = []CatalogItem{
	// ---------- H3 CORE TEXT ENCODERS, PLATO KEYS & VAES ----------
	{
		ID:          "qwen3vl_int4",
		Name:        "Qwen3-VL 32B Text Encoder (INT4 W4A8)",
		Category:    "text_encoders",
		Filename:    "qwen3vl_32b_minimax_h3_int4.safetensors",
		SizeBytes:   gb(14.73),
		Group:       "core",
		Family:      "h3",
		Role:        "text_encoder",
		Precision:   "int4",
		HFRepo:      "sfumato-ai/MiniMax-H3-INT4",
		HFPath:      "text_encoders/qwen3vl_32b_minimax_h3_int4.safetensors",
		MinCC:       86,
		Badge:       "RECOMMENDED",
		Description: "Official 4-bit W4A8 multimodal encoder for MiniMax-H3 (45% smaller than INT8, sm_86/89/120).",
	},
	{
		ID:           "qwen3vl_nvfp4_awq",
		Name:         "Qwen3-VL 32B Text Encoder (NVFP4 AWQ)",
		Category:     "text_encoders",
		Filename:     "qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors",
		AltFilenames: []string{"qwen3vl_32b_minimax_h3_nvfp4.safetensors"},
		SizeBytes:    gb(15.69),
		Group:        "core",
		Family:       "h3",
		Role:         "text_encoder",
		Precision:    "nvfp4",
		HFRepo:       "Comfy-Org/MiniMax-H3",
		HFPath:       "text_encoders/qwen3vl_32b_minimax_h3_nvfp4_awq.safetensors",
		MinCC:        120,
		Badge:        "BLACKWELL",
		Description:  "Blackwell-optimized NVFP4-AWQ encoder (~2x faster text encoding on RTX 50 / PRO 6000).",
	},
	{
		ID:          "qwen3vl_int8",
		Name:        "Qwen3-VL 32B Text Encoder (INT8 ConvRot)",
		Category:    "text_encoders",
		Filename:    "qwen3vl_32b_minimax_h3_int8_convrot.safetensors",
		SizeBytes:   gb(27.14),
		Group:       "core",
		Family:      "h3",
		Role:        "text_encoder",
		Precision:   "int8",
		HFRepo:      "Comfy-Org/MiniMax-H3",
		HFPath:      "text_encoders/qwen3vl_32b_minimax_h3_int8_convrot.safetensors",
		MinCC:       86,
		Badge:       "ORACLE",
		Description: "Full INT8 ConvRot 32B multimodal encoder oracle for MiniMax-H3.",
	},
	{
		ID:          "qwen3vl_2b_instruct",
		Name:        "Qwen3-VL 2B Instruct (Plato Key Compact Encoder)",
		Category:    "text_encoders",
		Filename:    "qwen3vl_2b_instruct.safetensors",
		SizeBytes:   gb(4.25),
		Group:       "core",
		Family:      "h3",
		Role:        "text_encoder",
		Precision:   "bf16",
		HFRepo:      "Qwen/Qwen3-VL-2B-Instruct",
		HFPath:      "model.safetensors",
		MinCC:       86,
		Badge:       "LOW-DISK",
		Description: "Ultra-compact 2B Qwen3-VL encoder paired with a calibrated Plato Key (~10 GB less disk than 32B INT4).",
	},
	{
		ID:          "plato_key_2b_ridge",
		Name:        "Plato Key · Qwen3-VL 2B → H3 32B (Ridge)",
		Category:    "plato_keys",
		Filename:    "qwen3vl_2b_to_h3_32b_ridge.safetensors",
		SizeBytes:   mb(42),
		Group:       "core",
		Family:      "h3",
		Role:        "plato_key",
		Precision:   "fp32",
		HFRepo:      "sfumato-ai/tela-showcase",
		HFPath:      "plato-keys/keys/qwen3vl_2b_to_h3_32b_ridge.safetensors",
		RepoType:    "dataset",
		MinCC:       86,
		Badge:       "PLATO KEY",
		Description: "Closed-form Ridge projection mapping Qwen3-VL 2B embeddings into H3's 5120-d space.",
	},
	{
		ID:          "plato_key_4b_ridge",
		Name:        "Plato Key · Qwen3-VL 4B → H3 32B (Ridge)",
		Category:    "plato_keys",
		Filename:    "qwen3vl_4b_to_h3_32b_ridge.safetensors",
		SizeBytes:   mb(53),
		Group:       "core",
		Family:      "h3",
		Role:        "plato_key",
		Precision:   "fp32",
		HFRepo:      "sfumato-ai/tela-showcase",
		HFPath:      "plato-keys/keys/qwen3vl_4b_to_h3_32b_ridge.safetensors",
		RepoType:    "dataset",
		MinCC:       86,
		Badge:       "PLATO KEY",
		Description: "Closed-form Ridge projection mapping Qwen3-VL 4B embeddings into H3's 5120-d space.",
	},
	{
		ID:          "video_vae_int8",
		Name:        "MiniMax-H3 3D Video VAE (INT8 ConvRot)",
		Category:    "vae",
		Filename:    "minimax_h3_video_vae_int8_convrot.safetensors",
		SizeBytes:   gb(2.40),
		Group:       "core",
		Family:      "h3",
		Role:        "video_vae",
		Precision:   "int8",
		HFRepo:      "Comfy-Org/MiniMax-H3",
		HFPath:      "vae/minimax_h3_video_vae_int8_convrot.safetensors",
		MinCC:       86,
		Badge:       "REQUIRED",
		Description: "3D causal video VAE with seamless 2D feathered decode and bundled FP16 encoder weights.",
	},
	{
		ID:          "audio_vae_fp32",
		Name:        "MiniMax-H3 BigVGAN 32kHz Stereo Audio VAE",
		Category:    "vae",
		Filename:    "minimax_h3_audio_vae_fp32.safetensors",
		SizeBytes:   gb(0.50),
		Group:       "core",
		Family:      "h3",
		Role:        "audio_vae",
		Precision:   "fp32",
		HFRepo:      "Comfy-Org/MiniMax-H3",
		HFPath:      "vae/minimax_h3_audio_vae_fp32.safetensors",
		MinCC:       86,
		Badge:       "REQUIRED",
		Description: "Synchronized 32kHz stereo audio, SFX, and lip-synced speech decoder.",
	},
	{
		ID:           "image_vae_2d",
		Name:         "Ostris H3 2D Image VAE (FP16)",
		Category:     "vae",
		Filename:     "ostris_h3_image_vae_fp16.safetensors",
		AltFilenames: []string{"minimax_h3_image_vae_fp16.safetensors"},
		SizeBytes:    gb(1.11),
		Group:        "core",
		Family:       "h3",
		Role:         "image_vae",
		Precision:    "fp16",
		HFRepo:       "ostris/ostris_h3_image_vae",
		HFPath:       "ostris_h3_image_vae_fp16.safetensors",
		MinCC:        86,
		Badge:        "STILLS",
		Description:  "Fast 2D still-image VAE for 4MP-16MP H3-Image renders (eliminates 16px grid artifacts).",
	},

	// ---------- H3 INT4 UNIVERSAL DITS ----------
	{
		ID:           "dit_ref2va_int4",
		Name:         "MiniMax-H3 Ref2VA (INT4 W4A8)",
		Category:     "diffusion_models",
		Filename:     "minimax-h3-ref2va-int4.safetensors",
		AltFilenames: []string{"minimax-h3-ref2va-v1.3-int4.safetensors"},
		SizeBytes:    gb(11.77),
		Group:        "dit_int4",
		Family:       "h3",
		Role:         "ref2va",
		Precision:    "int4",
		HFRepo:       "sfumato-ai/MiniMax-H3-INT4",
		HFPath:       "dit/minimax-h3-ref2va-int4.safetensors",
		MinCC:        86,
		Badge:        "ALL GPUS",
		Description:  "Calibrated W4A8 Ref2VA checkpoint for multi-ref video, subject swap, and audio-video generation.",
	},
	{
		ID:          "dit_fl2va_int4",
		Name:        "MiniMax-H3 FL2VA (INT4 W4A8)",
		Category:    "diffusion_models",
		Filename:    "minimax-h3-fl2va-int4.safetensors",
		SizeBytes:   gb(11.78),
		Group:       "dit_int4",
		Family:      "h3",
		Role:        "fl2va",
		Precision:   "int4",
		HFRepo:      "sfumato-ai/MiniMax-H3-INT4",
		HFPath:      "dit/minimax-h3-fl2va-int4.safetensors",
		MinCC:       86,
		Badge:       "ALL GPUS",
		Description: "Calibrated W4A8 FL2VA checkpoint for T2V, first/last frame interpolation, and long clips.",
	},
	{
		ID:          "dit_image_int4",
		Name:        "MiniMax-H3 Image 16MP (INT4 W4A8)",
		Category:    "diffusion_models",
		Filename:    "minimax-h3-image-int4.safetensors",
		SizeBytes:   gb(11.79),
		Group:       "dit_int4",
		Family:      "h3",
		Role:        "image",
		Precision:   "int4",
		HFRepo:      "sfumato-ai/MiniMax-H3-INT4",
		HFPath:      "dit/minimax-h3-image-int4.safetensors",
		MinCC:       86,
		Badge:       "16MP",
		Description: "Native 6-step PDD still image model supporting 4MP-16.8MP renders without extra LoRAs.",
	},

	// ---------- H3 NVFP4 BLACKWELL DITS (sm_120+) ----------
	{
		ID:          "dit_ref2va_nvfp4",
		Name:        "MiniMax-H3 Ref2VA (Blackwell NVFP4)",
		Category:    "diffusion_models",
		Filename:    "minimax-h3-ref2va-nvfp4.safetensors",
		SizeBytes:   gb(12.83),
		Group:       "dit_nvfp4",
		Family:      "h3",
		Role:        "ref2va",
		Precision:   "nvfp4",
		HFRepo:      "sfumato-ai/MiniMax-H3-NVFP4",
		HFPath:      "dit/minimax-h3-ref2va-nvfp4.safetensors",
		MinCC:       120,
		Badge:       "BLACKWELL",
		Description: "Native FP4 Tensor Core Ref2VA checkpoint for RTX 50-series and RTX PRO 6000 (sm_120/121).",
	},
	{
		ID:          "dit_fl2va_nvfp4",
		Name:        "MiniMax-H3 FL2VA (Blackwell NVFP4)",
		Category:    "diffusion_models",
		Filename:    "minimax-h3-fl2va-nvfp4.safetensors",
		SizeBytes:   gb(12.83),
		Group:       "dit_nvfp4",
		Family:      "h3",
		Role:        "fl2va",
		Precision:   "nvfp4",
		HFRepo:      "sfumato-ai/MiniMax-H3-NVFP4",
		HFPath:      "dit/minimax-h3-fl2va-nvfp4.safetensors",
		MinCC:       120,
		Badge:       "BLACKWELL",
		Description: "Native FP4 Tensor Core FL2VA checkpoint for RTX 50-series and RTX PRO 6000 (sm_120/121).",
	},
	{
		ID:          "dit_image_nvfp4",
		Name:        "MiniMax-H3 Image 16MP (Blackwell NVFP4)",
		Category:    "diffusion_models",
		Filename:    "minimax-h3-image-nvfp4.safetensors",
		SizeBytes:   gb(12.84),
		Group:       "dit_nvfp4",
		Family:      "h3",
		Role:        "image",
		Precision:   "nvfp4",
		HFRepo:      "sfumato-ai/MiniMax-H3-NVFP4",
		HFPath:      "dit/minimax-h3-image-nvfp4.safetensors",
		MinCC:       120,
		Badge:       "BLACKWELL",
		Description: "Native FP4 Tensor Core H3-Image checkpoint for 4MP-16.8MP commercial stills (~8s on 5090).",
	},

	// ---------- H3 INT8 FULL-FIDELITY DITS ----------
	{
		ID:          "dit_ref2va_int8",
		Name:        "MiniMax-H3 Ref2VA Pruned (INT8 ConvRot)",
		Category:    "diffusion_models",
		Filename:    "minimax_h3_ref2va_pruned_int8_convrot.safetensors",
		SizeBytes:   gb(21.00),
		Group:       "dit_int8",
		Family:      "h3",
		Role:        "ref2va",
		Precision:   "int8",
		HFRepo:      "Comfy-Org/MiniMax-H3",
		HFPath:      "diffusion_models/minimax_h3_ref2va_pruned_int8_convrot.safetensors",
		MinCC:       86,
		Badge:       "FULL INT8",
		Description: "Full-fidelity INT8 ConvRot Ref2VA checkpoint; supports :fold LoRAs and ControlNet.",
	},
	{
		ID:          "dit_fl2va_int8",
		Name:        "MiniMax-H3 FL2VA Pruned (INT8 ConvRot)",
		Category:    "diffusion_models",
		Filename:    "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		SizeBytes:   gb(21.00),
		Group:       "dit_int8",
		Family:      "h3",
		Role:        "fl2va",
		Precision:   "int8",
		HFRepo:      "Comfy-Org/MiniMax-H3",
		HFPath:      "diffusion_models/minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		MinCC:       86,
		Badge:       "FULL INT8",
		Description: "Full-fidelity INT8 ConvRot FL2VA checkpoint; supports pi-H3 1.5 DWD, LightX2V, and ControlNet.",
	},

	// ---------- IDEOGRAM 4.6 DEV (GATED) ----------
	{
		ID:          "ideogram_46_int8",
		Name:        "Ideogram 4.6 dev DiT (INT8 ConvRot)",
		Category:    "diffusion_models",
		Filename:    "ideogram_4.6_int8_convrot.safetensors",
		SizeBytes:   gb(9.00),
		Group:       "ideogram",
		Family:      "ideogram4",
		Role:        "image",
		Precision:   "int8",
		Gated:       true,
		HFRepo:      "ideogram-ai/Ideogram-4.6-dev-Comfy",
		HFPath:      "diffusion_models/ideogram_4.6_int8_convrot.safetensors",
		MinCC:       86,
		Badge:       "GATED · RECOMMENDED",
		Description: "9.3B Ideogram 4.6 dev INT8-ConvRot (cos=0.99923 vs BF16) with typography and --snapback edits.",
	},
	{
		ID:          "ideogram_46_bf16",
		Name:        "Ideogram 4.6 dev DiT (BF16 Reference)",
		Category:    "diffusion_models",
		Filename:    "ideogram_4.6_bf16.safetensors",
		SizeBytes:   gb(18.00),
		Group:       "ideogram",
		Family:      "ideogram4",
		Role:        "image",
		Precision:   "bf16",
		Gated:       true,
		HFRepo:      "ideogram-ai/Ideogram-4.6-dev-Comfy",
		HFPath:      "diffusion_models/ideogram_4.6_bf16.safetensors",
		MinCC:       86,
		Badge:       "GATED · BF16",
		Description: "Unquantized BF16 reference weights for Ideogram 4.6 dev (supports dit=bf16 and on-the-fly dit=int8).",
	},
	{
		ID:          "qwen3vl_8b_int8",
		Name:        "Qwen3-VL 8B Text Encoder (INT8 ConvRot)",
		Category:    "text_encoders",
		Filename:    "qwen3vl_8b_int8_convrot.safetensors",
		SizeBytes:   gb(8.80),
		Group:       "ideogram",
		Family:      "ideogram4",
		Role:        "text_encoder",
		Precision:   "int8",
		Gated:       true,
		HFRepo:      "ideogram-ai/Ideogram-4.6-dev-Comfy",
		HFPath:      "text_encoders/qwen3vl_8b_int8_convrot.safetensors",
		MinCC:       86,
		Badge:       "GATED · REQUIRED",
		Description: "Auto-discovered Qwen3-VL 8B text encoder required by Ideogram 4.6 dev.",
	},
	{
		ID:          "flux2_vae",
		Name:        "Flux.2 32-ch VAE (Ideogram 4.6)",
		Category:    "vae",
		Filename:    "flux2-vae.safetensors",
		SizeBytes:   mb(321),
		Group:       "ideogram",
		Family:      "ideogram4",
		Role:        "vae",
		Precision:   "fp32",
		Gated:       true,
		HFRepo:      "ideogram-ai/Ideogram-4.6-dev-Comfy",
		HFPath:      "vae/flux2-vae.safetensors",
		MinCC:       86,
		Badge:       "GATED · REQUIRED",
		Description: "Auto-discovered 32-channel Flux.2 VAE required by Ideogram 4.6 dev.",
	},

	// ---------- VIGGLE REMAKE ----------
	{
		ID:          "dit_viggle_remake_swap_int4",
		Name:        "Viggle Remake Swap (INT4 W4A8)",
		Category:    "diffusion_models",
		Filename:    "viggle-remake-swap-int4.safetensors",
		SizeBytes:   gb(11.78),
		Group:       "remake",
		Family:      "viggle",
		Role:        "remake_swap",
		Precision:   "int4",
		HFRepo:      "sfumato-ai/Viggle-Remake-INT4",
		HFPath:      "dit/viggle-remake-swap-int4.safetensors",
		MinCC:       86,
		Badge:       "6-STEP SWAP",
		Description: "6-step character replacement checkpoint with keyframe --pins anchoring (all GPUs).",
	},
	{
		ID:          "dit_viggle_remake_edit_int4",
		Name:        "Viggle Remake Edit (INT4 W4A8)",
		Category:    "diffusion_models",
		Filename:    "viggle-remake-edit-int4.safetensors",
		SizeBytes:   gb(11.78),
		Group:       "remake",
		Family:      "viggle",
		Role:        "remake_edit",
		Precision:   "int4",
		HFRepo:      "sfumato-ai/Viggle-Remake-INT4",
		HFPath:      "dit/viggle-remake-edit-int4.safetensors",
		MinCC:       86,
		Badge:       "6-STEP EDIT",
		Description: "6-step video editing checkpoint for object removal and scene relighting with --pins.",
	},
	{
		ID:          "dit_viggle_remake_swap_nvfp4",
		Name:        "Viggle Remake Swap (Blackwell NVFP4)",
		Category:    "diffusion_models",
		Filename:    "viggle-remake-swap-nvfp4.safetensors",
		SizeBytes:   gb(12.83),
		Group:       "remake",
		Family:      "viggle",
		Role:        "remake_swap",
		Precision:   "nvfp4",
		HFRepo:      "sfumato-ai/Viggle-Remake-NVFP4",
		HFPath:      "dit/viggle-remake-swap-nvfp4.safetensors",
		MinCC:       120,
		Badge:       "BLACKWELL",
		Description: "Blackwell native NVFP4 Viggle Remake character swap checkpoint.",
	},
	{
		ID:          "dit_viggle_remake_swap_int8",
		Name:        "Viggle Remake Swap (INT8 ConvRot)",
		Category:    "diffusion_models",
		Filename:    "viggle_remake_swap_pruned_int8_convrot.safetensors",
		SizeBytes:   gb(19.53),
		Group:       "remake",
		Family:      "viggle",
		Role:        "remake_swap",
		Precision:   "int8",
		HFRepo:      "Viggle/Viggle-Remake",
		HFPath:      "int8/viggle_remake_swap_pruned_int8_convrot.safetensors",
		MinCC:       86,
		Badge:       "INT8",
		Description: "Official INT8 ConvRot Viggle Remake swap checkpoint.",
	},

	// ---------- H3 DISTILLED LORAS & MODULES ----------
	{
		ID:          "lora_anyflow2_ref2va_4step",
		Name:        "AnyFlow 2.0 4-Step LoRA (Ref2VA)",
		Category:    "loras",
		Filename:    "anyflow2_h3_ref2va_33b_4step_bf16.safetensors",
		SizeBytes:   gb(2.59),
		Group:       "lora",
		Family:      "h3",
		Role:        "ref2va",
		Precision:   "bf16",
		HFRepo:      "sfumato-ai/AnyFlow2-H3-safetensors",
		HFPath:      "anyflow2_h3_ref2va_33b_4step_bf16.safetensors",
		MinCC:       86,
		Badge:       "4-STEP",
		Description: "NVIDIA AnyFlow 2.0 Apache-2.0 4-step Ref2VA trajectory LoRA (euler, shift 12/3).",
	},
	{
		ID:          "lora_anyflow2_t2va_4step",
		Name:        "AnyFlow 2.0 4-Step LoRA (T2VA)",
		Category:    "loras",
		Filename:    "anyflow2_h3_t2va_33b_4step_bf16.safetensors",
		SizeBytes:   gb(2.59),
		Group:       "lora",
		Family:      "h3",
		Role:        "fl2va",
		Precision:   "bf16",
		HFRepo:      "sfumato-ai/AnyFlow2-H3-safetensors",
		HFPath:      "anyflow2_h3_t2va_33b_4step_bf16.safetensors",
		MinCC:       86,
		Badge:       "4-STEP",
		Description: "NVIDIA AnyFlow 2.0 Apache-2.0 4-step T2VA trajectory LoRA (euler, shift 12/3).",
	},
	{
		ID:           "lora_pika_ref2va_6step",
		Name:         "Pika Flex 6-Step LoRA (Ref2VA)",
		Category:     "loras",
		Filename:     "pika_h3_flex_ref2va_v1_bf16.safetensors",
		AltFilenames: []string{"pika_h3_flex_turbo_8step_hd_ref2va.safetensors"},
		SizeBytes:    gb(1.96),
		Group:        "lora",
		Family:       "h3",
		Role:         "ref2va",
		Precision:    "bf16",
		HFRepo:       "Comfy-Org/MiniMax-H3",
		HFPath:       "loras/pika_h3_flex_ref2va_v1_bf16.safetensors",
		MinCC:        86,
		Badge:        "6-STEP",
		Description:  "Distilled 6-step Ref2VA acceleration LoRA for fast multi-ref video and swaps.",
	},
	{
		ID:           "lora_lightx2v_fl2va_8step",
		Name:         "LightX2V 8-Step LoRA (FL2VA)",
		Category:     "loras",
		Filename:     "minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors",
		AltFilenames: []string{"minimax_h3_fl2v_turbo_8step_v1.0_768p_comfyui_bf16.safetensors"},
		SizeBytes:    gb(1.96),
		Group:        "lora",
		Family:       "h3",
		Role:         "fl2va",
		Precision:    "bf16",
		HFRepo:       "Comfy-Org/MiniMax-H3",
		HFPath:       "loras/minimax_h3_fl2v_turbo_8step_v1.0_comfyui_bf16.safetensors",
		MinCC:        86,
		Badge:        "8-STEP",
		Description:  "Recommended 8-step FL2VA acceleration LoRA (euler + shift 6/3).",
	},
	{
		ID:          "lora_codecopsd",
		Name:        "CodecOPSD Ref-Token Pruner LoRA",
		Category:    "loras",
		Filename:    "codecopsd_minimax_h3_ref2va.safetensors",
		SizeBytes:   gb(2.60),
		Group:       "advanced",
		Family:      "h3",
		Role:        "codecopsd",
		Precision:   "bf16",
		HFRepo:      "HikariDawn/CodecOPSD-H3-Ref2VA",
		HFPath:      "codecopsd_minimax_h3_ref2va.safetensors",
		MinCC:       86,
		Badge:       "1.8X SPEED",
		Description: "Prunes redundant reference tokens (~1.8x faster Ref2VA denoising).",
	},
	{
		ID:           "controlnet_union_v2_int8",
		Name:         "MiniMax-H3 ControlNet-Union v2 (INT8)",
		Category:     "model_patches",
		Filename:     "minimax_h3_fun_controlnet_union_2.0_pruned_int8_convrot.safetensors",
		AltFilenames: []string{"minimax_h3_fun_controlnet_union_2.0_pruned_bf16.safetensors"},
		SizeBytes:    gb(4.22),
		Group:        "advanced",
		Family:       "h3",
		Role:         "controlnet",
		Precision:    "int8",
		HFRepo:       "Comfy-Org/MiniMax-H3",
		HFPath:       "model_patches/minimax_h3_fun_controlnet_union_2.0_pruned_int8_convrot.safetensors",
		MinCC:        86,
		Badge:        "DEPTH/POSE/CANNY",
		Description:  "Structure control module for Depth, Pose, and Canny guides (requires INT8/BF16 base DiT).",
	},
	{
		ID:           "latent_upscaler_3d_conv",
		Name:         "H3 3D-Conv v1 Latent Upscaler (BF16)",
		Category:     "latent_upscale_models",
		Filename:     "minimax_h3_latent_upscaler_3d_conv_v1_bf16.safetensors",
		AltFilenames: []string{"minimax_h3_latent_upscaler_3d_conv_v1_fp16.safetensors"},
		SizeBytes:    mb(655),
		Group:        "advanced",
		Family:       "h3",
		Role:         "latent_upscaler",
		Precision:    "bf16",
		HFRepo:       "LBH-123-AI/Minimax_h3_latent_Upscaler",
		HFPath:       "minimax_h3_latent_upscaler_3d_conv_v1/minimax_h3_latent_upscaler_3d_conv_v1_bf16.safetensors",
		MinCC:        86,
		Badge:        "TWO-STAGE",
		Description:  "Two-stage latent upscaler for H3 native high-res video refinement.",
	},

	// ---------- NATIVE 2D/3D UPSCALERS (RELAYVSR & SEEDVR2) ----------
	{
		ID:           "relayvsr_x2_dit",
		Name:         "RelayVSR ×2 Video/Image Upscaler (INT8)",
		Category:     "diffusion_models",
		Filename:     "relayvsr_x2_lightx2v_int8_convrot.safetensors",
		AltFilenames: []string{"relayvsr_x2_int8_convrot.safetensors", "relayvsr_x2_lightx2v_bf16.safetensors"},
		SizeBytes:    gb(4.81),
		Group:        "upscaler",
		Family:       "upscaler",
		Role:         "upscaler",
		Precision:    "int8",
		HFRepo:       "Comfy-Org/RelayVSR",
		HFPath:       "diffusion_models/relayvsr_x2_lightx2v_int8_convrot.safetensors",
		MinCC:        86,
		Badge:        "FAST ×2",
		Description:  "Native C++/CUDA 2x temporal upscaler (~3s for 73 frames, runs down to 3GB VRAM).",
	},
	{
		ID:          "relayvsr_x2_vae",
		Name:        "RelayVSR ×2 Flash VAE (FP32)",
		Category:    "vae",
		Filename:    "relayvsr_flash_vae_x2_fp32.safetensors",
		SizeBytes:   mb(122),
		Group:       "upscaler",
		Family:      "upscaler",
		Role:        "upscaler_vae",
		Precision:   "fp32",
		HFRepo:      "Comfy-Org/RelayVSR",
		HFPath:      "vae/relayvsr_flash_vae_x2_fp32.safetensors",
		MinCC:       86,
		Badge:       "REQUIRED ×2",
		Description: "Lightweight Flash VAE decoder paired with RelayVSR x2.",
	},
	{
		ID:           "relayvsr_x4_dit",
		Name:         "RelayVSR ×4 Video/Image Upscaler (INT8)",
		Category:     "diffusion_models",
		Filename:     "relayvsr_x4_int8_convrot.safetensors",
		AltFilenames: []string{"relayvsr_x4_lightx2v_int8_convrot.safetensors"},
		SizeBytes:    gb(4.81),
		Group:        "upscaler",
		Family:       "upscaler",
		Role:         "upscaler",
		Precision:    "int8",
		HFRepo:       "Comfy-Org/RelayVSR",
		HFPath:       "diffusion_models/relayvsr_x4_int8_convrot.safetensors",
		MinCC:        86,
		Badge:        "NATIVE ×4",
		Description:  "Single-pass native 4x video and image upscaler (requires tela v0.5.20+).",
	},
	{
		ID:           "relayvsr_x4_vae",
		Name:         "RelayVSR ×4 Flash VAE (FP32)",
		Category:     "vae",
		Filename:     "relayvsr_flash_vae_x4_fp32.safetensors",
		AltFilenames: []string{"relayvsr_flash_vae_x4_bf16.safetensors"},
		SizeBytes:    mb(122),
		Group:        "upscaler",
		Family:       "upscaler",
		Role:         "upscaler_vae",
		Precision:    "fp32",
		HFRepo:       "Comfy-Org/RelayVSR",
		HFPath:       "vae/relayvsr_flash_vae_x4_fp32.safetensors",
		MinCC:        86,
		Badge:        "REQUIRED ×4",
		Description:  "Lightweight Flash VAE decoder paired with RelayVSR x4.",
	},
	{
		ID:           "seedvr2_3b_dit",
		Name:         "SeedVR2 3B Temporal Upscaler (INT8)",
		Category:     "diffusion_models",
		Filename:     "seedvr2_3b_int8_convrot.safetensors",
		AltFilenames: []string{"seedvr2_ema_3b_fp16.safetensors"},
		SizeBytes:    gb(3.22),
		Group:        "upscaler",
		Family:       "upscaler",
		Role:         "upscaler",
		Precision:    "int8",
		HFRepo:       "Comfy-Org/SeedVR2",
		HFPath:       "diffusion_models/seedvr2_3b_int8_convrot.safetensors",
		MinCC:        86,
		Badge:        "TEXTURE",
		Description:  "SeedVR2 3B 2D/3D restoration upscaler with strong facial texture and temporal coherence.",
	},
	{
		ID:           "seedvr2_7b_sharp_dit",
		Name:         "SeedVR2 7B Sharp Upscaler (FP16 / Auto-INT8)",
		Category:     "diffusion_models",
		Filename:     "seedvr2_7b_sharp_fp16.safetensors",
		AltFilenames: []string{"seedvr2_7b_sharp_int8_convrot.safetensors", "seedvr2_7b_fp16.safetensors"},
		SizeBytes:    gb(15.35),
		Group:        "upscaler",
		Family:       "upscaler",
		Role:         "upscaler",
		Precision:    "fp16",
		HFRepo:       "Comfy-Org/SeedVR2",
		HFPath:       "diffusion_models/seedvr2_7b_sharp_fp16.safetensors",
		MinCC:        86,
		Badge:        "FLAGSHIP 7B",
		Description:  "Flagship 7B sharp restoration upscaler (auto on-the-fly INT8 ConvRot or native BF16).",
	},
	{
		ID:           "seedvr2_ema_vae",
		Name:         "SeedVR2 3D Causal EMA VAE (FP16)",
		Category:     "vae",
		Filename:     "seedvr2_ema_vae_fp16.safetensors",
		AltFilenames: []string{"ema_vae_fp16.safetensors", "seedvr2_ema_vae_bf16.safetensors"},
		SizeBytes:    mb(492),
		Group:        "upscaler",
		Family:       "upscaler",
		Role:         "upscaler_vae",
		Precision:    "fp16",
		HFRepo:       "Comfy-Org/SeedVR2",
		HFPath:       "vae/seedvr2_ema_vae_fp16.safetensors",
		MinCC:        86,
		Badge:        "REQUIRED",
		Description:  "Shared 3D causal EMA VAE required by SeedVR2 3B and 7B Sharp.",
	},
}

var curatedBundles = []SmartBundle{
	{
		ID:          "bundle_colab_low_disk",
		Name:        "Colab L4 · Low-Disk Starter",
		Family:      "h3",
		Tagline:     "~22.6 GB · H3 Ref2VA INT4 + Qwen3-VL 2B + Plato Key",
		Description: "Fits comfortably on ephemeral Colab/RunPod volumes with <40 GB free disk while keeping full 4-step Ref2VA video + audio + stills.",
		ItemIDs: []string{
			"dit_ref2va_int4",
			"qwen3vl_2b_instruct",
			"plato_key_2b_ridge",
			"video_vae_int8",
			"audio_vae_fp32",
			"image_vae_2d",
			"lora_anyflow2_ref2va_4step",
		},
		MinCC: 86,
	},
	{
		ID:          "bundle_h3_int4_balanced",
		Name:        "MiniMax-H3 · INT4 Studio Core",
		Family:      "h3",
		Tagline:     "~46.8 GB · Ref2VA + FL2VA INT4 + Qwen3-VL 32B INT4",
		Description: "Full 32B multimodal prompt accuracy with universal W4A8 checkpoints for Ampere, Ada (L4/40xx), and Blackwell GPUs.",
		ItemIDs: []string{
			"dit_ref2va_int4",
			"dit_fl2va_int4",
			"qwen3vl_int4",
			"video_vae_int8",
			"audio_vae_fp32",
			"image_vae_2d",
			"lora_anyflow2_ref2va_4step",
			"lora_lightx2v_fl2va_8step",
		},
		MinCC: 86,
	},
	{
		ID:          "bundle_ideogram_46",
		Name:        "Ideogram 4.6 dev · INT8 Image Suite",
		Family:      "ideogram4",
		Tagline:     "~18.1 GB · Gated HF Repo · Typography & --snapback Edits",
		Description: "Complete Ideogram 4.6 dev INT8 stack (DiT + Qwen3-VL 8B + Flux.2 VAE). Requires HF token with license accepted.",
		ItemIDs: []string{
			"ideogram_46_int8",
			"qwen3vl_8b_int8",
			"flux2_vae",
		},
		MinCC: 86,
		Gated: true,
	},
	{
		ID:          "bundle_h3_int8_full",
		Name:        "MiniMax-H3 · INT8 Full Fidelity",
		Family:      "h3",
		Tagline:     "~64.6 GB · Full INT8 Ref2VA + FL2VA + 32B INT4",
		Description: "Full-precision INT8 ConvRot DiTs supporting :fold LoRAs and ControlNet-Union v2 on high-VRAM or streaming hosts.",
		ItemIDs: []string{
			"dit_ref2va_int8",
			"dit_fl2va_int8",
			"qwen3vl_int4",
			"video_vae_int8",
			"audio_vae_fp32",
			"image_vae_2d",
			"lora_pika_ref2va_6step",
			"lora_lightx2v_fl2va_8step",
		},
		MinCC: 86,
	},
	{
		ID:          "bundle_blackwell_nvfp4",
		Name:        "Blackwell RTX 50 · NVFP4 Suite",
		Family:      "h3",
		Tagline:     "~60.8 GB · sm_120+ Native FP4 Tensor Core Stack",
		Description: "Native NVFP4 Ref2VA, FL2VA, H3-Image, and Qwen3-VL NVFP4-AWQ tuned for RTX 5090 / RTX PRO 6000.",
		ItemIDs: []string{
			"dit_ref2va_nvfp4",
			"dit_fl2va_nvfp4",
			"dit_image_nvfp4",
			"qwen3vl_nvfp4_awq",
			"video_vae_int8",
			"audio_vae_fp32",
			"image_vae_2d",
			"lora_anyflow2_ref2va_4step",
		},
		MinCC: 120,
	},
	{
		ID:          "bundle_viggle_remake",
		Name:        "Viggle Remake · Swap & Edit INT4",
		Family:      "viggle",
		Tagline:     "~41.2 GB · 6-Step Character Swap + Video Edit",
		Description: "Dedicated Viggle Remake swap and edit checkpoints with --pins keyframe anchoring.",
		ItemIDs: []string{
			"dit_viggle_remake_swap_int4",
			"dit_viggle_remake_edit_int4",
			"qwen3vl_int4",
			"video_vae_int8",
			"audio_vae_fp32",
		},
		MinCC: 86,
	},
	{
		ID:          "bundle_relayvsr_x2",
		Name:        "RelayVSR ×2 · Fast Upscaler",
		Family:      "upscaler",
		Tagline:     "~4.9 GB · ~3s 2x Video & Image Upscaling",
		Description: "Standalone or chained POST-UPSCALE 2x super-resolution (DiT + Flash VAE).",
		ItemIDs: []string{
			"relayvsr_x2_dit",
			"relayvsr_x2_vae",
		},
		MinCC: 86,
	},
	{
		ID:          "bundle_seedvr2_3b",
		Name:        "SeedVR2 3B · Texture Upscaler",
		Family:      "upscaler",
		Tagline:     "~3.7 GB · High-Detail 2D/3D Restoration",
		Description: "Temporal restoration upscaler ideal for skin texture and fine detail recovery.",
		ItemIDs: []string{
			"seedvr2_3b_dit",
			"seedvr2_ema_vae",
		},
		MinCC: 86,
	},
}

// Items returns a copy of all curated Hugging Face catalog items.
func Items() []CatalogItem {
	out := make([]CatalogItem, len(curatedItems))
	copy(out, curatedItems)
	return out
}

// Bundles returns a copy of all curated Smart Bundles.
func Bundles() []SmartBundle {
	out := make([]SmartBundle, len(curatedBundles))
	copy(out, curatedBundles)
	return out
}

// LookupItem finds a catalog item by ID.
func LookupItem(id string) (CatalogItem, bool) {
	for _, it := range curatedItems {
		if it.ID == id {
			return it, true
		}
	}
	return CatalogItem{}, false
}

// LookupBundle finds a SmartBundle by ID.
func LookupBundle(id string) (SmartBundle, bool) {
	for _, b := range curatedBundles {
		if b.ID == id {
			return b, true
		}
	}
	return SmartBundle{}, false
}

// BuildCatalogView evaluates installation status, GPU compatibility, and disk fit against a live or mock SystemDiagnosis.
func BuildCatalogView(diag *engine.SystemDiagnosis) CatalogView {
	var (
		inv       engine.ModelInventory
		gpuCC     int
		gpuName   string
		vramMB    uint64
		freeBytes uint64
	)
	if diag != nil {
		inv = diag.Inventory
		freeBytes = diag.Inventory.FreeBytes
		if diag.Doctor != nil {
			gpuCC = diag.Doctor.GPU.CC
			gpuName = diag.Doctor.GPU.Name
			vramMB = diag.Doctor.GPU.VRAMTotalMB
			if diag.Doctor.Models.FreeBytes > 0 {
				freeBytes = diag.Doctor.Models.FreeBytes
			}
		}
	}

	installedByCat := buildInstalledSet(inv)
	isBlackwell := gpuCC >= 120
	lowDisk := freeBytes > 0 && freeBytes < gb(55)

	itemMap := make(map[string]CatalogItemView, len(curatedItems))
	views := make([]CatalogItemView, 0, len(curatedItems))
	for _, it := range curatedItems {
		inst := isItemInstalled(installedByCat, it)
		compat, reason := checkCompat(gpuCC, it.MinCC, it.Precision)
		rec := false
		if compat {
			switch {
			case isBlackwell && (it.Group == "dit_nvfp4" || it.ID == "qwen3vl_nvfp4_awq"):
				rec = true
			case !isBlackwell && (it.ID == "dit_ref2va_int4" || it.ID == "qwen3vl_int4" || it.ID == "ideogram_46_int8" || it.ID == "relayvsr_x2_dit"):
				rec = true
			case it.ID == "video_vae_int8" || it.ID == "audio_vae_fp32":
				rec = true
			}
		}
		v := CatalogItemView{
			CatalogItem:        it,
			Installed:          inst,
			Compatible:         compat,
			IncompatibleReason: reason,
			Recommended:        rec,
		}
		views = append(views, v)
		itemMap[it.ID] = v
	}

	bundleViews := make([]SmartBundleView, 0, len(curatedBundles))
	for _, b := range curatedBundles {
		var total, missing uint64
		missingIDs := make([]string, 0)
		compat, reason := checkCompat(gpuCC, b.MinCC, "")
		for _, id := range b.ItemIDs {
			iv, ok := itemMap[id]
			if !ok {
				continue
			}
			total += iv.SizeBytes
			if !iv.Installed {
				missing += iv.SizeBytes
				missingIDs = append(missingIDs, id)
			}
			if compat && !iv.Compatible {
				compat = false
				reason = iv.IncompatibleReason
			}
		}
		fitsDisk := freeBytes == 0 || missing == 0 || (missing+mb(512) <= freeBytes)
		rec := false
		if compat && fitsDisk {
			switch b.ID {
			case "bundle_blackwell_nvfp4":
				rec = isBlackwell
			case "bundle_colab_low_disk":
				rec = !isBlackwell && (lowDisk || vramMB <= 24576)
			case "bundle_h3_int4_balanced":
				rec = !isBlackwell && !lowDisk
			case "bundle_ideogram_46":
				rec = true
			}
		}
		bundleViews = append(bundleViews, SmartBundleView{
			SmartBundle:        b,
			Installed:          len(missingIDs) == 0,
			Compatible:         compat,
			IncompatibleReason: reason,
			Recommended:        rec,
			TotalBytes:         total,
			MissingBytes:       missing,
			MissingItemIDs:     missingIDs,
			FitsDisk:           fitsDisk,
		})
	}

	return CatalogView{
		Items:     views,
		Bundles:   bundleViews,
		FreeBytes: freeBytes,
		GPUName:   gpuName,
		GPUCC:     gpuCC,
		VRAMMB:    vramMB,
	}
}

func checkCompat(gpuCC, minCC int, precision string) (bool, string) {
	if gpuCC == 0 {
		// Unknown / no GPU detected: allow browsing/downloading without hard-blocking unless explicitly sm_120-only.
		return true, ""
	}
	if gpuCC != 86 && gpuCC != 89 && gpuCC != 120 && gpuCC != 121 {
		return false, fmt.Sprintf("GPU sm_%d is unsupported by tela (requires sm_86, sm_89, sm_120, or sm_121)", gpuCC)
	}
	if minCC >= 120 && gpuCC < 120 {
		if precision != "" {
			return false, fmt.Sprintf("%s weights require Blackwell GPU (sm_120/sm_121); detected sm_%d", strings.ToUpper(precision), gpuCC)
		}
		return false, fmt.Sprintf("Requires Blackwell GPU (sm_120/sm_121); detected sm_%d", gpuCC)
	}
	return true, ""
}

func buildInstalledSet(inv engine.ModelInventory) map[string]map[string]bool {
	mk := func(list []string) map[string]bool {
		m := make(map[string]bool, len(list))
		for _, s := range list {
			m[strings.ToLower(s)] = true
		}
		return m
	}
	return map[string]map[string]bool{
		"diffusion_models":      mk(inv.DiffusionModels),
		"upscale_models":        mk(inv.UpscaleModels),
		"text_encoders":         mk(inv.TextEncoders),
		"vae":                   mk(inv.VAEs),
		"loras":                 mk(inv.LoRAs),
		"refmods":               mk(inv.RefMods),
		"plato_keys":            mk(inv.PlatoKeys),
		"model_patches":         mk(inv.ModelPatches),
		"latent_upscale_models": mk(inv.LatentUpscaleModels),
		"dials":                 mk(inv.Dials),
	}
}

func isItemInstalled(byCat map[string]map[string]bool, it CatalogItem) bool {
	set := byCat[it.Category]
	if set == nil {
		return false
	}
	if set[strings.ToLower(it.Filename)] {
		return true
	}
	for _, alt := range it.AltFilenames {
		if set[strings.ToLower(alt)] {
			return true
		}
	}
	return false
}
