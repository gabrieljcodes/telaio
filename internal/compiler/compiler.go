package compiler

import (
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"fmt"
	"strconv"
	"strings"

	"github.com/telaio/telaio/internal/security"
)

var (
	validSamplers = map[string]bool{
		"lcm": true, "euler": true, "piflow": true, "res_2s": true, "euler_ancestral": true,
		"res_multistep": true, "dpmpp_2m": true, "dpmpp_2m_sde": true, "er_sde": true, "dpmpp_3m_sde": true,
	}
	multistepSamplers = map[string]bool{
		"res_multistep": true, "dpmpp_2m": true, "dpmpp_2m_sde": true, "er_sde": true, "dpmpp_3m_sde": true,
	}
	upscalerAliases = map[string]bool{
		"relayvsr": true, "relayvsr-x2": true, "relayvsr-x4": true,
		"seedvr2": true, "seedvr2-3b": true, "seedvr2-7b": true,
	}
)

// Compile validates a CompileRequest upfront, resolves media IDs and model assets safely,
// computes EngineProfileHash, chooses serve vs CLI strategy, builds HTTP/CLI payloads,
// estimates VRAM, and builds a `--from`-compatible sidecar spec.
func Compile(req CompileRequest, ctx CompileContext) *CompileResult {
	res := &CompileResult{
		Mode:     strings.ToLower(strings.TrimSpace(req.Mode)),
		Warnings: []CompileIssue{},
		Errors:   []CompileIssue{},
	}
	if res.Mode == "" {
		res.Mode = "video"
	}

	addErr := func(code, field, msg string) {
		res.Errors = append(res.Errors, CompileIssue{Code: code, Field: field, Message: msg})
	}
	addWarn := func(code, field, msg string) {
		res.Warnings = append(res.Warnings, CompileIssue{Code: code, Field: field, Message: msg})
	}

	// Hardware / GPU arch upfront check
	var caps Capabilities
	var gpuCC int
	var gpuVRAMTotalMB uint64
	telaVersion := "0.5.20"
	if ctx.Hardware != nil {
		caps = ctx.Hardware.Capabilities
		gpuCC = ctx.Hardware.GPUCC
		gpuVRAMTotalMB = ctx.Hardware.VRAMTotalMB
		if ctx.Hardware.TelaVersion != "" {
			telaVersion = ctx.Hardware.TelaVersion
		}
		if !ctx.Hardware.ArchSupported {
			msg := ctx.Hardware.ArchWarning
			if msg == "" {
				msg = "Unsupported GPU architecture for sfumato-ai/tela."
			}
			addErr("unsupported_gpu_arch", "gpu", msg)
		}
	} else {
		// Default optimistic caps when caller passes nil Hardware in pure compiler tests.
		caps = Capabilities{
			HasServe: true, HasServeAPIKeyFile: true, HasServeAllowLocalPaths: true, HasServeEventsSSE: true,
			HasIdeogram: true, HasUpscaler: true, HasLatentUpscaler: true, HasPlatoKey: true,
			HasControlNet: true, HasDials: true, HasRefMod: true, HasQuantize: true,
		}
	}

	resolveAsset := ctx.ResolveAsset
	if resolveAsset == nil && len(ctx.ModelRoots) > 0 {
		resolveAsset = func(subdir, bareName string) (string, error) {
			return security.ResolveAssetInRoots(ctx.ModelRoots, subdir, bareName)
		}
	}

	checkAsset := func(field, subdir, bareName string) string {
		clean := strings.TrimSpace(bareName)
		if clean == "" {
			return ""
		}
		if err := security.ValidateBareAssetName(clean); err != nil {
			addErr("invalid_asset_name", field, err.Error())
			return clean
		}
		if resolveAsset != nil {
			if _, err := resolveAsset(subdir, clean); err != nil {
				if ctx.PreviewOnly {
					addWarn("asset_not_installed", field, fmt.Sprintf("%s/%s not found in configured model roots", subdir, clean))
				} else {
					addErr("asset_not_installed", field, fmt.Sprintf("%s/%s not found in configured model roots", subdir, clean))
				}
			}
		}
		return clean
	}

	lookupMedia := func(field, mediaID string) *ResolvedMedia {
		id := strings.TrimSpace(mediaID)
		if id == "" {
			return nil
		}
		if strings.ContainsAny(id, "/\\:\x00\r\n") || strings.Contains(id, "..") {
			addErr("invalid_media_id", field, fmt.Sprintf("media_id %q must be a registered SQLite media ID, never a filesystem path", id))
			return nil
		}
		if ctx.LookupMedia == nil {
			addErr("media_lookup_unavailable", field, "media lookup resolver is not configured")
			return nil
		}
		m, err := ctx.LookupMedia(id)
		if err != nil || m == nil {
			addErr("media_not_found", field, fmt.Sprintf("unknown media_id %q", id))
			return nil
		}
		return m
	}

	// Dispatch special CLI-only subcommands first.
	switch res.Mode {
	case "refmod":
		return compileRefMod(req, ctx, res, caps, addErr, addWarn, lookupMedia)
	case "quantize":
		return compileQuantize(req, ctx, res, caps, gpuCC, addErr, addWarn, checkAsset)
	case "video", "swap", "image", "upscale":
		// handled below
	default:
		addErr("invalid_mode", "mode", fmt.Sprintf("unsupported mode %q (expected video, swap, image, upscale, refmod, quantize)", res.Mode))
		res.Valid = false
		return res
	}

	// Determine seed (preview keeps -1 verbatim; execution resolves -1 to cryptographic 32-bit seed).
	resolvedSeed := req.Seed
	if resolvedSeed < 0 {
		if !ctx.PreviewOnly {
			resolvedSeed = randomSeed32()
		}
	}
	res.ResolvedSeed = resolvedSeed

	// Standalone upscale vs generative family detection.
	ckpt := strings.TrimSpace(req.Checkpoint)
	isStandaloneUpscale := res.Mode == "upscale"
	var family string
	if isStandaloneUpscale {
		family = "upscaler"
	} else {
		if ckpt == "" {
			addErr("checkpoint_required", "checkpoint", "explicit checkpoint is required (telaio never relies on implicit presets/default.txt)")
		} else {
			ckpt = checkAsset("checkpoint", "diffusion_models", ckpt)
		}
		family = detectFamily(ckpt, req.Remake)
	}
	res.Family = family

	// Capability checks against installed tela binary.
	if family == "ideogram4" && !caps.HasIdeogram {
		addErr("capability_missing_ideogram", "checkpoint", fmt.Sprintf("installed tela (%s) does not support Ideogram 4.6; upgrade tela to v0.5.20+", telaVersion))
	}
	if (isStandaloneUpscale || req.PostUpscale != nil) && !caps.HasUpscaler {
		addErr("capability_missing_upscaler", "post_upscale", fmt.Sprintf("installed tela (%s) does not support native --upscaler (RelayVSR/SeedVR2); upgrade tela to v0.5.20+", telaVersion))
	}
	if strings.TrimSpace(req.PlatoKey) != "" && !caps.HasPlatoKey {
		addErr("capability_missing_plato_key", "plato_key", fmt.Sprintf("installed tela (%s) does not support --plato-key; upgrade tela to v0.5.20+", telaVersion))
	}
	if req.ControlNet != nil && !caps.HasControlNet {
		addErr("capability_missing_controlnet", "controlnet", fmt.Sprintf("installed tela (%s) does not support --controlnet; upgrade tela to v0.5.20+", telaVersion))
	}
	if req.LatentUpscale != nil && !caps.HasLatentUpscaler {
		addErr("capability_missing_latent_upscaler", "latent_upscale", fmt.Sprintf("installed tela (%s) does not support --latent-upscaler; upgrade tela to v0.5.20+", telaVersion))
	}
	if len(req.Dials) > 0 && !caps.HasDials {
		addErr("capability_missing_dials", "dials", fmt.Sprintf("installed tela (%s) does not support --dial; upgrade tela to v0.5.20+", telaVersion))
	}

	// Mode vs family consistency.
	isImage := res.Mode == "image" || family == "ideogram4" || strings.Contains(strings.ToLower(ckpt), "h3_image") || strings.Contains(strings.ToLower(ckpt), "h3-image")
	if family == "ideogram4" && (res.Mode == "video" || res.Mode == "swap" || req.Frames > 1) {
		addErr("ideogram_image_only", "frames", "Ideogram 4.6 dev is an image-only model (--frames must be 1)")
	}
	if (strings.Contains(strings.ToLower(ckpt), "h3_image") || strings.Contains(strings.ToLower(ckpt), "h3-image")) && req.Frames > 1 {
		addErr("h3_image_single_frame_only", "frames", "MiniMax-H3-Image has no temporal/audio heads (--frames must be 1)")
	}

	// Resolve all referenced media assets strictly by media_id.
	refs := append([]RefInput(nil), req.Refs...)
	if isStandaloneUpscale && len(refs) == 0 && strings.TrimSpace(req.InputMediaID) != "" {
		refs = append(refs, RefInput{MediaID: req.InputMediaID})
	}

	var (
		resolvedRefSpecs []string
		refImages        int
		refVideos        int
		refAudios        int
		videoHasAudio    bool
		usesLocalMedia   bool
	)
	for idx, rf := range refs {
		field := fmt.Sprintf("refs[%d]", idx)
		m := lookupMedia(field, rf.MediaID)
		if m == nil {
			continue
		}
		usesLocalMedia = true
		if res.CompareMediaID == "" {
			res.CompareMediaID = m.ID
		}
		switch m.MediaType {
		case "image":
			refImages++
		case "video":
			refVideos++
			if m.HasAudio {
				videoHasAudio = true
			}
		case "audio":
			refAudios++
		}

		// Validate ref modifiers per modality.
		spec := m.AbsPath
		sz := strings.TrimSpace(rf.SizeSpec)
		if sz != "" {
			lowSz := strings.ToLower(sz)
			if (lowSz == "match" || lowSz == "max") && m.MediaType != "image" {
				addErr("ref_modifier_image_only", field, fmt.Sprintf(":%s modifier applies to image refs only (got %s)", lowSz, m.MediaType))
			} else if lowSz != "match" && lowSz != "max" && !whSizeRe.MatchString(lowSz) && !mpSizeRe.MatchString(lowSz) {
				addErr("invalid_ref_size", field, fmt.Sprintf("invalid ref size modifier %q", sz))
			} else {
				spec += ":" + sz
			}
		}
		if ws := strings.TrimSpace(rf.WindowScope); ws != "" {
			if m.MediaType == "audio" {
				addErr("ref_window_audio_unsupported", field, ":w<spec> window scoping applies to image/video refs only")
			} else {
				if !strings.HasPrefix(ws, "w") {
					ws = "w" + ws
				}
				spec += ":" + ws
			}
		}
		if rf.PromptOnly {
			if m.MediaType == "audio" {
				addErr("prompt_ref_audio_unsupported", field, ":prompt modifier is not allowed on standalone audio refs")
			} else if family == "viggle" || req.Remake {
				addErr("prompt_ref_remake_unsupported", field, ":prompt modifier is not supported with Viggle Remake")
			} else {
				spec += ":prompt"
			}
		}
		resolvedRefSpecs = append(resolvedRefSpecs, spec)
	}

	if isStandaloneUpscale {
		if len(resolvedRefSpecs) == 0 {
			addErr("upscale_input_required", "input_media_id", "standalone upscale requires an input image or video media_id")
		} else if refVideos > 0 {
			isImage = false
		} else {
			isImage = true
		}
	}

	var firstFramePath, lastFramePath, dubPath, audioFilePath string
	if m := lookupMedia("first_frame_media_id", req.FirstFrameMediaID); m != nil {
		firstFramePath = m.AbsPath
		usesLocalMedia = true
		if isImage {
			addErr("first_frame_requires_video", "first_frame_media_id", "--first-frame requires multi-frame video mode")
		}
	}
	if m := lookupMedia("last_frame_media_id", req.LastFrameMediaID); m != nil {
		lastFramePath = m.AbsPath
		usesLocalMedia = true
		if isImage {
			addErr("last_frame_requires_video", "last_frame_media_id", "--last-frame requires multi-frame video mode")
		}
	}
	if m := lookupMedia("dub_media_id", req.DubMediaID); m != nil {
		dubPath = m.AbsPath
		usesLocalMedia = true
		isImage = false
		if res.CompareMediaID == "" {
			res.CompareMediaID = m.ID
		}
	}
	if m := lookupMedia("audio_media_id", req.AudioMediaID); m != nil {
		audioFilePath = m.AbsPath
		usesLocalMedia = true
	}

	// Prompt requirement check
	if !isStandaloneUpscale && strings.TrimSpace(req.Prompt) == "" && strings.TrimSpace(req.ShotsJSON) == "" {
		addErr("prompt_required", "prompt", "prompt is required for generative renders")
	}
	if family == "ideogram4" && strings.Contains(req.Prompt, "<Picture ") {
		addWarn("ideogram_uses_natural_prose_refs", "prompt", `Ideogram 4.6 uses natural prose ("the woman from the first image") rather than MiniMax-H3 <Picture N> tags`)
	}
	if (res.Mode == "swap" || (family == "h3" && refVideos > 0)) && len(strings.TrimSpace(req.Prompt)) > 0 && len(strings.TrimSpace(req.Prompt)) < 60 && !strings.Contains(req.Prompt, "subject_definitions:") {
		addWarn("ref2va_short_prompt_collapse", "prompt", "short single-sentence prompts on Ref2VA frequently collapse into copying <Video 1>; consider using the 6-section H3 prompt template")
	}

	// Geometry (resolution & frames on 17k+5 grid).
	width, height, sizeLabel := resolveGeometry(req, family, isImage, isStandaloneUpscale, addErr)
	res.Width = width
	res.Height = height

	frames := 1
	if !isImage {
		if req.Frames > 0 {
			snapped := RoundUpH3Frames(req.Frames)
			if snapped != req.Frames {
				res.SnappedFromFrames = req.Frames
				addWarn("frames_snapped_to_17k5", "frames", fmt.Sprintf("frame count %d rounded up to %d on MiniMax-H3's 17k+5 grid", req.Frames, snapped))
			}
			frames = snapped
		} else if req.Seconds > 0 {
			frames = SecondsToH3Frames(req.Seconds)
		} else if !isStandaloneUpscale {
			frames = 73
		} else {
			frames = 0 // standalone video upscale preserves native source frames
		}
	}
	res.Frames = frames

	if isImage {
		res.OutputExt = ".png"
		if refVideos > 0 && !isStandaloneUpscale {
			addErr("image_rejects_video_ref", "refs", "single-frame image render cannot accept video references")
		}
	} else {
		res.OutputExt = ".mp4"
	}

	// Quantization & precision checks.
	ckptLow := strings.ToLower(ckpt)
	isNVFP4Ckpt := strings.Contains(ckptLow, "nvfp4")
	isINT4Ckpt := strings.Contains(ckptLow, "int4") || strings.Contains(ckptLow, "w4a8") || strings.Contains(ckptLow, "w4a4")
	isINT8Ckpt := strings.Contains(ckptLow, "int8")
	isBF16Ckpt := strings.Contains(ckptLow, "bf16") && !isINT8Ckpt && !isINT4Ckpt && !isNVFP4Ckpt

	ditQuant := strings.ToLower(strings.TrimSpace(req.DiTQuant))
	if ditQuant == "" || ditQuant == "auto" {
		switch {
		case isNVFP4Ckpt:
			ditQuant = "nvfp4"
		case isINT4Ckpt:
			ditQuant = "w4a8"
		case isBF16Ckpt:
			ditQuant = "bf16"
		default:
			ditQuant = "int8"
		}
	} else if ditQuant == "int4" {
		ditQuant = "w4a8"
	}
	isLowBitDiT := isNVFP4Ckpt || isINT4Ckpt || ditQuant == "w4a8" || ditQuant == "w4a4" || ditQuant == "nvfp4" || ditQuant == "nvfp4a8"

	if family == "ideogram4" {
		if ditQuant != "int8" && ditQuant != "bf16" {
			addErr("ideogram_invalid_dit_quant", "dit_quant", fmt.Sprintf("Ideogram 4.6 only supports dit=int8 or dit=bf16 (got %q)", ditQuant))
		}
		if isINT8Ckpt && ditQuant == "bf16" {
			addErr("ideogram_int8_ckpt_rejects_bf16", "dit_quant", "pre-quantized ideogram_4.6_int8_convrot.safetensors rejects dit=bf16")
		}
	}
	if gpuCC > 0 && gpuCC < 120 {
		if ditQuant == "nvfp4" || ditQuant == "nvfp4a8" || isNVFP4Ckpt {
			addErr("blackwell_required_for_nvfp4", "dit_quant", fmt.Sprintf("NVFP4 requires Blackwell (sm_120/sm_121); detected sm_%d", gpuCC))
		}
		if strings.EqualFold(strings.TrimSpace(req.AttnQuant), "fp4") {
			addErr("blackwell_required_for_attn_fp4", "attn_quant", fmt.Sprintf("attn=fp4 requires Blackwell (sm_120/sm_121); detected sm_%d", gpuCC))
		}
	}
	if gpuCC >= 90 {
		if ditQuant == "w4a4" {
			addErr("w4a4_unsupported_on_sm90_plus", "dit_quant", fmt.Sprintf("dit=w4a4 is only supported on sm_86/sm_89 (detected sm_%d); use w4a8 or nvfp4", gpuCC))
		}
		if strings.EqualFold(strings.TrimSpace(req.VAEDecQuant), "int4") {
			addErr("vae_int4_unsupported_on_sm90_plus", "vae_dec_quant", fmt.Sprintf("vae-video-dec=int4 is only supported on sm_86/sm_89 (detected sm_%d)", gpuCC))
		}
	}

	// Text encoder & Plato Key validation.
	textEncoder := checkAsset("text_encoder", "text_encoders", req.TextEncoder)
	platoKey := checkAsset("plato_key", "plato_keys", req.PlatoKey)
	if (family == "h3" || family == "viggle") && textEncoder != "" && platoKey == "" {
		teLow := strings.ToLower(textEncoder)
		if strings.Contains(teLow, "2b") || strings.Contains(teLow, "4b") || strings.Contains(teLow, "8b") {
			addErr("plato_key_required_for_small_qwen", "plato_key", "small Qwen3-VL (2B/4B/8B) text encoders on MiniMax-H3 require a matching --plato-key")
		}
	}

	// Explicit VAE overrides (MUST be emitted BEFORE --quant flags!).
	videoVAE := checkAsset("video_vae", "vae", req.VideoVAE)
	audioVAE := checkAsset("audio_vae", "vae", req.AudioVAE)
	ideogramVAE := checkAsset("vae", "vae", req.VAE)
	imageVAE := strings.TrimSpace(req.ImageVAE)
	if imageVAE != "" && !strings.EqualFold(imageVAE, "auto") && !strings.EqualFold(imageVAE, "off") {
		imageVAE = checkAsset("image_vae", "vae", imageVAE)
	}
	dwdAdapter := checkAsset("dwd_adapter", "loras", req.DWDAdapter)
	if dwdAdapter != "" && isLowBitDiT {
		addErr("dwd_requires_int8_or_bf16", "dwd_adapter", "pi-H3 --dwd-adapter requires an INT8 or BF16 base checkpoint")
	}

	// LoRAs validation & :fold vs :branch hard rule.
	var loraSpecs []string
	var accelCount int
	seenLoRA := map[string]bool{}
	if !isStandaloneUpscale {
		if family == "viggle" && len(req.LoRAs) > 0 {
			addWarn("viggle_ignores_loras", "loras", "Viggle Remake runs with --lora none; ignoring extra LoRAs")
		} else {
			for idx, lr := range req.LoRAs {
				field := fmt.Sprintf("loras[%d]", idx)
				name := checkAsset(field, "loras", lr.Name)
				if name == "" {
					continue
				}
				lowName := strings.ToLower(name)
				if seenLoRA[lowName] {
					addWarn("duplicate_lora", field, fmt.Sprintf("duplicate LoRA %q ignored; raise strength instead of stacking twice", name))
					continue
				}
				seenLoRA[lowName] = true
				if isAccelLoRAName(lowName) {
					accelCount++
				}

				strength := lr.Strength
				if strength == 0 {
					strength = 1.0
				}
				if strength < 0 || strength > 2.0 {
					addErr("invalid_lora_strength", field, fmt.Sprintf("LoRA strength %v out of [0.0, 2.0]", strength))
				}

				mode := strings.ToLower(strings.TrimSpace(lr.Mode))
				if mode == "" || mode == "auto" {
					if isLowBitDiT {
						mode = "branch"
					} else {
						mode = "fold"
					}
				}
				switch mode {
				case "fold":
					if isLowBitDiT {
						addErr("lora_fold_unsupported_on_4bit", field, fmt.Sprintf("LoRA %q cannot use :fold on 4-bit checkpoint %q; use :branch", name, ckpt))
					}
				case "branch":
					if !isLowBitDiT && isINT8Ckpt {
						addWarn("int8_branch_disables_fused_kernels", field, fmt.Sprintf("LoRA %q with :branch on INT8 disables fused quant_norm/swiglu_quant kernels; prefer :fold on INT8", name))
					}
				case "ref":
					// CodecOPSD :ref LoRA
				default:
					addErr("invalid_lora_mode", field, fmt.Sprintf("invalid LoRA mode %q (expected auto, fold, branch, ref)", mode))
				}
				loraSpecs = append(loraSpecs, fmt.Sprintf("%s:%g:%s", name, strength, mode))
			}
		}
		if accelCount >= 2 {
			addWarn("multiple_accel_loras", "loras", "multiple distilled/turbo LoRAs stacked simultaneously; this usually degrades quality")
		}
	}

	// RefMods validation.
	var refModSpecs []string
	for idx, rm := range req.RefMods {
		field := fmt.Sprintf("refmods[%d]", idx)
		name := strings.TrimSpace(rm.Name)
		if name == "" {
			continue
		}
		fileName := name
		if !strings.HasSuffix(strings.ToLower(fileName), ".safetensors") {
			fileName += ".safetensors"
		}
		_ = checkAsset(field, "refmods", fileName)
		s := rm.Strength
		if s == 0 {
			s = 1.0
		}
		if s < 0 || s > 1.0 {
			addErr("invalid_refmod_strength", field, fmt.Sprintf("refmod strength %v must be in [0.0, 1.0]", s))
		}
		copies := rm.Copies
		if copies == 0 {
			copies = 1
		}
		if copies < 1 || copies > 10 {
			addErr("invalid_refmod_copies", field, fmt.Sprintf("refmod copies %d must be in 1..10", copies))
		}
		bare := strings.TrimSuffix(name, ".safetensors")
		if copies > 1 {
			refModSpecs = append(refModSpecs, fmt.Sprintf("%s:%g:%d", bare, s, copies))
		} else if s != 1.0 {
			refModSpecs = append(refModSpecs, fmt.Sprintf("%s:%g", bare, s))
		} else {
			refModSpecs = append(refModSpecs, bare)
		}
	}

	// Sampler, CFG, Shift, Knots, Steps.
	cfgVal := 1.0
	if req.CFG != nil {
		cfgVal = *req.CFG
	}
	if cfgVal < 0 {
		addErr("invalid_cfg", "cfg", "cfg must be >= 0")
	}

	sampler := strings.ToLower(strings.TrimSpace(req.Sampler))
	if sampler != "" && sampler != "auto" && !validSamplers[sampler] {
		addErr("invalid_sampler", "sampler", fmt.Sprintf("unknown sampler %q", req.Sampler))
	}

	knotsCSV, knotSteps, kerr := ValidateKnotsCSV(req.Knots)
	if kerr != nil {
		addErr("invalid_knots", "knots", kerr.Error())
	}

	shiftNorm, serr := NormalizeShift(req.Shift)
	if serr != nil {
		addErr("invalid_shift", "shift", serr.Error())
	}

	// Family-specific sampler/CFG/knots/pins rules.
	var (
		vigglePins    string
		keyframeUntil *float64
		snapbackFlag  *bool
	)
	switch family {
	case "ideogram4":
		if sampler != "" && sampler != "auto" && sampler != "euler" {
			addErr("ideogram_requires_euler", "sampler", fmt.Sprintf("Ideogram 4.6 requires sampler=euler (got %q)", sampler))
		}
		sampler = "euler"
		if cfgVal > 1.0 {
			addErr("ideogram_requires_cfg_1", "cfg", fmt.Sprintf("Ideogram 4.6 is CFG-free and requires cfg=1.0 (got %g)", cfgVal))
		}
		cfgVal = 1.0
		if strings.TrimSpace(req.PromptNeg) != "" {
			addErr("ideogram_rejects_negative_prompt", "prompt_neg", "Ideogram 4.6 does not support --prompt-neg")
		}
		if req.Snapback != nil {
			v := *req.Snapback
			snapbackFlag = &v
		} else if refImages > 0 {
			v := true
			snapbackFlag = &v
		}
		if snapbackFlag != nil && *snapbackFlag && refImages >= 2 && (width > 0 || height > 0) {
			addWarn("ideogram_multiref_snapback", "snapback", "multi-ref fusion with custom size usually works better with --snapback off")
		}
	case "viggle":
		sampler = "euler"
		if cfgVal > 1.0 {
			addErr("viggle_requires_cfg_1", "cfg", "Viggle Remake requires cfg=1.0")
		}
		cfgVal = 1.0
		if refVideos != 1 {
			addErr("viggle_requires_one_guide", "refs", fmt.Sprintf("Viggle Remake requires exactly 1 guide video ref (got %d)", refVideos))
		}
		if refImages+len(refModSpecs) < 1 {
			addErr("viggle_requires_sheet_or_refmod", "refs", "Viggle Remake requires at least 1 character sheet image ref or --refmod")
		}
		if frames < 5 {
			addErr("viggle_requires_video", "frames", "Viggle Remake requires video output (--frames >= 5)")
		}
		if knotsCSV == "" && req.Steps == 0 {
			if strings.EqualFold(req.RemakeVariant, "edit") || strings.Contains(ckptLow, "edit") {
				knotsCSV = ViggleEditKnots
				knotSteps = 6
			} else {
				knotsCSV = ViggleSwapKnots
				knotSteps = 6
			}
		}
		if strings.TrimSpace(req.Pins) != "" {
			if err := validatePins(req.Pins, refImages, frames, firstFramePath != "", lastFramePath != ""); err != nil {
				addErr("invalid_pins", "pins", err.Error())
			} else {
				vigglePins = strings.TrimSpace(req.Pins)
			}
			if req.KeyframeUntil != nil {
				ku := *req.KeyframeUntil
				keyframeUntil = &ku
			} else {
				ku := 0.9
				keyframeUntil = &ku
			}
		} else if req.KeyframeUntil != nil {
			ku := *req.KeyframeUntil
			keyframeUntil = &ku
		}
	case "h3":
		if sampler == "" || sampler == "auto" {
			sampler = inferDefaultH3Sampler(dwdAdapter, loraSpecs, knotsCSV)
		}
		if dwdAdapter != "" && cfgVal > 1.0 {
			addErr("dwd_rejects_cfg", "cfg", "--dwd-adapter requires --cfg 1.0")
		}
		if strings.TrimSpace(req.Pins) != "" {
			if err := validatePins(req.Pins, refImages, frames, firstFramePath != "", lastFramePath != ""); err != nil {
				addErr("invalid_pins", "pins", err.Error())
			} else {
				vigglePins = strings.TrimSpace(req.Pins)
			}
		}
		if req.KeyframeUntil != nil {
			ku := *req.KeyframeUntil
			keyframeUntil = &ku
		}
	}

	effectiveSteps := resolveEffectiveSteps(family, req.Steps, knotSteps, dwdAdapter, loraSpecs, ckptLow)

	// Spark & TeaCache & Windowing guards.
	sparkMode := strings.ToLower(strings.TrimSpace(req.Spark))
	if sparkMode == "" || sparkMode == "auto" {
		if family == "h3" || family == "viggle" {
			if !isImage {
				sparkMode = "on"
			} else {
				sparkMode = "off"
			}
		}
	}

	wf := SnapWindowFrames(req.WindowFrames)
	wo := 0
	winBlend := strings.ToLower(strings.TrimSpace(req.WindowBlend))
	sparkReblockReuse := strings.ToLower(strings.TrimSpace(req.SparkReblockReuse))
	if wf > 0 && !isImage {
		wo = SnapWindowOverlap(req.WindowOverlap, wf)
		res.WindowCount = CountH3Windows(frames, wf, wo)
		if cfgVal > 1.0 {
			addErr("window_rejects_cfg", "cfg", "windowed rendering requires --cfg 1.0")
		}
		if dwdAdapter != "" {
			addErr("window_rejects_dwd", "dwd_adapter", "--dwd-adapter cannot be combined with --window-frames")
		}
		if req.ControlNet != nil {
			addErr("window_rejects_controlnet", "controlnet", "--controlnet cannot be combined with --window-frames")
		}
		if keyframeUntil != nil && *keyframeUntil > 0 && (vigglePins != "" || firstFramePath != "" || lastFramePath != "") {
			addErr("window_rejects_keyframe_until", "keyframe_until", "windowed rendering requires --keyframe-until 0 when keyframes/pins are active")
		}
		if multistepSamplers[sampler] && (winBlend == "average" || strings.HasPrefix(winBlend, "warmup")) {
			addErr("window_blend_rejects_multistep", "window_blend", fmt.Sprintf("multistep sampler %q requires --window-blend pin when windowing", sampler))
		}
		// Hard engine guard from docs/cli.md:716 — 4-step windowed renders lose the subject unless spark-reblock-reuse=off.
		if effectiveSteps > 0 && effectiveSteps <= 4 && sparkReblockReuse != "off" {
			sparkReblockReuse = "off"
			addWarn("window_4step_reblock_reuse_off", "spark_reblock_reuse", "forced --spark-reblock-reuse off because --window-frames > 0 with <= 4 steps loses subject continuity otherwise")
		}
	} else {
		res.WindowCount = 1
	}

	// Audio mode resolution.
	audioSpec := ""
	if !isImage && !isStandaloneUpscale {
		audioMode := strings.ToLower(strings.TrimSpace(req.Audio))
		totalAudioTracks := refAudios
		if videoHasAudio {
			totalAudioTracks += refVideos
		}
		if audioFilePath != "" {
			audioSpec = audioFilePath
			if w := strings.TrimSpace(req.AudioWindow); w != "" {
				audioSpec += ":" + w
			}
		} else if audioMode == "" || audioMode == "auto" {
			if dubPath != "" {
				audioSpec = "generate"
			} else if totalAudioTracks >= 2 {
				audioSpec = "generate"
			} else if totalAudioTracks == 1 || (family == "viggle" && refVideos == 1) {
				audioSpec = "forced"
			} else {
				audioSpec = "generate"
			}
		} else {
			audioSpec = audioMode
			if strings.HasPrefix(audioMode, "forced") {
				if totalAudioTracks >= 2 {
					addErr("audio_forced_multi_track", "audio", "--audio forced is rejected with >= 2 audio/video tracks; use --audio generate")
				} else if totalAudioTracks == 0 && family != "viggle" {
					addErr("audio_forced_no_source", "audio", "--audio forced requires a guide video with audio or an audio ref")
				}
			}
		}
	}

	// Upscaler spec (standalone or inline post-upscale).
	var upscalerSpec string
	if req.PostUpscale != nil {
		upscalerSpec = compileUpscalerSpec(req.PostUpscale, checkAsset, addErr)
	} else if isStandaloneUpscale {
		addErr("upscaler_required", "post_upscale", "upscale mode requires post_upscale.model (e.g. relayvsr, relayvsr-x4, seedvr2, seedvr2-7b)")
	}

	// Latent upscaler spec.
	var latentUpscalerSpec string
	if req.LatentUpscale != nil {
		luModel := checkAsset("latent_upscale.model", "latent_upscale_models", req.LatentUpscale.Model)
		if luModel != "" {
			latentUpscalerSpec = luModel
			if req.LatentUpscale.SplitSteps != "" {
				if wf > 0 {
					addErr("latent_upscaler_split_rejects_window", "latent_upscale", "latent upscaler split mode cannot be combined with --window-frames")
				}
				latentUpscalerSpec += ":" + req.LatentUpscale.SplitSteps
			}
			if req.LatentUpscale.Size != "" {
				latentUpscalerSpec += ":size=" + req.LatentUpscale.Size
			} else if req.LatentUpscale.Scale > 0 {
				latentUpscalerSpec += fmt.Sprintf(":x%d", req.LatentUpscale.Scale)
			}
			if req.LatentUpscale.Denoise != nil {
				latentUpscalerSpec += fmt.Sprintf(":denoise=%g", *req.LatentUpscale.Denoise)
			}
		}
	}

	// ControlNet validation.
	var controlNetSpec, controlMediaPath string
	if req.ControlNet != nil {
		cnModel := checkAsset("controlnet.model", "model_patches", req.ControlNet.Model)
		cm := lookupMedia("controlnet.control_media_id", req.ControlNet.ControlMediaID)
		if cm != nil {
			controlMediaPath = cm.AbsPath
			usesLocalMedia = true
		} else {
			addErr("controlnet_media_required", "controlnet.control_media_id", "--controlnet requires a --control media_id")
		}
		if isLowBitDiT {
			addErr("controlnet_requires_int8_bf16", "controlnet", "--controlnet currently supports INT8 and BF16 DiT checkpoints only")
		}
		if isImage {
			addErr("controlnet_video_only", "controlnet", "--controlnet is currently supported on MiniMax-H3 video checkpoints only")
		}
		if req.StepCache != "" && req.StepCache != "off" {
			addErr("controlnet_rejects_step_cache", "step_cache", "--controlnet cannot be combined with --step-cache")
		}
		if req.Inpaint != nil {
			addErr("controlnet_rejects_inpaint", "inpaint", "--controlnet cannot be combined with --canvas/--mask/--facefix")
		}
		if cnModel != "" {
			str := req.ControlNet.Strength
			if str == 0 {
				str = 1.0
			}
			end := req.ControlNet.End
			if end == 0 {
				end = 1.0
			}
			controlNetSpec = fmt.Sprintf("%s:%g:%g:%g", cnModel, str, req.ControlNet.Start, end)
		}
	}

	// Localized Inpaint / FaceFix validation.
	var canvasPath, maskSpec string
	if req.Inpaint != nil {
		cm := lookupMedia("inpaint.canvas_media_id", req.Inpaint.CanvasMediaID)
		if cm != nil {
			canvasPath = cm.AbsPath
			usesLocalMedia = true
			if res.CompareMediaID == "" {
				res.CompareMediaID = cm.ID
			}
		} else {
			addErr("inpaint_canvas_required", "inpaint.canvas_media_id", "--canvas media_id is required for inpainting")
		}
		if req.Inpaint.MaskMediaID != "" {
			mm := lookupMedia("inpaint.mask_media_id", req.Inpaint.MaskMediaID)
			if mm != nil {
				maskSpec = mm.AbsPath
				usesLocalMedia = true
				if req.Inpaint.MaskInvert {
					maskSpec += ":invert"
				}
				if req.Inpaint.MaskGrowPx > 0 {
					maskSpec += fmt.Sprintf(":grow=%d", req.Inpaint.MaskGrowPx)
				}
				if req.Inpaint.MaskFeatherPx > 0 {
					maskSpec += fmt.Sprintf(":feather=%d", req.Inpaint.MaskFeatherPx)
				}
			}
		}
		if req.Inpaint.FaceFix {
			if canvasPath == "" || maskSpec == "" {
				addErr("facefix_requires_canvas_and_mask", "inpaint.facefix", "--facefix requires both --canvas and --mask")
			}
			if family == "viggle" || firstFramePath != "" || lastFramePath != "" || vigglePins != "" {
				addErr("facefix_incompatible_flags", "inpaint.facefix", "--facefix cannot be combined with --remake, --first-frame, --last-frame, or --pins")
			}
		}
	}

	// Budgets validation.
	vramBudgetGB, _, verr := ParseBudgetGB(req.VRAMBudget)
	if verr != nil {
		addErr("invalid_vram_budget", "vram_budget", verr.Error())
	}
	if _, _, rerr := ParseBudgetGB(req.RAMBudget); rerr != nil {
		addErr("invalid_ram_budget", "ram_budget", rerr.Error())
	}

	// --- Build StartupArgs (HttpPolicy::deny options -> EngineProfileHash) ---
	startupArgs := make([]string, 0, 24)
	profileTokens := make([]string, 0, 24)

	if ctx.Device > 0 {
		startupArgs = append(startupArgs, "--device", strconv.Itoa(ctx.Device))
		profileTokens = append(profileTokens, fmt.Sprintf("device=%d", ctx.Device))
	}
	if ctx.ModelsDir != "" {
		startupArgs = append(startupArgs, "--models", ctx.ModelsDir)
		profileTokens = append(profileTokens, "models="+ctx.ModelsDir)
	}
	profileTokens = append(profileTokens, "family="+family)

	// Pass initial checkpoint at daemon boot (needed for tela serve startup), and include it in
	// EngineProfileHash when LoRAs are present so folded LoRAs never bleed across checkpoints.
	if ckpt != "" {
		startupArgs = append(startupArgs, "--checkpoint", ckpt)
		if len(loraSpecs) > 0 {
			profileTokens = append(profileTokens, "ckpt="+ckpt)
		}
	}

	// CRITICAL ORDERING RULE: Explicit component paths MUST precede `--quant` flags!
	var explicitPathCLI []string
	var sidecarOpts []string
	appendPathOpt := func(flag, optKey, val string) {
		if val == "" {
			return
		}
		startupArgs = append(startupArgs, flag, val)
		profileTokens = append(profileTokens, optKey+"="+val)
		explicitPathCLI = append(explicitPathCLI, flag, val)
		sidecarOpts = append(sidecarOpts, optKey+"="+val)
	}
	appendPathOpt("--text-encoder", "text-encoder", textEncoder)
	appendPathOpt("--plato-key", "plato-key", platoKey)
	if videoVAE != "" {
		appendPathOpt("--video-vae", "video-vae", videoVAE)
		appendPathOpt("--video-vae-decode", "video-vae-decode", videoVAE)
	}
	appendPathOpt("--audio-vae", "audio-vae", audioVAE)
	if imageVAE != "" {
		appendPathOpt("--image-vae", "image-vae", imageVAE)
	}
	appendPathOpt("--vae", "vae", ideogramVAE)
	appendPathOpt("--dwd-adapter", "dwd-adapter", dwdAdapter)

	// Quantization flags (strictly AFTER explicit VAE/encoder paths).
	var quantCLI []string
	appendQuant := func(part, val string) {
		if val == "" || val == "auto" {
			return
		}
		pair := part + "=" + val
		startupArgs = append(startupArgs, "--quant", pair)
		profileTokens = append(profileTokens, "quant="+pair)
		quantCLI = append(quantCLI, "--quant", pair)
		sidecarOpts = append(sidecarOpts, "quant="+pair)
	}
	if !isStandaloneUpscale {
		appendQuant("dit", ditQuant)
		if tq := strings.ToLower(strings.TrimSpace(req.TextQuant)); tq != "" && tq != "auto" {
			appendQuant("text", tq)
		}
		if aq := strings.ToLower(strings.TrimSpace(req.AttnQuant)); aq != "" && aq != "auto" {
			appendQuant("attn", aq)
		}
		if !isImage && (family == "h3" || family == "viggle") {
			if veq := strings.ToLower(strings.TrimSpace(req.VAEEncQuant)); veq != "" && veq != "auto" {
				appendQuant("vae-video-enc", veq)
			}
			vdq := strings.ToLower(strings.TrimSpace(req.VAEDecQuant))
			if vdq == "" || vdq == "auto" {
				vdq = "int8"
			}
			appendQuant("vae-video-dec", vdq)
		}
	}

	// Memory / runtime budgets (HttpPolicy::deny -> StartupArgs).
	var budgetCLI []string
	if vb := strings.TrimSpace(req.VRAMBudget); vb != "" && !strings.EqualFold(vb, "auto") {
		startupArgs = append(startupArgs, "--vram-budget", vb)
		profileTokens = append(profileTokens, "vram-budget="+vb)
		budgetCLI = append(budgetCLI, "--vram-budget", vb)
	}
	if rb := strings.TrimSpace(req.RAMBudget); rb != "" && !strings.EqualFold(rb, "auto") {
		startupArgs = append(startupArgs, "--ram-budget", rb)
		profileTokens = append(profileTokens, "ram-budget="+rb)
		budgetCLI = append(budgetCLI, "--ram-budget", rb)
	}
	if gl := strings.TrimSpace(req.GPULimit); gl != "" && !strings.EqualFold(gl, "auto") {
		startupArgs = append(startupArgs, "--gpu-limit", gl)
		profileTokens = append(profileTokens, "gpu-limit="+gl)
		budgetCLI = append(budgetCLI, "--gpu-limit", gl)
	}
	if cg := strings.ToLower(strings.TrimSpace(req.CUDAGraph)); cg == "on" || cg == "off" || cg == "auto" {
		startupArgs = append(startupArgs, "--cuda-graph", cg)
		profileTokens = append(profileTokens, "cuda-graph="+cg)
		budgetCLI = append(budgetCLI, "--cuda-graph", cg)
	}

	// Explicit LoRA emission (never rely on presets/default.txt!).
	var loraCLI []string
	if !isStandaloneUpscale {
		if len(loraSpecs) == 0 {
			if family == "h3" || family == "viggle" {
				startupArgs = append(startupArgs, "--lora", "none")
				profileTokens = append(profileTokens, "lora=none")
				loraCLI = append(loraCLI, "--lora", "none")
				sidecarOpts = append(sidecarOpts, "lora=none")
			}
		} else {
			for _, ls := range loraSpecs {
				startupArgs = append(startupArgs, "--lora", ls)
				profileTokens = append(profileTokens, "lora="+ls)
				loraCLI = append(loraCLI, "--lora", ls)
				sidecarOpts = append(sidecarOpts, "lora="+ls)
			}
		}
	}

	// --- Build CLIArgs & ServePayload ---
	cliArgs := []string{"render"}
	servePayload := map[string]any{}
	serveOpts := []string{}

	if ckpt != "" {
		cliArgs = append(cliArgs, "--checkpoint", ckpt)
		servePayload["model"] = ckpt
	}
	cliArgs = append(cliArgs, explicitPathCLI...)
	cliArgs = append(cliArgs, quantCLI...)
	cliArgs = append(cliArgs, budgetCLI...)
	cliArgs = append(cliArgs, loraCLI...)

	if !isStandaloneUpscale {
		// Explicit sampler & CFG.
		cliArgs = append(cliArgs, "--sampler", sampler)
		servePayload["sampler"] = sampler
		sidecarOpts = append(sidecarOpts, "sampler="+sampler)

		cfgStr := strconv.FormatFloat(cfgVal, 'f', -1, 64)
		if !strings.Contains(cfgStr, ".") {
			cfgStr += ".0"
		}
		cliArgs = append(cliArgs, "--cfg", cfgStr)
		servePayload["cfg"] = cfgVal

		if knotsCSV != "" {
			cliArgs = append(cliArgs, "--knots", knotsCSV)
			serveOpts = append(serveOpts, "knots="+knotsCSV)
			sidecarOpts = append(sidecarOpts, "knots="+knotsCSV)
		} else if req.Steps > 0 {
			cliArgs = append(cliArgs, "--steps", strconv.Itoa(req.Steps))
			servePayload["steps"] = req.Steps
			sidecarOpts = append(sidecarOpts, "steps="+strconv.Itoa(req.Steps))
		} else if family == "ideogram4" {
			cliArgs = append(cliArgs, "--steps", "12")
			servePayload["steps"] = 12
			sidecarOpts = append(sidecarOpts, "steps=12")
		}

		if shiftNorm != "" {
			cliArgs = append(cliArgs, "--shift", shiftNorm)
			serveOpts = append(serveOpts, "shift="+shiftNorm)
			sidecarOpts = append(sidecarOpts, "shift="+shiftNorm)
		}
		if g := strings.TrimSpace(req.Guidance); g != "" && g != "linear" {
			cliArgs = append(cliArgs, "--guidance", g)
			serveOpts = append(serveOpts, "guidance="+g)
			sidecarOpts = append(sidecarOpts, "guidance="+g)
		}
		if slg := strings.TrimSpace(req.SLG); slg != "" && slg != "off" {
			cliArgs = append(cliArgs, "--slg", slg)
			serveOpts = append(serveOpts, "slg="+slg)
			sidecarOpts = append(sidecarOpts, "slg="+slg)
		}
	}

	if family == "h3" || family == "viggle" {
		if sparkMode == "on" || sparkMode == "off" {
			cliArgs = append(cliArgs, "--spark", sparkMode)
			serveOpts = append(serveOpts, "spark="+sparkMode)
			sidecarOpts = append(sidecarOpts, "spark="+sparkMode)
		}
		if sparkMode == "on" {
			if req.SparkTopK != nil {
				v := strconv.FormatFloat(*req.SparkTopK, 'g', -1, 64)
				cliArgs = append(cliArgs, "--spark-topk", v)
				serveOpts = append(serveOpts, "spark-topk="+v)
				sidecarOpts = append(sidecarOpts, "spark-topk="+v)
			}
			if req.SparkWarmup != nil {
				v := strconv.FormatFloat(*req.SparkWarmup, 'g', -1, 64)
				cliArgs = append(cliArgs, "--spark-warmup", v)
				serveOpts = append(serveOpts, "spark-warmup="+v)
				sidecarOpts = append(sidecarOpts, "spark-warmup="+v)
			}
			if req.SparkMinRows != nil {
				v := strconv.Itoa(*req.SparkMinRows)
				cliArgs = append(cliArgs, "--spark-min-rows", v)
				serveOpts = append(serveOpts, "spark-min-rows="+v)
				sidecarOpts = append(sidecarOpts, "spark-min-rows="+v)
			}
			if req.SparkTau != nil {
				v := strconv.FormatFloat(*req.SparkTau, 'g', -1, 64)
				cliArgs = append(cliArgs, "--spark-tau", v)
				serveOpts = append(serveOpts, "spark-tau="+v)
				sidecarOpts = append(sidecarOpts, "spark-tau="+v)
			}
			if sparkReblockReuse == "off" {
				cliArgs = append(cliArgs, "--spark-reblock-reuse", "off")
				serveOpts = append(serveOpts, "spark-reblock-reuse=off")
				sidecarOpts = append(sidecarOpts, "spark-reblock-reuse=off")
			}
		}
		if sc := strings.ToLower(strings.TrimSpace(req.StepCache)); sc != "" && sc != "off" {
			cliArgs = append(cliArgs, "--step-cache", sc)
			serveOpts = append(serveOpts, "step-cache="+sc)
			sidecarOpts = append(sidecarOpts, "step-cache="+sc)
			if req.StepCacheThresh != nil {
				v := strconv.FormatFloat(*req.StepCacheThresh, 'g', -1, 64)
				cliArgs = append(cliArgs, "--step-cache-thresh", v)
				serveOpts = append(serveOpts, "step-cache-thresh="+v)
				sidecarOpts = append(sidecarOpts, "step-cache-thresh="+v)
			}
		}
		if rc := strings.ToLower(strings.TrimSpace(req.RefCache)); rc != "" && rc != "off" {
			cliArgs = append(cliArgs, "--ref-cache", rc)
			serveOpts = append(serveOpts, "ref-cache="+rc)
			sidecarOpts = append(sidecarOpts, "ref-cache="+rc)
		}
		if rt := strings.TrimSpace(req.RefTokens); rt != "" && rt != "full" {
			cliArgs = append(cliArgs, "--ref-tokens", rt)
			serveOpts = append(serveOpts, "ref-tokens="+rt)
			sidecarOpts = append(sidecarOpts, "ref-tokens="+rt)
		}
		if rvd := strings.ToLower(strings.TrimSpace(req.RefVLMDrop)); rvd == "on" || rvd == "off" {
			cliArgs = append(cliArgs, "--ref-vlm-drop", rvd)
			serveOpts = append(serveOpts, "ref-vlm-drop="+rvd)
			sidecarOpts = append(sidecarOpts, "ref-vlm-drop="+rvd)
		}
		if sq := strings.ToLower(strings.TrimSpace(req.SwiGLUQuant)); sq == "on" || sq == "off" {
			cliArgs = append(cliArgs, "--swiglu-quant", sq)
			serveOpts = append(serveOpts, "swiglu-quant="+sq)
			sidecarOpts = append(sidecarOpts, "swiglu-quant="+sq)
		}
	}

	if snapbackFlag != nil {
		v := "off"
		if *snapbackFlag {
			v = "on"
		}
		cliArgs = append(cliArgs, "--snapback", v)
		serveOpts = append(serveOpts, "snapback="+v)
		sidecarOpts = append(sidecarOpts, "snapback="+v)
	}
	if family == "viggle" {
		cliArgs = append(cliArgs, "--remake", "on")
		serveOpts = append(serveOpts, "remake=on")
		sidecarOpts = append(sidecarOpts, "remake=on")
	}
	if vigglePins != "" {
		cliArgs = append(cliArgs, "--pins", vigglePins)
		serveOpts = append(serveOpts, "pins="+vigglePins)
		sidecarOpts = append(sidecarOpts, "pins="+vigglePins)
	}
	if keyframeUntil != nil {
		v := strconv.FormatFloat(*keyframeUntil, 'g', -1, 64)
		cliArgs = append(cliArgs, "--keyframe-until", v)
		serveOpts = append(serveOpts, "keyframe-until="+v)
		sidecarOpts = append(sidecarOpts, "keyframe-until="+v)
	}

	if wf > 0 && !isImage {
		cliArgs = append(cliArgs, "--window-frames", strconv.Itoa(wf), "--window-overlap", strconv.Itoa(wo))
		serveOpts = append(serveOpts, "window-frames="+strconv.Itoa(wf), "window-overlap="+strconv.Itoa(wo))
		sidecarOpts = append(sidecarOpts, "window-frames="+strconv.Itoa(wf), "window-overlap="+strconv.Itoa(wo))
		if winBlend != "" && winBlend != "auto" {
			cliArgs = append(cliArgs, "--window-blend", winBlend)
			serveOpts = append(serveOpts, "window-blend="+winBlend)
			sidecarOpts = append(sidecarOpts, "window-blend="+winBlend)
		}
		if wr := strings.ToLower(strings.TrimSpace(req.WindowRoPE)); wr == "local" || wr == "global" {
			cliArgs = append(cliArgs, "--window-rope", wr)
			serveOpts = append(serveOpts, "window-rope="+wr)
			sidecarOpts = append(sidecarOpts, "window-rope="+wr)
		}
	}

	for _, rm := range refModSpecs {
		cliArgs = append(cliArgs, "--refmod", rm)
		serveOpts = append(serveOpts, "refmod="+rm)
		sidecarOpts = append(sidecarOpts, "refmod="+rm)
	}
	for _, d := range req.Dials {
		clean := strings.TrimSpace(d)
		if clean == "" {
			continue
		}
		base := strings.SplitN(clean, ":", 2)[0]
		_ = checkAsset("dials", "dials", base)
		cliArgs = append(cliArgs, "--dial", clean)
		serveOpts = append(serveOpts, "dial="+clean)
		sidecarOpts = append(sidecarOpts, "dial="+clean)
	}
	for _, rspec := range resolvedRefSpecs {
		cliArgs = append(cliArgs, "--ref", rspec)
	}
	if len(resolvedRefSpecs) > 0 {
		servePayload["refs"] = resolvedRefSpecs
	}
	if firstFramePath != "" {
		cliArgs = append(cliArgs, "--first-frame", firstFramePath)
		serveOpts = append(serveOpts, "first-frame="+firstFramePath)
		sidecarOpts = append(sidecarOpts, "first-frame="+firstFramePath)
	}
	if lastFramePath != "" {
		cliArgs = append(cliArgs, "--last-frame", lastFramePath)
		serveOpts = append(serveOpts, "last-frame="+lastFramePath)
		sidecarOpts = append(sidecarOpts, "last-frame="+lastFramePath)
	}
	if dubPath != "" {
		cliArgs = append(cliArgs, "--dub", dubPath)
		serveOpts = append(serveOpts, "dub="+dubPath)
		sidecarOpts = append(sidecarOpts, "dub="+dubPath)
	}
	if canvasPath != "" {
		cliArgs = append(cliArgs, "--canvas", canvasPath)
		serveOpts = append(serveOpts, "canvas="+canvasPath)
		sidecarOpts = append(sidecarOpts, "canvas="+canvasPath)
	}
	if maskSpec != "" {
		cliArgs = append(cliArgs, "--mask", maskSpec)
		serveOpts = append(serveOpts, "mask="+maskSpec)
		sidecarOpts = append(sidecarOpts, "mask="+maskSpec)
	}
	if req.Inpaint != nil {
		if req.Inpaint.Denoise != nil {
			v := strconv.FormatFloat(*req.Inpaint.Denoise, 'g', -1, 64)
			cliArgs = append(cliArgs, "--denoise", v)
			serveOpts = append(serveOpts, "denoise="+v)
			sidecarOpts = append(sidecarOpts, "denoise="+v)
		}
		if dd := strings.ToLower(strings.TrimSpace(req.Inpaint.DiffDiffusion)); dd == "on" || dd == "off" {
			cliArgs = append(cliArgs, "--diff-diffusion", dd)
			serveOpts = append(serveOpts, "diff-diffusion="+dd)
			sidecarOpts = append(sidecarOpts, "diff-diffusion="+dd)
		}
		if req.Inpaint.FaceFix {
			cliArgs = append(cliArgs, "--facefix")
			serveOpts = append(serveOpts, "facefix=on")
			sidecarOpts = append(sidecarOpts, "facefix=on")
		}
	}
	if controlNetSpec != "" && controlMediaPath != "" {
		cliArgs = append(cliArgs, "--controlnet", controlNetSpec, "--control", controlMediaPath)
		serveOpts = append(serveOpts, "controlnet="+controlNetSpec, "control="+controlMediaPath)
		sidecarOpts = append(sidecarOpts, "controlnet="+controlNetSpec, "control="+controlMediaPath)
	}
	if upscalerSpec != "" {
		cliArgs = append(cliArgs, "--upscaler", upscalerSpec)
		serveOpts = append(serveOpts, "upscaler="+upscalerSpec)
		sidecarOpts = append(sidecarOpts, "upscaler="+upscalerSpec)
	}
	if latentUpscalerSpec != "" {
		cliArgs = append(cliArgs, "--latent-upscaler", latentUpscalerSpec)
		serveOpts = append(serveOpts, "latent-upscaler="+latentUpscalerSpec)
		sidecarOpts = append(sidecarOpts, "latent-upscaler="+latentUpscalerSpec)
	}

	if sizeLabel != "" {
		cliArgs = append(cliArgs, "--size", sizeLabel)
		servePayload["size"] = sizeLabel
	} else if width > 0 && height > 0 {
		sz := fmt.Sprintf("%dx%d", width, height)
		cliArgs = append(cliArgs, "--size", sz)
		servePayload["size"] = sz
	}
	if !isStandaloneUpscale {
		if frames > 0 {
			cliArgs = append(cliArgs, "--frames", strconv.Itoa(frames))
			if !isImage {
				servePayload["frames"] = frames
			}
		}
		if audioSpec != "" {
			cliArgs = append(cliArgs, "--audio", audioSpec)
			serveOpts = append(serveOpts, "audio="+audioSpec)
			sidecarOpts = append(sidecarOpts, "audio="+audioSpec)
		}
		cliArgs = append(cliArgs, "--seed", strconv.FormatInt(resolvedSeed, 10))
		servePayload["seed"] = resolvedSeed
		if req.Prompt != "" {
			cliArgs = append(cliArgs, "--prompt", req.Prompt)
			servePayload["prompt"] = req.Prompt
		}
		if strings.TrimSpace(req.PromptNeg) != "" {
			cliArgs = append(cliArgs, "--prompt-neg", req.PromptNeg)
			servePayload["prompt_neg"] = req.PromptNeg
		}
	}
	if req.CRF != nil {
		if *req.CRF < 0 || *req.CRF > 51 {
			addErr("invalid_crf", "crf", "crf must be in 0..51")
		} else {
			cliArgs = append(cliArgs, "--crf", strconv.Itoa(*req.CRF))
			servePayload["crf"] = *req.CRF
		}
	}
	if pf := strings.ToLower(strings.TrimSpace(req.PixFmt)); pf != "" {
		if pf != "yuv420p" && pf != "yuv444p" {
			addErr("invalid_pix_fmt", "pix_fmt", "pix_fmt must be yuv420p or yuv444p")
		} else if pf != "yuv420p" {
			cliArgs = append(cliArgs, "--pix-fmt", pf)
			servePayload["pix_fmt"] = pf
		}
	}

	if len(serveOpts) > 0 {
		servePayload["options"] = serveOpts
	}
	if isImage {
		servePayload["response_format"] = "url"
		servePayload["output_format"] = "png"
	}

	// Execution strategy selection: serve (warm EngineProfileHash) vs cli.
	if strings.TrimSpace(req.ShotsJSON) != "" {
		res.ExecutionStrategy = "cli"
	} else if !caps.HasServe {
		res.ExecutionStrategy = "cli"
	} else if usesLocalMedia && !caps.HasServeAllowLocalPaths {
		res.ExecutionStrategy = "cli"
		addWarn("legacy_serve_cli_fallback", "execution_strategy", "installed tela lacks --allow-local-paths on serve; routing media-ref render through CLI")
	} else if audioFilePath != "" {
		// External audio file path (--audio /abs/voice.wav:t0-t1) is local-fs CLI syntax.
		res.ExecutionStrategy = "cli"
	} else {
		res.ExecutionStrategy = "serve"
		if isImage {
			if len(resolvedRefSpecs) > 0 && !isStandaloneUpscale {
				res.ServeEndpoint = "/v1/images/edits"
				servePayload["images"] = resolvedRefSpecs
				delete(servePayload, "refs")
			} else {
				res.ServeEndpoint = "/v1/images/generations"
			}
		} else {
			res.ServeEndpoint = "/v1/videos"
		}
		res.StartupArgs = startupArgs
		res.EngineProfileHash = hashProfile(profileTokens)
	}

	res.ServePayload = servePayload
	res.CLIArgs = cliArgs
	res.CLICommand = FormatCLICommand("tela", cliArgs)
	res.SidecarSpec = BuildSidecarSpec(
		telaVersion, req, ckpt, sizeLabel, width, height, frames, cfgVal, resolvedSeed, resolvedRefSpecs, sidecarOpts,
	)

	upAlias := ""
	if req.PostUpscale != nil {
		upAlias = strings.ToLower(strings.TrimSpace(req.PostUpscale.Model))
	}
	res.VRAMEstimate = EstimateVRAM(
		family, ditQuant, width, height, frames, isImage,
		refImages, refVideos, cfgVal, sparkMode == "on", wf,
		vramBudgetGB, gpuVRAMTotalMB, upAlias,
	)
	res.Valid = len(res.Errors) == 0
	return res
}

