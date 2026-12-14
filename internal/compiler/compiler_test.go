package compiler

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func fullCapsHardware(cc int) *HardwareSnapshot {
	return &HardwareSnapshot{
		TelaFound:     true,
		TelaVersion:   "0.5.20",
		GPUName:       "NVIDIA L4",
		GPUCC:         cc,
		VRAMTotalMB:   23034,
		VRAMFreeMB:    21000,
		RAMTotalMB:    54272,
		ArchSupported: cc == 86 || cc == 89 || cc == 120 || cc == 121,
		Capabilities: Capabilities{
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
	}
}

func legacy051Hardware() *HardwareSnapshot {
	return &HardwareSnapshot{
		TelaFound:     true,
		TelaVersion:   "0.5.1",
		GPUName:       "RTX 4060",
		GPUCC:         89,
		VRAMTotalMB:   7804,
		VRAMFreeMB:    5200,
		RAMTotalMB:    31987,
		ArchSupported: true,
		Capabilities: Capabilities{
			HasServe:                true,
			HasServeAPIKeyFile:      false,
			HasServeAllowLocalPaths: false,
			HasServeEventsSSE:       false,
			HasIdeogram:             false,
			HasUpscaler:             false,
			HasLatentUpscaler:       false,
			HasPlatoKey:             false,
			HasControlNet:           false,
			HasDials:                false,
			HasRefMod:               true,
			HasQuantize:             true,
		},
	}
}

func mockMediaLookup() func(string) (*ResolvedMedia, error) {
	items := map[string]*ResolvedMedia{
		"img_face":   {ID: "img_face", AbsPath: "/data/uploads/face.png", MediaType: "image", Width: 1024, Height: 1408},
		"img_outfit": {ID: "img_outfit", AbsPath: "/data/uploads/outfit.png", MediaType: "image", Width: 1024, Height: 1408},
		"vid_guide":  {ID: "vid_guide", AbsPath: "/data/uploads/guide.mp4", MediaType: "video", Width: 736, Height: 1312, Frames: 73, FPS: 24, HasAudio: true},
		"vid_guide2": {ID: "vid_guide2", AbsPath: "/data/uploads/guide2.mp4", MediaType: "video", Width: 736, Height: 1312, Frames: 73, FPS: 24, HasAudio: true},
		"aud_voice":  {ID: "aud_voice", AbsPath: "/data/uploads/voice.wav", MediaType: "audio", HasAudio: true},
		"img_mask":   {ID: "img_mask", AbsPath: "/data/uploads/mask.png", MediaType: "image", Width: 1024, Height: 1408},
	}
	return func(id string) (*ResolvedMedia, error) {
		if m, ok := items[id]; ok {
			return m, nil
		}
		return nil, errors.New("not found")
	}
}

func hasIssue(issues []CompileIssue, code string) bool {
	for _, it := range issues {
		if it.Code == code {
			return true
		}
	}
	return false
}

func argIndex(args []string, flag string) int {
	for i, a := range args {
		if a == flag {
			return i
		}
	}
	return -1
}

func argPair(args []string, flag, val string) bool {
	for i := 0; i+1 < len(args); i++ {
		if args[i] == flag && args[i+1] == val {
			return true
		}
	}
	return false
}

func TestCompilerExplicitEmissionAndNoDefaultPreset(t *testing.T) {
	ctx := CompileContext{
		ModelsDir:   "/models",
		Hardware:    fullCapsHardware(89),
		LookupMedia: mockMediaLookup(),
	}
	res := Compile(CompileRequest{
		Mode:       "video",
		Checkpoint: "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		Prompt:     "Sunlit Milanese courtyard, 35mm cinema lens.",
		Frames:     73,
		Seed:       42,
	}, ctx)

	if !res.Valid {
		t.Fatalf("expected valid compile, got errors: %+v", res.Errors)
	}
	for _, pair := range [][2]string{
		{"--checkpoint", "minimax_h3_fl2va_pruned_int8_convrot.safetensors"},
		{"--spark", "on"},
		{"--lora", "none"},
		{"--sampler", "euler"},
		{"--cfg", "1.0"},
		{"--quant", "dit=int8"},
	} {
		if !argPair(res.CLIArgs, pair[0], pair[1]) {
			t.Fatalf("expected explicit %s %s in CLIArgs: %v", pair[0], pair[1], res.CLIArgs)
		}
	}
	if argIndex(res.CLIArgs, "--preset") != -1 {
		t.Fatalf("compiler must never emit implicit --preset: %v", res.CLIArgs)
	}

	// Missing checkpoint must fail upfront rather than falling back to default.txt.
	noCkpt := Compile(CompileRequest{Mode: "video", Prompt: "test"}, ctx)
	if noCkpt.Valid || !hasIssue(noCkpt.Errors, "checkpoint_required") {
		t.Fatalf("expected checkpoint_required error, got %+v", noCkpt.Errors)
	}
}

func TestCompilerLoRAFoldVsBranchHardRule(t *testing.T) {
	tests := []struct {
		name      string
		ckpt      string
		loraMode  string
		gpuCC     int
		wantValid bool
		wantErr   string
		wantWarn  string
		wantLoRA  string
	}{
		{
			name:      "INT4 auto selects :branch",
			ckpt:      "minimax-h3-ref2va-int4.safetensors",
			loraMode:  "auto",
			gpuCC:     89,
			wantValid: true,
			wantLoRA:  "pika_h3_flex_ref2va_v1_bf16.safetensors:1:branch",
		},
		{
			name:      "INT4 explicit :fold rejected upfront",
			ckpt:      "minimax-h3-ref2va-int4.safetensors",
			loraMode:  "fold",
			gpuCC:     89,
			wantValid: false,
			wantErr:   "lora_fold_unsupported_on_4bit",
		},
		{
			name:      "NVFP4 on Blackwell auto selects :branch",
			ckpt:      "minimax-h3-ref2va-nvfp4.safetensors",
			loraMode:  "",
			gpuCC:     120,
			wantValid: true,
			wantLoRA:  "pika_h3_flex_ref2va_v1_bf16.safetensors:1:branch",
		},
		{
			name:      "NVFP4 explicit :fold rejected upfront",
			ckpt:      "minimax-h3-ref2va-nvfp4.safetensors",
			loraMode:  "fold",
			gpuCC:     120,
			wantValid: false,
			wantErr:   "lora_fold_unsupported_on_4bit",
		},
		{
			name:      "INT8 auto selects :fold",
			ckpt:      "minimax_h3_ref2va_pruned_int8_convrot.safetensors",
			loraMode:  "auto",
			gpuCC:     89,
			wantValid: true,
			wantLoRA:  "pika_h3_flex_ref2va_v1_bf16.safetensors:1:fold",
		},
		{
			name:      "INT8 explicit :branch allowed with fused-kernel warning",
			ckpt:      "minimax_h3_ref2va_pruned_int8_convrot.safetensors",
			loraMode:  "branch",
			gpuCC:     89,
			wantValid: true,
			wantWarn:  "int8_branch_disables_fused_kernels",
			wantLoRA:  "pika_h3_flex_ref2va_v1_bf16.safetensors:1:branch",
		},
	}

	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			res := Compile(CompileRequest{
				Mode:       "video",
				Checkpoint: tc.ckpt,
				Prompt:     "Cinematic shot of Milan at dusk.",
				LoRAs:      []LoRAInput{{Name: "pika_h3_flex_ref2va_v1_bf16.safetensors", Strength: 1.0, Mode: tc.loraMode}},
				Frames:     73,
				Seed:       42,
			}, CompileContext{Hardware: fullCapsHardware(tc.gpuCC), LookupMedia: mockMediaLookup()})

			if res.Valid != tc.wantValid {
				t.Fatalf("Valid=%v want %v (errors=%+v)", res.Valid, tc.wantValid, res.Errors)
			}
			if tc.wantErr != "" && !hasIssue(res.Errors, tc.wantErr) {
				t.Fatalf("expected error %q, got %+v", tc.wantErr, res.Errors)
			}
			if tc.wantWarn != "" && !hasIssue(res.Warnings, tc.wantWarn) {
				t.Fatalf("expected warning %q, got %+v", tc.wantWarn, res.Warnings)
			}
			if tc.wantLoRA != "" && !argPair(res.CLIArgs, "--lora", tc.wantLoRA) {
				t.Fatalf("expected --lora %s, got %v", tc.wantLoRA, res.CLIArgs)
			}
		})
	}
}

