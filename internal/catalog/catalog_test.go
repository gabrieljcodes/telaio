package catalog

import (
	"strings"
	"testing"

	"github.com/telaio/telaio/internal/engine"
)

func TestCatalogURLsAndRemappedTargets(t *testing.T) {
	it, ok := LookupItem("dit_ref2va_int4")
	if !ok {
		t.Fatal("missing dit_ref2va_int4")
	}
	if got := it.TargetRelPath(); got != "diffusion_models/minimax-h3-ref2va-int4.safetensors" {
		t.Fatalf("unexpected remapped target: %s", got)
	}
	if got := it.ResolveURL("https://huggingface.co"); got != "https://huggingface.co/sfumato-ai/MiniMax-H3-INT4/resolve/main/dit/minimax-h3-ref2va-int4.safetensors" {
		t.Fatalf("unexpected resolve URL: %s", got)
	}

	pk, ok := LookupItem("plato_key_2b_ridge")
	if !ok {
		t.Fatal("missing plato_key_2b_ridge")
	}
	if got := pk.TargetRelPath(); got != "plato_keys/qwen3vl_2b_to_h3_32b_ridge.safetensors" {
		t.Fatalf("unexpected plato key target: %s", got)
	}
	if got := pk.ResolveURL("https://huggingface.co"); !strings.Contains(got, "/datasets/sfumato-ai/tela-showcase/resolve/main/plato-keys/") {
		t.Fatalf("expected dataset URL for plato key, got %s", got)
	}

	ostris, ok := LookupItem("image_vae_2d")
	if !ok {
		t.Fatal("missing image_vae_2d")
	}
	if got := ostris.TargetRelPath(); got != "vae/ostris_h3_image_vae_fp16.safetensors" {
		t.Fatalf("unexpected ostris target: %s", got)
	}

	ideo, ok := LookupItem("ideogram_46_int8")
	if !ok || !ideo.Gated {
		t.Fatalf("ideogram_46_int8 must be marked gated: %+v", ideo)
	}
}

func TestBuildCatalogViewFiltersBlackwellAndDiskFit(t *testing.T) {
	diagAda := &engine.SystemDiagnosis{
		Doctor: &engine.DoctorReport{
			GPU: engine.DoctorGPU{OK: true, Name: "NVIDIA L4", CC: 89, VRAMTotalMB: 23034},
		},
		Inventory: engine.ModelInventory{
			DiffusionModels: []string{"minimax-h3-ref2va-int4.safetensors"},
			VAEs:            []string{"relayvsr_flash_vae_x2_fp32.safetensors"},
			FreeBytes:       10 << 30, // 10 GiB free
		},
	}

	view := BuildCatalogView(diagAda)
	var foundRef2VA, foundNVFP4 bool
	for _, it := range view.Items {
		if it.ID == "dit_ref2va_int4" {
			foundRef2VA = true
			if !it.Installed || !it.Compatible {
				t.Fatalf("expected dit_ref2va_int4 installed & compatible on sm_89: %+v", it)
			}
		}
		if it.ID == "dit_ref2va_nvfp4" {
			foundNVFP4 = true
			if it.Compatible {
				t.Fatalf("expected NVFP4 incompatible on sm_89: %+v", it)
			}
		}
	}
	if !foundRef2VA || !foundNVFP4 {
		t.Fatal("missing expected items in catalog view")
	}

	for _, b := range view.Bundles {
		if b.ID == "bundle_blackwell_nvfp4" && b.Compatible {
			t.Fatalf("expected blackwell bundle incompatible on sm_89")
		}
		if b.ID == "bundle_relayvsr_x2" && !b.FitsDisk {
			t.Fatalf("expected relayvsr x2 (~4.8GB missing) to fit 10GiB disk: %+v", b)
		}
		if b.ID == "bundle_h3_int8_full" && b.FitsDisk {
			t.Fatalf("expected h3 int8 full (~64GB) to NOT fit 10GiB disk: %+v", b)
		}
	}

	// On Blackwell sm_120, NVFP4 bundle must become compatible & recommended.
	diagBlackwell := &engine.SystemDiagnosis{
		Doctor: &engine.DoctorReport{
			GPU: engine.DoctorGPU{OK: true, Name: "RTX 5090", CC: 120, VRAMTotalMB: 32607},
		},
		Inventory: engine.ModelInventory{FreeBytes: 200 << 30},
	}
	view5090 := BuildCatalogView(diagBlackwell)
	for _, b := range view5090.Bundles {
		if b.ID == "bundle_blackwell_nvfp4" {
			if !b.Compatible || !b.Recommended {
				t.Fatalf("expected blackwell bundle compatible & recommended on RTX 5090: %+v", b)
			}
		}
	}
}