func compileRefMod(
	req CompileRequest,
	ctx CompileContext,
	res *CompileResult,
	caps Capabilities,
	addErr func(string, string, string),
	_ func(string, string, string),
	lookupMedia func(string, string) *ResolvedMedia,
) *CompileResult {
	res.Family = "h3"
	res.ExecutionStrategy = "cli"
	res.OutputExt = ".safetensors"

	if !caps.HasRefMod {
		addErr("capability_missing_refmod", "mode", "installed tela does not support tela refmod")
	}
	outName := strings.TrimSpace(req.RefModOutputName)
	if outName == "" {
		addErr("refmod_name_required", "refmod_output_name", "refmod output name is required")
	} else if err := security.ValidateBareAssetName(outName); err != nil {
		addErr("invalid_asset_name", "refmod_output_name", err.Error())
	}

	args := []string{"refmod"}
	if ctx.ModelsDir != "" {
		args = append(args, "--models", ctx.ModelsDir)
	}
	if ctx.Device > 0 {
		args = append(args, "--device", strconv.Itoa(ctx.Device))
	}

	refCount := 0
	for i, rf := range req.Refs {
		m := lookupMedia(fmt.Sprintf("refs[%d]", i), rf.MediaID)
		if m == nil {
			continue
		}
		if rf.PromptOnly {
			addErr("prompt_ref_refmod_unsupported", fmt.Sprintf("refs[%d]", i), "tela refmod rejects :prompt modifier")
			continue
		}
		spec := m.AbsPath
		if sz := strings.TrimSpace(rf.SizeSpec); sz != "" {
			spec += ":" + sz
		}
		args = append(args, "--ref", spec)
		refCount++
		if res.CompareMediaID == "" {
			res.CompareMediaID = m.ID
		}
	}
	if refCount == 0 {
		addErr("refmod_refs_required", "refs", "tela refmod requires at least one image, video, or audio media_id")
	}
	if m := lookupMedia("refmod_mask_media_id", req.RefModMaskMediaID); m != nil {
		args = append(args, "--mask", m.AbsPath)
	}
	if v := strings.TrimSpace(req.RefModLabel); v != "" {
		args = append(args, "--name", v)
	}
	if v := strings.TrimSpace(req.RefModConcept); v != "" {
		args = append(args, "--concept", v)
	}
	if v := strings.TrimSpace(req.RefModDescription); v != "" {
		args = append(args, "--description", v)
	}
	if v := strings.TrimSpace(req.RefModRetention); v != "" {
		args = append(args, "--retention", v)
	}
	if v := strings.ToLower(strings.TrimSpace(req.RefModDtype)); v != "" {
		if v != "f32" && v != "f16" && v != "bf16" {
			addErr("invalid_refmod_dtype", "refmod_dtype", "refmod dtype must be f32, f16, or bf16")
		} else {
			args = append(args, "--dtype", v)
		}
	}
	if outName != "" {
		args = append(args, "-o", strings.TrimSuffix(outName, ".safetensors"))
	}

	res.CLIArgs = args
	res.CLICommand = FormatCLICommand("tela", args)
	res.Valid = len(res.Errors) == 0
	return res
}