func TestCompilerIdeogram46Rules(t *testing.T) {
	ctx := CompileContext{Hardware: fullCapsHardware(89), LookupMedia: mockMediaLookup()}
	cfg2 := 2.5
	snapOff := false

	// Valid single-ref edit defaults snapback=on and routes to /v1/images/edits
	okEdit := Compile(CompileRequest{
		Mode:       "image",
		Checkpoint: "ideogram_4.6_int8_convrot.safetensors",
		Refs:       []RefInput{{MediaID: "img_face"}},
		Prompt:     "Change her jacket to a tailored charcoal wool blazer.",
		Seed:       42,
	}, ctx)
	if !okEdit.Valid {
		t.Fatalf("expected valid Ideogram edit, got errors: %+v", okEdit.Errors)
	}
	if okEdit.Family != "ideogram4" || okEdit.ServeEndpoint != "/v1/images/edits" || okEdit.CompareMediaID != "img_face" {
		t.Fatalf("unexpected Ideogram edit metadata: %+v", okEdit)
	}
	if !argPair(okEdit.CLIArgs, "--snapback", "on") || !argPair(okEdit.CLIArgs, "--sampler", "euler") || !argPair(okEdit.CLIArgs, "--cfg", "1.0") {
		t.Fatalf("missing Ideogram flags: %v", okEdit.CLIArgs)
	}

	// Invalid Ideogram combinations (sampler != euler, cfg > 1, prompt_neg, dit=bf16 on int8 ckpt, frames > 1)
	bad := Compile(CompileRequest{
		Mode:       "image",
		Checkpoint: "ideogram_4.6_int8_convrot.safetensors",
		Prompt:     "Portrait of <Picture 1>",
		PromptNeg:  "blurry",
		Sampler:    "lcm",
		CFG:        &cfg2,
		DiTQuant:   "bf16",
		Frames:     73,
		Snapback:   &snapOff,
	}, ctx)
	if bad.Valid {
		t.Fatalf("expected invalid Ideogram request")
	}
	for _, code := range []string{
		"ideogram_image_only",
		"ideogram_int8_ckpt_rejects_bf16",
		"ideogram_requires_euler",
		"ideogram_requires_cfg_1",
		"ideogram_rejects_negative_prompt",
	} {
		if !hasIssue(bad.Errors, code) {
			t.Fatalf("expected error %q in %+v", code, bad.Errors)
		}
	}
	if !hasIssue(bad.Warnings, "ideogram_uses_natural_prose_refs") {
		t.Fatalf("expected warning for <Picture 1> in Ideogram prompt, got %+v", bad.Warnings)
	}
}

