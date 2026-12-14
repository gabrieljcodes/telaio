package compiler

// Capabilities mirrors engine.BinaryCapabilities without importing internal/engine (keeping the package DAG acyclic).
type Capabilities struct {
	HasServe                bool
	HasServeAPIKeyFile      bool
	HasServeAllowLocalPaths bool
	HasServeEventsSSE       bool
	HasIdeogram             bool
	HasUpscaler             bool
	HasLatentUpscaler       bool
	HasPlatoKey             bool
	HasControlNet           bool
	HasDials                bool
	HasRefMod               bool
	HasQuantize             bool
}

// HardwareSnapshot provides probed GPU/binary information for upfront validation and VRAM estimation.
type HardwareSnapshot struct {
	TelaFound     bool
	TelaVersion   string
	GPUName       string
	GPUCC         int
	VRAMTotalMB   uint64
	VRAMFreeMB    uint64
	RAMTotalMB    uint64
	ArchSupported bool
	ArchWarning   string
	Capabilities  Capabilities
}

// ResolvedMedia represents a validated media asset looked up strictly by SQLite media_id.
type ResolvedMedia struct {
	ID        string
	AbsPath   string
	MediaType string // image | video | audio
	Width     int
	Height    int
	Frames    int
	FPS       float64
	DurationS float64
	HasAudio  bool
}

// CompileContext provides environment roots, hardware snapshot, and strict resolvers to Compile().
type CompileContext struct {
	Device       int
	ModelsDir    string
	ModelRoots   []string
	Hardware     *HardwareSnapshot
	LookupMedia  func(mediaID string) (*ResolvedMedia, error)
	ResolveAsset func(subdir, bareName string) (string, error)
	PreviewOnly  bool
}

// RefInput references a user-uploaded media asset strictly by media_id.
type RefInput struct {
	MediaID     string `json:"media_id"`
	SizeSpec    string `json:"size_spec,omitempty"`    // e.g. 0.23mp, 0.28mp, 0.92mp, 640x768, match, max
	WindowScope string `json:"window_scope,omitempty"` // e.g. w0, w0-2, w0,2
	PromptOnly  bool   `json:"prompt_only,omitempty"`  // appends :prompt
}

// RefModInput selects a pre-encoded RefMod in $TELA_MODELS/refmods/.
type RefModInput struct {
	Name     string  `json:"name"`
	Strength float64 `json:"strength,omitempty"` // default 1.0
	Copies   int     `json:"copies,omitempty"`   // default 1 (1..10)
}

// LoRAInput configures a LoRA adapter attached to the DiT checkpoint.
type LoRAInput struct {
	Name     string  `json:"name"`
	Strength float64 `json:"strength,omitempty"` // default 1.0
	Mode     string  `json:"mode,omitempty"`     // auto | fold | branch | ref
}

// UpscalerInput configures RelayVSR or SeedVR2 (standalone or chained post-upscale).
type UpscalerInput struct {
	Model       string   `json:"model"`                  // relayvsr | relayvsr-x2 | relayvsr-x4 | seedvr2 | seedvr2-7b | <bare.safetensors>
	Scale       int      `json:"scale,omitempty"`        // 1 | 2 | 4
	Quant       string   `json:"quant,omitempty"`        // auto | int8 | bf16
	VAE         string   `json:"vae,omitempty"`          // optional bare VAE filename
	Detail      *float64 `json:"detail,omitempty"`       // RelayVSR 0..1
	Interval    int      `json:"interval,omitempty"`     // RelayVSR keyframe stride
	ColorFix    string   `json:"color_fix,omitempty"`    // SeedVR2 lab | wavelet | adain | off
	Batch       int      `json:"batch,omitempty"`        // SeedVR2 4k+1
	Overlap     int      `json:"overlap,omitempty"`      // SeedVR2 overlap
	Tile        int      `json:"tile,omitempty"`         // SeedVR2 tile px
	TileOverlap int      `json:"tile_overlap,omitempty"` // SeedVR2 tile overlap px
	Noise       *float64 `json:"noise,omitempty"`        // SeedVR2 noise scale
	Seed        *int64   `json:"seed,omitempty"`
}

// LatentUpscalerInput configures MiniMax-H3 two-stage latent lifting (--latent-upscaler).
type LatentUpscalerInput struct {
	Model      string   `json:"model"`
	SplitSteps string   `json:"split_steps,omitempty"` // e.g. 6+2
	Size       string   `json:"size,omitempty"`        // e.g. 1920x1088
	Scale      int      `json:"scale,omitempty"`
	Denoise    *float64 `json:"denoise,omitempty"`
}

// ControlNetInput configures structure control (--controlnet + --control).
type ControlNetInput struct {
	Model          string  `json:"model"`
	ControlMediaID string  `json:"control_media_id"`
	Strength       float64 `json:"strength,omitempty"`
	Start          float64 `json:"start,omitempty"`
	End            float64 `json:"end,omitempty"`
}

