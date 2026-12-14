package compiler

import (
	"fmt"
	"math"
)

// EstimateVRAM computes a practical upfront VRAM/streaming estimate for the UI footer.
func EstimateVRAM(
	family, ditQuant string,
	width, height, frames int,
	isImage bool,
	refImages, refVideos int,
	cfg float64,
	sparkOn bool,
	windowFrames int,
	budgetGB float64,
	gpuVRAMTotalMB uint64,
	upscalerModel string,
) VRAMEstimate {
	weightsGB := estimateWeightsGB(family, ditQuant, upscalerModel)
	mp := 0.92
	if width > 0 && height > 0 {
		mp = float64(width*height) / 1_000_000.0
	}

	var actGB float64
	switch family {
	case "upscaler":
		actGB = 1.4 + 0.35*mp
		if !isImage && frames > 1 {
			actGB += 0.03 * float64(minInt(frames, 124))
		}
	case "ideogram4":
		refM := 1.0 + 0.15*float64(minInt(refImages, 4))
		actGB = (1.1 + 0.55*mp) * refM
	default: // h3 / viggle
		if isImage {
			cfgM := 1.0
			if cfg > 1.0 {
				cfgM = 1.55
			}
			refM := 1.0
			if refImages >= 3 {
				refM = 1.25
			} else if refImages >= 1 {
				refM = 1.10
			}
			actGB = (0.8 + 0.25*mp) * cfgM * refM
		} else {
			effFrames := frames
			if effFrames <= 0 {
				effFrames = 73
			}
			if windowFrames > 0 && windowFrames < effFrames {
				effFrames = windowFrames
			}
			dur := math.Max(1.0, float64(effFrames)/24.0)
			denseM := 1.0
			if !sparkOn {
				denseM = 1.45
			}
			cfgM := 1.0
			if cfg > 1.0 {
				cfgM = 1.65
			}
			refM := 1.0
			if refVideos > 0 || refImages >= 3 {
				refM = 1.25
			} else if refImages >= 1 {
				refM = 1.10
			}
			actGB = (0.75 + 0.42*mp*dur) * denseM * cfgM * refM
		}
	}

	weightsGB = round1(weightsGB)
	actGB = round1(actGB)
	peakGB := round1(weightsGB + actGB)

	totalGB := float64(gpuVRAMTotalMB) / 1024.0
	effBudget := budgetGB
	if effBudget <= 0 && totalGB > 0 {
		effBudget = round1(math.Max(3.0, totalGB-1.5))
	}

	willStream := effBudget > 0 && peakGB > effBudget
	willAutoWindow := !isImage && family != "upscaler" && windowFrames == 0 && effBudget > 0 && (actGB+2.9) > effBudget

	var summary string
	switch {
	case effBudget > 0 && willStream:
		summary = fmt.Sprintf("~%.1f GB est · Roofline streaming within %.1f GB budget", peakGB, effBudget)
	case effBudget > 0:
		summary = fmt.Sprintf("~%.1f GB est · Fits resident (%.1f GB headroom)", peakGB, math.Max(0, effBudget-peakGB))
	default:
		summary = fmt.Sprintf("~%.1f GB est (weights %.1f GB + activations %.1f GB)", peakGB, weightsGB, actGB)
	}

	return VRAMEstimate{
		ResidentWeightsGB: weightsGB,
		ActivationsGB:     actGB,
		EstimatedPeakGB:   peakGB,
		EffectiveBudgetGB: round1(effBudget),
		WillStream:        willStream,
		WillAutoWindow:    willAutoWindow,
		Summary:           summary,
	}
}

func estimateWeightsGB(family, ditQuant, upscalerModel string) float64 {
	if family == "upscaler" {
		switch upscalerModel {
		case "seedvr2-7b":
			return 9.9
		case "seedvr2", "seedvr2-3b":
			return 5.5
		default:
			return 4.8
		}
	}
	if family == "ideogram4" {
		if ditQuant == "bf16" {
			return 18.0
		}
		return 9.5
	}
	switch ditQuant {
	case "bf16":
		return 42.0
	case "int8":
		return 24.2
	case "nvfp4", "nvfp4a8":
		return 13.8
	case "w4a8", "w4a4", "int4":
		return 12.8
	default:
		return 24.2
	}
}

func round1(v float64) float64 { return math.Round(v*10.0) / 10.0 }

func minInt(a, b int) int {
	if a < b {
		return a
	}
	return b
}