func compileQuantize(
	req CompileRequest,
	ctx CompileContext,
	res *CompileResult,
	caps Capabilities,
	gpuCC int,
	addErr func(string, string, string),
	_ func(string, string, string),
	checkAsset func(string, string, string) string,
) *CompileResult {
	res.Family = "h3"
	res.ExecutionStrategy = "cli"
	res.OutputExt = ".safetensors"

	if !caps.HasQuantize {
		addErr("capability_missing_quantize", "mode", "installed tela does not support tela quantize")
	}
	inCkpt := checkAsset("quantize_input_checkpoint", "diffusion_models", req.QuantizeInputCheckpoint)
	if inCkpt == "" {
		addErr("quantize_input_required", "quantize_input_checkpoint", "input checkpoint is required for tela quantize")
	}
	outName := strings.TrimSpace(req.QuantizeOutputName)
	if outName == "" {
		addErr("quantize_output_required", "quantize_output_name", "output filename is required for tela quantize")
	} else if err := security.ValidateBareAssetName(outName); err != nil {
		addErr("invalid_asset_name", "quantize_output_name", err.Error())
	}
	qfmt := strings.ToLower(strings.TrimSpace(req.QuantizeFormat))
	if qfmt == "" {
		qfmt = "int4"
	}
	if qfmt != "int4" && qfmt != "nvfp4" {
		addErr("invalid_quantize_format", "quantize_format", "quantize format must be int4 or nvfp4")
	}
	if qfmt == "nvfp4" && gpuCC > 0 && gpuCC < 120 {
		addErr("blackwell_required_for_nvfp4", "quantize_format", fmt.Sprintf("NVFP4 quantization targets Blackwell (sm_120/sm_121); detected sm_%d", gpuCC))
	}

	args := []string{"quantize", "--in", inCkpt, "--format", qfmt}
	if ctx.ModelsDir != "" {
		args = append(args, "--models", ctx.ModelsDir)
	}
	if ctx.Device > 0 {
		args = append(args, "--device", strconv.Itoa(ctx.Device))
	}
	if had := strings.TrimSpace(req.QuantizeHadamard); had != "" {
		args = append(args, "--hadamard", had)
	}
	for idx, lr := range req.LoRAs {
		name := checkAsset(fmt.Sprintf("loras[%d]", idx), "loras", lr.Name)
		if name == "" {
			continue
		}
		s := lr.Strength
		if s == 0 {
			s = 1.0
		}
		args = append(args, "--lora", fmt.Sprintf("%s:%g", name, s))
	}
	if outName != "" {
		if !strings.HasSuffix(strings.ToLower(outName), ".safetensors") {
			outName += ".safetensors"
		}
		args = append(args, "-o", outName)
	}

	res.CLIArgs = args
	res.CLICommand = FormatCLICommand("tela", args)
	res.Valid = len(res.Errors) == 0
	return res
}