func TestCompilerViggleRemakePinsAndKnots(t *testing.T) {
	ctx := CompileContext{Hardware: fullCapsHardware(89), LookupMedia: mockMediaLookup()}

	// Swap with --pins none,0
	swap := Compile(CompileRequest{
		Mode:       "swap",
		Checkpoint: "viggle_remake_swap_pruned_int8_convrot.safetensors",
		Refs: []RefInput{
			{MediaID: "vid_guide", SizeSpec: "0.28mp"},
			{MediaID: "img_face"},
			{MediaID: "img_outfit"},
		},
		Pins:   "none,0",
		Frames: 107,
		Prompt: "Replace performer with subject.",
	}, ctx)
	if !swap.Valid {
		t.Fatalf("expected valid Viggle swap, got errors: %+v", swap.Errors)
	}
	if !argPair(swap.CLIArgs, "--remake", "on") || !argPair(swap.CLIArgs, "--pins", "none,0") || !argPair(swap.CLIArgs, "--knots", ViggleSwapKnots) || !argPair(swap.CLIArgs, "--lora", "none") {
		t.Fatalf("unexpected Viggle swap flags: %v", swap.CLIArgs)
	}

	// Edit variant uses ViggleEditKnots
	edit := Compile(CompileRequest{
		Mode:          "swap",
		Checkpoint:    "viggle_remake_edit_pruned_int8_convrot.safetensors",
		RemakeVariant: "edit",
		Refs:          []RefInput{{MediaID: "vid_guide"}, {MediaID: "img_face"}},
		Frames:        73,
		Prompt:        "Remove background turbines.",
	}, ctx)
	if !edit.Valid || !argPair(edit.CLIArgs, "--knots", ViggleEditKnots) {
		t.Fatalf("expected valid Viggle edit with ViggleEditKnots: valid=%v errs=%+v args=%v", edit.Valid, edit.Errors, edit.CLIArgs)
	}

	// Colliding --first-frame and --pins 0 rejected upfront
	badPin := Compile(CompileRequest{
		Mode:              "swap",
		Checkpoint:        "viggle_remake_swap_pruned_int8_convrot.safetensors",
		Refs:              []RefInput{{MediaID: "vid_guide"}, {MediaID: "img_face"}},
		FirstFrameMediaID: "img_outfit",
		Pins:              "0",
		Frames:            73,
		Prompt:            "Swap",
	}, ctx)
	if badPin.Valid || !hasIssue(badPin.Errors, "invalid_pins") {
		t.Fatalf("expected invalid_pins collision error, got %+v", badPin.Errors)
	}
}