// InpaintInput configures localized inpainting & optional FaceFix (--canvas + --mask).
type InpaintInput struct {
	CanvasMediaID string   `json:"canvas_media_id"`
	MaskMediaID   string   `json:"mask_media_id,omitempty"`
	MaskInvert    bool     `json:"mask_invert,omitempty"`
	MaskGrowPx    int      `json:"mask_grow_px,omitempty"`
	MaskFeatherPx int      `json:"mask_feather_px,omitempty"`
	Denoise       *float64 `json:"denoise,omitempty"`
	DiffDiffusion string   `json:"diff_diffusion,omitempty"` // auto | on | off
	FaceFix       bool     `json:"facefix,omitempty"`
}

// CompileRequest is the canonical frontend/API payload compiled by internal/compiler (Single Source of Truth).
type CompileRequest struct {
	Mode       string `json:"mode"`                 // video | swap | image | upscale | refmod | quantize
	Checkpoint string `json:"checkpoint,omitempty"` // bare filename in diffusion_models/
	Prompt     string `json:"prompt,omitempty"`
	PromptNeg  string `json:"prompt_neg,omitempty"`

	Refs              []RefInput    `json:"refs,omitempty"`
	RefMods           []RefModInput `json:"refmods,omitempty"`
	InputMediaID      string        `json:"input_media_id,omitempty"`
	FirstFrameMediaID string        `json:"first_frame_media_id,omitempty"`
	LastFrameMediaID  string        `json:"last_frame_media_id,omitempty"`
	DubMediaID        string        `json:"dub_media_id,omitempty"`

	LoRAs       []LoRAInput `json:"loras,omitempty"`
	DWDAdapter  string      `json:"dwd_adapter,omitempty"`
	Dials       []string    `json:"dials,omitempty"`
	TextEncoder string      `json:"text_encoder,omitempty"`
	PlatoKey    string      `json:"plato_key,omitempty"`

	VideoVAE string `json:"video_vae,omitempty"`
	ImageVAE string `json:"image_vae,omitempty"` // auto | off | <bare.safetensors>
	AudioVAE string `json:"audio_vae,omitempty"`
	VAE      string `json:"vae,omitempty"` // Ideogram Flux.2 VAE

	DiTQuant    string `json:"dit_quant,omitempty"`     // auto | bf16 | int8 | w4a4 | w4a8 | nvfp4 | nvfp4a8
	TextQuant   string `json:"text_quant,omitempty"`    // auto | int8 | int4 | w4a8 | nvfp4 | nvfp4a8 | bf16
	AttnQuant   string `json:"attn_quant,omitempty"`    // auto | fp4 | fp8 | int8
	VAEEncQuant string `json:"vae_enc_quant,omitempty"` // auto | int8 | fp16
	VAEDecQuant string `json:"vae_dec_quant,omitempty"` // auto | int8 | int8:bf16 | int4

	Size    string  `json:"size,omitempty"` // WxH | 0.57mp | auto
	Width   int     `json:"width,omitempty"`
	Height  int     `json:"height,omitempty"`
	Frames  int     `json:"frames,omitempty"`
	Seconds float64 `json:"seconds,omitempty"`
	Seed    int64   `json:"seed"`

	Sampler  string   `json:"sampler,omitempty"`
	Steps    int      `json:"steps,omitempty"`
	Knots    string   `json:"knots,omitempty"`
	CFG      *float64 `json:"cfg,omitempty"`
	Shift    string   `json:"shift,omitempty"`
	Guidance string   `json:"guidance,omitempty"`
	SLG      string   `json:"slg,omitempty"`

	Audio        string `json:"audio,omitempty"` // auto | generate | forced | none | forced:<start>-<end>
	AudioMediaID string `json:"audio_media_id,omitempty"`
	AudioWindow  string `json:"audio_window,omitempty"` // e.g. 0.4s-2.8s

	Snapback      *bool    `json:"snapback,omitempty"`       // Ideogram 4.6
	Remake        bool     `json:"remake,omitempty"`         // Viggle Remake
	RemakeVariant string   `json:"remake_variant,omitempty"` // swap | edit
	Pins          string   `json:"pins,omitempty"`           // e.g. none,0 or 12,184
	KeyframeUntil *float64 `json:"keyframe_until,omitempty"`

	Spark             string   `json:"spark,omitempty"`               // auto | on | off
	SparkTopK         *float64 `json:"spark_topk,omitempty"`
	SparkWarmup       *float64 `json:"spark_warmup,omitempty"`
	SparkMinRows      *int     `json:"spark_min_rows,omitempty"`
	SparkTau          *float64 `json:"spark_tau,omitempty"`
	SparkReblockReuse string   `json:"spark_reblock_reuse,omitempty"` // auto | on | off

	StepCache       string   `json:"step_cache,omitempty"` // off | tea | taylor | reuse
	StepCacheThresh *float64 `json:"step_cache_thresh,omitempty"`
	RefCache        string   `json:"ref_cache,omitempty"` // off | auto | dna | dna:0,3
	RefTokens       string   `json:"ref_tokens,omitempty"`
	RefVLMDrop      string   `json:"ref_vlm_drop,omitempty"`
	CUDAGraph       string   `json:"cuda_graph,omitempty"`   // off | on | auto
	SwiGLUQuant     string   `json:"swiglu_quant,omitempty"` // on | off

	WindowFrames  int    `json:"window_frames,omitempty"`
	WindowOverlap int    `json:"window_overlap,omitempty"`
	WindowBlend   string `json:"window_blend,omitempty"` // auto | pin | average | warmup:4:5
	WindowRoPE    string `json:"window_rope,omitempty"`  // local | global

	VRAMBudget string `json:"vram_budget,omitempty"` // auto | 3gb | 6gb | 8gb | 12gb | 16gb | 24gb | 7230mb
	RAMBudget  string `json:"ram_budget,omitempty"`
	GPULimit   string `json:"gpu_limit,omitempty"`

	CRF    *int   `json:"crf,omitempty"`
	PixFmt string `json:"pix_fmt,omitempty"` // yuv420p | yuv444p

	PostUpscale   *UpscalerInput       `json:"post_upscale,omitempty"`
	LatentUpscale *LatentUpscalerInput `json:"latent_upscale,omitempty"`
	ControlNet    *ControlNetInput     `json:"controlnet,omitempty"`
	Inpaint       *InpaintInput        `json:"inpaint,omitempty"`

	ShotsJSON string `json:"shots_json,omitempty"` // CLI-only --shots

	// Mode == "refmod"
	RefModOutputName  string `json:"refmod_output_name,omitempty"`
	RefModLabel       string `json:"refmod_label,omitempty"`
	RefModConcept     string `json:"refmod_concept,omitempty"`
	RefModDescription string `json:"refmod_description,omitempty"`
	RefModRetention   string `json:"refmod_retention,omitempty"`
	RefModDtype       string `json:"refmod_dtype,omitempty"` // f32 | f16 | bf16
	RefModMaskMediaID string `json:"refmod_mask_media_id,omitempty"`

	// Mode == "quantize"
	QuantizeInputCheckpoint string `json:"quantize_input_checkpoint,omitempty"`
	QuantizeOutputName      string `json:"quantize_output_name,omitempty"`
	QuantizeFormat          string `json:"quantize_format,omitempty"`   // int4 | nvfp4
	QuantizeHadamard        string `json:"quantize_hadamard,omitempty"` // none | 16
}