func compileUpscalerSpec(u *UpscalerInput, checkAsset func(string, string, string) string, addErr func(string, string, string)) string {
	raw := strings.TrimSpace(u.Model)
	if raw == "" || strings.EqualFold(raw, "off") || strings.EqualFold(raw, "none") {
		return ""
	}
	low := strings.ToLower(raw)
	if !upscalerAliases[low] {
		raw = checkAsset("post_upscale.model", "diffusion_models", raw)
	}
	spec := raw
	if u.Scale > 0 {
		if u.Scale != 1 && u.Scale != 2 && u.Scale != 4 {
			addErr("invalid_upscaler_scale", "post_upscale.scale", "upscaler scale must be 1, 2, or 4")
		} else {
			spec += fmt.Sprintf(":x%d", u.Scale)
		}
	}
	if q := strings.ToLower(strings.TrimSpace(u.Quant)); q != "" && q != "auto" {
		if q != "int8" && q != "bf16" {
			addErr("invalid_upscaler_quant", "post_upscale.quant", "upscaler quant must be auto, int8, or bf16")
		} else {
			spec += ":quant=" + q
		}
	}
	if u.VAE != "" {
		v := checkAsset("post_upscale.vae", "vae", u.VAE)
		if v != "" {
			spec += ":vae=" + v
		}
	}
	if u.Detail != nil {
		if *u.Detail < 0 || *u.Detail > 1 {
			addErr("invalid_upscaler_detail", "post_upscale.detail", "RelayVSR detail must be in [0, 1]")
		} else {
			spec += fmt.Sprintf(":detail=%g", *u.Detail)
		}
	}
	if u.Interval > 0 {
		spec += fmt.Sprintf(":interval=%d", u.Interval)
	}
	if cf := strings.ToLower(strings.TrimSpace(u.ColorFix)); cf != "" {
		if cf != "lab" && cf != "wavelet" && cf != "adain" && cf != "off" {
			addErr("invalid_color_fix", "post_upscale.color_fix", "SeedVR2 color_fix must be lab, wavelet, adain, or off")
		} else {
			spec += ":color-fix=" + cf
		}
	}
	if u.Batch > 0 {
		spec += fmt.Sprintf(":batch=%d", u.Batch)
	}
	if u.Overlap > 0 {
		spec += fmt.Sprintf(":overlap=%d", u.Overlap)
	}
	if u.Tile > 0 {
		spec += fmt.Sprintf(":tile=%d", u.Tile)
	}
	if u.TileOverlap > 0 {
		spec += fmt.Sprintf(":tile-overlap=%d", u.TileOverlap)
	}
	if u.Noise != nil {
		spec += fmt.Sprintf(":noise=%g", *u.Noise)
	}
	if u.Seed != nil {
		spec += fmt.Sprintf(":seed=%d", *u.Seed)
	}
	return spec
}