func TestCompilerWindow4StepReblockReuseAndGuards(t *testing.T) {
	ctx := CompileContext{Hardware: fullCapsHardware(89), LookupMedia: mockMediaLookup()}

	// Windowed AnyFlow2 4-step MUST auto-force --spark-reblock-reuse off
	res := Compile(CompileRequest{
		Mode:         "video",
		Checkpoint:   "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		LoRAs:        []LoRAInput{{Name: "anyflow2_h3_t2va_33b_4step_bf16.safetensors", Strength: 1.0}},
		Steps:        4,
		Frames:       209,
		WindowFrames: 141,
		Prompt:       "Beat 1 || Beat 2",
	}, ctx)
	if !res.Valid {
		t.Fatalf("expected valid 4-step windowed compile, got errors: %+v", res.Errors)
	}
	if !argPair(res.CLIArgs, "--spark-reblock-reuse", "off") {
		t.Fatalf("expected --spark-reblock-reuse off for 4-step windowed run: %v", res.CLIArgs)
	}
	if !hasIssue(res.Warnings, "window_4step_reblock_reuse_off") {
		t.Fatalf("expected warning window_4step_reblock_reuse_off, got %+v", res.Warnings)
	}

	// Multistep sampler + blended windowing (warmup/average) rejected upfront
	bad := Compile(CompileRequest{
		Mode:         "video",
		Checkpoint:   "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		Sampler:      "dpmpp_2m",
		Steps:        20,
		Frames:       209,
		WindowFrames: 141,
		WindowBlend:  "warmup:4:5",
		Prompt:       "Test",
	}, ctx)
	if bad.Valid || !hasIssue(bad.Errors, "window_blend_rejects_multistep") {
		t.Fatalf("expected window_blend_rejects_multistep error, got %+v", bad.Errors)
	}
}