// CompileIssue represents a structured upfront validation warning or error.
type CompileIssue struct {
	Code    string `json:"code"`
	Field   string `json:"field,omitempty"`
	Message string `json:"message"`
}

// VRAMEstimate gives upfront memory and streaming feedback for the UI footer.
type VRAMEstimate struct {
	ResidentWeightsGB float64 `json:"resident_weights_gb"`
	ActivationsGB     float64 `json:"activations_gb"`
	EstimatedPeakGB   float64 `json:"estimated_peak_gb"`
	EffectiveBudgetGB float64 `json:"effective_budget_gb,omitempty"`
	WillStream        bool    `json:"will_stream"`
	WillAutoWindow    bool    `json:"will_auto_window"`
	Summary           string  `json:"summary"`
}

// CompileResult is the unified output of Compile(): profile hash, execution plan, HTTP/CLI payloads,
// sidecar spec, VRAM estimate, and upfront diagnostics.
type CompileResult struct {
	Valid             bool           `json:"valid"`
	Mode              string         `json:"mode"`
	Family            string         `json:"family"` // h3 | ideogram4 | viggle | upscaler
	ExecutionStrategy string         `json:"execution_strategy"` // serve | cli
	ServeEndpoint     string         `json:"serve_endpoint,omitempty"`
	EngineProfileHash string         `json:"engine_profile_hash,omitempty"`
	StartupArgs       []string       `json:"startup_args,omitempty"`
	ServePayload      map[string]any `json:"serve_payload,omitempty"`
	CLIArgs           []string       `json:"cli_args"`
	CLICommand        string         `json:"cli_command"`
	OutputExt         string         `json:"output_ext"`
	Width             int            `json:"width,omitempty"`
	Height            int            `json:"height,omitempty"`
	Frames            int            `json:"frames,omitempty"`
	SnappedFromFrames int            `json:"snapped_from_frames,omitempty"`
	WindowCount       int            `json:"window_count,omitempty"`
	ResolvedSeed      int64          `json:"resolved_seed"`
	CompareMediaID    string         `json:"compare_media_id,omitempty"`
	SidecarSpec       map[string]any `json:"sidecar_spec,omitempty"`
	VRAMEstimate      VRAMEstimate   `json:"vram_estimate"`
	Warnings          []CompileIssue `json:"warnings"`
	Errors            []CompileIssue `json:"errors"`
}