func resolveGeometry(req CompileRequest, family string, isImage, isStandaloneUpscale bool, addErr func(string, string, string)) (int, int, string) {
	if isStandaloneUpscale {
		return 0, 0, ""
	}
	if req.Width > 0 || req.Height > 0 {
		if req.Width <= 0 || req.Height <= 0 {
			addErr("invalid_geometry", "size", "width and height must both be set together")
			return 0, 0, ""
		}
		if !IsMultipleOf32(req.Width) || !IsMultipleOf32(req.Height) {
			addErr("geometry_not_multiple_of_32", "size", fmt.Sprintf("width (%d) and height (%d) must be >= 256 and multiples of 32", req.Width, req.Height))
		}
		return req.Width, req.Height, fmt.Sprintf("%dx%d", req.Width, req.Height)
	}
	sz := strings.TrimSpace(req.Size)
	if sz == "" || strings.EqualFold(sz, "auto") {
		if family == "ideogram4" {
			if len(req.Refs) > 0 {
				return 0, 0, "" // omit --size so Ideogram matches ref[0] for pixel-exact snapback
			}
			return 1024, 1024, "1024x1024"
		}
		if isImage {
			return 1216, 1664, "1216x1664"
		}
		if family == "viggle" {
			return 0, 0, "0.57mp"
		}
		return 736, 1312, "736x1312"
	}
	low := strings.ToLower(sz)
	if m := whSizeRe.FindStringSubmatch(low); len(m) == 3 {
		w, _ := strconv.Atoi(m[1])
		h, _ := strconv.Atoi(m[2])
		if !IsMultipleOf32(w) || !IsMultipleOf32(h) {
			addErr("geometry_not_multiple_of_32", "size", fmt.Sprintf("size %s must have width/height >= 256 and multiples of 32", sz))
		}
		return w, h, fmt.Sprintf("%dx%d", w, h)
	}
	if mpSizeRe.MatchString(low) {
		return 0, 0, low
	}
	addErr("invalid_size", "size", fmt.Sprintf("invalid size %q (expected WxH like 736x1312 or megapixels like 0.57mp)", sz))
	return 0, 0, ""
}