func TestCompilerVAEOrderingAndShiftNormalization(t *testing.T) {
	ctx := CompileContext{Hardware: fullCapsHardware(89), LookupMedia: mockMediaLookup()}
	res := Compile(CompileRequest{
		Mode:        "video",
		Checkpoint:  "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		VideoVAE:    "minimax_h3_video_vae_fp16.safetensors",
		VAEDecQuant: "int8:bf16",
		Shift:       "6.0",
		Frames:      80, // should snap UP to 90 on 17k+5 grid
		Prompt:      "Ocean waves at dawn.",
	}, ctx)
	if !res.Valid {
		t.Fatalf("expected valid compile, got errors: %+v", res.Errors)
	}

	// Explicit --video-vae MUST precede --quant in BOTH CLIArgs and StartupArgs!
	cliVAE := argIndex(res.CLIArgs, "--video-vae")
	cliQuant := argIndex(res.CLIArgs, "--quant")
	if cliVAE < 0 || cliQuant < 0 || cliVAE >= cliQuant {
		t.Fatalf("expected --video-vae (%d) strictly before --quant (%d) in CLIArgs: %v", cliVAE, cliQuant, res.CLIArgs)
	}
	stVAE := argIndex(res.StartupArgs, "--video-vae")
	stQuant := argIndex(res.StartupArgs, "--quant")
	if stVAE < 0 || stQuant < 0 || stVAE >= stQuant {
		t.Fatalf("expected --video-vae (%d) strictly before --quant (%d) in StartupArgs: %v", stVAE, stQuant, res.StartupArgs)
	}

	// Shift "6.0" normalized to "6/3"
	if !argPair(res.CLIArgs, "--shift", "6/3") {
		t.Fatalf("expected normalized --shift 6/3, got %v", res.CLIArgs)
	}
	// Frames 80 snapped up to 90
	if res.Frames != 90 || res.SnappedFromFrames != 80 || !hasIssue(res.Warnings, "frames_snapped_to_17k5") {
		t.Fatalf("expected frames 80 -> 90 snap warning, got frames=%d snapped=%d warns=%+v", res.Frames, res.SnappedFromFrames, res.Warnings)
	}
}

func TestCompilerCapabilitiesGating051AndArch(t *testing.T) {
	ctx051 := CompileContext{Hardware: legacy051Hardware(), LookupMedia: mockMediaLookup()}

	// 1. Ideogram blocked upfront on tela 0.5.1
	ideo := Compile(CompileRequest{
		Mode:       "image",
		Checkpoint: "ideogram_4.6_int8_convrot.safetensors",
		Prompt:     "Poster",
	}, ctx051)
	if ideo.Valid || !hasIssue(ideo.Errors, "capability_missing_ideogram") {
		t.Fatalf("expected capability_missing_ideogram on 0.5.1, got %+v", ideo.Errors)
	}

	// 2. Upscaler blocked upfront on tela 0.5.1
	up := Compile(CompileRequest{
		Mode:         "upscale",
		InputMediaID: "vid_guide",
		PostUpscale:  &UpscalerInput{Model: "relayvsr", Scale: 2},
	}, ctx051)
	if up.Valid || !hasIssue(up.Errors, "capability_missing_upscaler") {
		t.Fatalf("expected capability_missing_upscaler on 0.5.1, got %+v", up.Errors)
	}

	// 3. Plato Key blocked upfront on tela 0.5.1
	pk := Compile(CompileRequest{
		Mode:        "video",
		Checkpoint:  "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		TextEncoder: "qwen3vl_4b.safetensors",
		PlatoKey:    "qwen3vl_4b_to_h3_32b_ridge.safetensors",
		Prompt:      "Test",
	}, ctx051)
	if pk.Valid || !hasIssue(pk.Errors, "capability_missing_plato_key") {
		t.Fatalf("expected capability_missing_plato_key on 0.5.1, got %+v", pk.Errors)
	}

	// 4. Legacy 0.5.1 without --allow-local-paths falls back to CLI when media refs are present
	refRun := Compile(CompileRequest{
		Mode:       "swap",
		Checkpoint: "minimax_h3_ref2va_pruned_int8_convrot.safetensors",
		Refs:       []RefInput{{MediaID: "img_face", SizeSpec: "0.92mp"}, {MediaID: "vid_guide"}},
		Prompt:     "subject_definitions:\n<Subject 1>: Woman from <Picture 1> replacing performer in <Video 1>.",
	}, ctx051)
	if !refRun.Valid || refRun.ExecutionStrategy != "cli" {
		t.Fatalf("expected valid CLI fallback on 0.5.1 with refs, got valid=%v strat=%q errs=%+v", refRun.Valid, refRun.ExecutionStrategy, refRun.Errors)
	}

	// 5. Unsupported A100 sm_80 blocks upfront while still returning CLICommand for inspection
	a100 := Compile(CompileRequest{
		Mode:       "video",
		Checkpoint: "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		Prompt:     "Test",
	}, CompileContext{Hardware: fullCapsHardware(80), LookupMedia: mockMediaLookup()})
	if a100.Valid || !hasIssue(a100.Errors, "unsupported_gpu_arch") || a100.CLICommand == "" {
		t.Fatalf("expected unsupported_gpu_arch with CLICommand intact, got %+v", a100)
	}
}