func validatePins(pinsCSV string, refImages, frames int, hasFirst, hasLast bool) error {
	parts := strings.Split(pinsCSV, ",")
	if refImages > 0 && len(parts) != refImages {
		return fmt.Errorf("--pins has %d entries but %d image refs were provided", len(parts), refImages)
	}
	seen := make(map[int]bool)
	for _, raw := range parts {
		tok := strings.ToLower(strings.TrimSpace(raw))
		if tok == "none" || tok == "off" || tok == "-" || tok == "x" {
			continue
		}
		idx, err := strconv.Atoi(tok)
		if err != nil || idx < 0 {
			return fmt.Errorf("invalid pin frame index %q", raw)
		}
		if frames > 0 && idx >= frames {
			return fmt.Errorf("pin frame %d exceeds output length (%d frames)", idx, frames)
		}
		if seen[idx] {
			return fmt.Errorf("duplicate pin frame index %d", idx)
		}
		if hasFirst && idx == 0 {
			return fmt.Errorf("pin frame 0 collides with --first-frame")
		}
		if hasLast && frames > 0 && idx == frames-1 {
			return fmt.Errorf("pin frame %d collides with --last-frame", idx)
		}
		seen[idx] = true
	}
	return nil
}

func detectFamily(ckpt string, remake bool) string {
	low := strings.ToLower(ckpt)
	if strings.Contains(low, "ideogram") {
		return "ideogram4"
	}
	if remake || strings.Contains(low, "viggle") || strings.Contains(low, "remake") {
		return "viggle"
	}
	return "h3"
}

func isAccelLoRAName(low string) bool {
	return strings.Contains(low, "pika") || strings.Contains(low, "lightx2v") || strings.Contains(low, "fl2v_turbo") || strings.Contains(low, "anyflow")
}

func inferDefaultH3Sampler(dwdAdapter string, loraSpecs []string, knotsCSV string) string {
	if dwdAdapter != "" {
		return "piflow"
	}
	for _, ls := range loraSpecs {
		low := strings.ToLower(ls)
		if strings.Contains(low, "pika") && !strings.Contains(low, "8step") {
			return "lcm"
		}
		if strings.Contains(low, "anyflow") || strings.Contains(low, "lightx2v") || strings.Contains(low, "fl2v_turbo") {
			return "euler"
		}
	}
	if knotsCSV == Pika6StepKnots {
		return "lcm"
	}
	return "euler"
}

func resolveEffectiveSteps(family string, reqSteps, knotSteps int, dwdAdapter string, loraSpecs []string, ckptLow string) int {
	if knotSteps > 0 {
		return knotSteps
	}
	if reqSteps > 0 {
		return reqSteps
	}
	if family == "ideogram4" {
		return 12
	}
	if family == "viggle" {
		return 6
	}
	if dwdAdapter != "" {
		return 4
	}
	for _, ls := range loraSpecs {
		low := strings.ToLower(ls)
		if strings.Contains(low, "anyflow") {
			return 4
		}
		if strings.Contains(low, "pika") && !strings.Contains(low, "8step") {
			return 6
		}
		if strings.Contains(low, "lightx2v") || strings.Contains(low, "fl2v_turbo") || strings.Contains(low, "8step") {
			return 8
		}
	}
	if strings.Contains(ckptLow, "fasth3") || strings.Contains(ckptLow, "omniref") {
		return 8
	}
	if strings.Contains(ckptLow, "h3_image") || strings.Contains(ckptLow, "h3-image") {
		return 6
	}
	return 25
}

func hashProfile(tokens []string) string {
	h := sha256.New()
	for _, t := range tokens {
		_, _ = h.Write([]byte(t))
		_, _ = h.Write([]byte{0})
	}
	return hex.EncodeToString(h.Sum(nil))[:16]
}

func randomSeed32() int64 {
	var b [4]byte
	if _, err := rand.Read(b[:]); err != nil {
		return 42
	}
	return int64(binary.LittleEndian.Uint32(b[:]) & 0x7FFFFFFF)
}