func TestCompilerStrictSecurityProfileHashAndSidecarFromCompat(t *testing.T) {
	ctx := CompileContext{
		ModelsDir:   "/models",
		Hardware:    fullCapsHardware(89),
		LookupMedia: mockMediaLookup(),
	}

	// Reject raw filesystem paths passed as media_id or traversal in checkpoint
	badSec := Compile(CompileRequest{
		Mode:       "image",
		Checkpoint: "../../etc/passwd",
		Refs:       []RefInput{{MediaID: "/etc/passwd"}},
		Prompt:     "test",
	}, ctx)
	if badSec.Valid || !hasIssue(badSec.Errors, "invalid_asset_name") || !hasIssue(badSec.Errors, "invalid_media_id") {
		t.Fatalf("expected strict security errors, got %+v", badSec.Errors)
	}

	// EngineProfileHash must stay identical across prompt/seed/size changes, and change when LoRA/budget changes.
	r1 := Compile(CompileRequest{
		Mode:       "video",
		Checkpoint: "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		Prompt:     "Prompt A",
		Seed:       1,
		Size:       "736x1312",
		Frames:     73,
	}, ctx)
	r2 := Compile(CompileRequest{
		Mode:       "video",
		Checkpoint: "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		Prompt:     "Prompt B completely different",
		Seed:       999,
		Size:       "1280x704",
		Frames:     124,
	}, ctx)
	r3 := Compile(CompileRequest{
		Mode:       "video",
		Checkpoint: "minimax_h3_fl2va_pruned_int8_convrot.safetensors",
		Prompt:     "Prompt A",
		VRAMBudget: "8gb",
		Frames:     73,
	}, ctx)
	if r1.EngineProfileHash == "" || r1.EngineProfileHash != r2.EngineProfileHash {
		t.Fatalf("expected identical EngineProfileHash for same profile: %q vs %q", r1.EngineProfileHash, r2.EngineProfileHash)
	}
	if r1.EngineProfileHash == r3.EngineProfileHash {
		t.Fatalf("expected different EngineProfileHash when --vram-budget changes")
	}

	// Verify sidecar JSON schema matches tela render_spec.cpp:load_spec_file contract
	inpaint := Compile(CompileRequest{
		Mode:       "image",
		Checkpoint: "minimax_h3_ref2va_pruned_int8_convrot.safetensors",
		Prompt:     "Sharp eyes and natural skin.",
		Inpaint:    &InpaintInput{CanvasMediaID: "img_face", MaskMediaID: "img_mask", MaskFeatherPx: 12, FaceFix: true},
		Seed:       42,
	}, ctx)
	if !inpaint.Valid {
		t.Fatalf("expected valid facefix compile, got errors: %+v", inpaint.Errors)
	}
	outPath := filepath.Join(t.TempDir(), "hero.png")
	scPath, err := WriteSidecarAtomic(outPath, inpaint.SidecarSpec)
	if err != nil {
		t.Fatalf("WriteSidecarAtomic failed: %v", err)
	}
	if filepath.Base(scPath) != "hero.json" {
		t.Fatalf("expected sidecar hero.json, got %s", scPath)
	}
	raw, err := os.ReadFile(scPath)
	if err != nil {
		t.Fatal(err)
	}
	var parsed map[string]any
	if err := json.Unmarshal(raw, &parsed); err != nil {
		t.Fatalf("invalid sidecar JSON: %v", err)
	}
	opts, ok := parsed["options"].([]any)
	if !ok || len(opts) == 0 {
		t.Fatalf("expected non-empty options array in sidecar: %v", parsed)
	}
	foundFaceFix := false
	for _, item := range opts {
		s, ok := item.(string)
		if !ok || !strings.Contains(s, "=") {
			t.Fatalf("render_spec.cpp requires every sidecar options[] entry to have key=value form; got %v", item)
		}
		if s == "facefix=on" {
			foundFaceFix = true
		}
	}
	if !foundFaceFix {
		t.Fatalf("expected facefix=on in sidecar options, got %v", opts)
	}
}
