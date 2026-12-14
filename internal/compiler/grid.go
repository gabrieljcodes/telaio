package compiler

import (
	"fmt"
	"math"
	"regexp"
	"strconv"
	"strings"
)

const (
	ViggleSwapKnots = "1.0,0.990476,0.965243,0.923077,0.8,0.631579,0.0"
	ViggleEditKnots = "1.0,0.983607,0.96,0.923077,0.857143,0.705882,0.0"
	Pika6StepKnots  = "1.0,0.972973,0.923077,0.8,0.571429,0.333333,0.0"
)

var (
	safeShellTokenRe = regexp.MustCompile(`^[A-Za-z0-9._:/=,+@-]+$`)
	whSizeRe         = regexp.MustCompile(`^(\d+)[xX](\d+)$`)
	mpSizeRe         = regexp.MustCompile(`^(\d+(?:\.\d+)?)mp$`)
	budgetRe         = regexp.MustCompile(`^(\d+(?:\.\d+)?)(mb|mib|gb|gib)$`)
)

// Align32 snaps a dimension to the nearest multiple of 32 (minimum 256).
func Align32(px int) int {
	if px <= 256 {
		return 256
	}
	return ((px + 16) / 32) * 32
}

// IsMultipleOf32 checks whether px is >= 256 and divisible by 32.
func IsMultipleOf32(px int) bool {
	return px >= 256 && px%32 == 0
}

// RoundUpH3Frames rounds a video frame count UP onto MiniMax-H3's 17k+5 grid
// (matching tela native/src/models/h3/geometry.cpp:round_up_frames).
func RoundUpH3Frames(frames int) int {
	if frames <= 1 {
		return 1
	}
	if frames <= 5 {
		return 5
	}
	k := (frames - 5 + 16) / 17
	return 17*k + 5
}

// SecondsToH3Frames snaps a duration in seconds @ 24fps to the nearest 17k+5 H3 frame count (min 22).
func SecondsToH3Frames(sec float64) int {
	if sec < 0.25 {
		sec = 0.25
	}
	k := int(math.Round((sec*24.0 - 5.0) / 17.0))
	if k < 1 {
		k = 1
	}
	return 17*k + 5
}

// SnapWindowFrames snaps context window length onto 17k+5 (min 73 = 17*4+5).
func SnapWindowFrames(raw int) int {
	if raw <= 0 {
		return 0
	}
	k := int(math.Round(float64(raw-5) / 17.0))
	if k < 4 {
		k = 4
	}
	return 17*k + 5
}

// SnapWindowOverlap snaps context window overlap onto 17j+5 (min 22, strictly < windowFrames).
func SnapWindowOverlap(raw, windowFrames int) int {
	if windowFrames <= 73 {
		return 22
	}
	maxJ := (windowFrames-5)/17 - 1
	if maxJ < 1 {
		maxJ = 1
	}
	if raw <= 0 {
		raw = 39
	}
	j := int(math.Round(float64(raw-5) / 17.0))
	if j < 1 {
		j = 1
	}
	if j > maxJ {
		j = maxJ
	}
	return 17*j + 5
}

// CountH3Windows returns the number of temporal context windows for (frames, wf, wo).
func CountH3Windows(frames, wf, wo int) int {
	if wf <= 0 || frames <= wf {
		return 1
	}
	stride := wf - wo
	if stride < 17 {
		stride = 17
	}
	return 1 + int(math.Ceil(float64(frames-wf)/float64(stride)))
}

// ValidateKnotsCSV checks that knots is a strictly decreasing CSV of floats in [0.0, 1.0] ending in 0.
// Returns the normalized CSV and step count (len - 1).
func ValidateKnotsCSV(raw string) (string, int, error) {
	cleaned := strings.TrimSpace(raw)
	if cleaned == "" {
		return "", 0, nil
	}
	fields := strings.FieldsFunc(cleaned, func(r rune) bool {
		return r == ',' || r == ' ' || r == '\t' || r == '\n' || r == '\r'
	})
	if len(fields) < 2 {
		return "", 0, fmt.Errorf("knots requires at least 2 strictly decreasing values (e.g. 1.0,0.5,0.0)")
	}
	vals := make([]float64, 0, len(fields))
	norm := make([]string, 0, len(fields))
	for _, f := range fields {
		v, err := strconv.ParseFloat(f, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) {
			return "", 0, fmt.Errorf("invalid knot value %q", f)
		}
		if v < 0.0 || v > 1.0 {
			return "", 0, fmt.Errorf("knot value %v out of [0.0, 1.0]", v)
		}
		if len(vals) > 0 && v >= vals[len(vals)-1] {
			return "", 0, fmt.Errorf("knots must be strictly decreasing (%v followed by %v)", vals[len(vals)-1], v)
		}
		vals = append(vals, v)
		norm = append(norm, strconv.FormatFloat(v, 'f', -1, 64))
	}
	if vals[len(vals)-1] != 0.0 {
		return "", 0, fmt.Errorf("knots must end with 0.0 (got %v)", vals[len(vals)-1])
	}
	// Format terminal 0 cleanly as 0.0 if it was 0
	if norm[len(norm)-1] == "0" {
		norm[len(norm)-1] = "0.0"
	}
	return strings.Join(norm, ","), len(vals) - 1, nil
}

// NormalizeShift validates and normalizes `--shift` into dual-clock `video/audio` format
// (converting scalar ComfyUI shifts like "6" or "6.0" into "6/3").
func NormalizeShift(raw string) (string, error) {
	s := strings.TrimSpace(raw)
	if s == "" {
		return "", nil
	}
	if !strings.Contains(s, "/") {
		v, err := strconv.ParseFloat(s, 64)
		if err != nil || math.IsNaN(v) || math.IsInf(v, 0) || v <= 0 {
			return "", fmt.Errorf("invalid --shift value %q (expected positive V/A like 12/3 or 6/3)", raw)
		}
		return strconv.FormatFloat(v, 'g', -1, 64) + "/3", nil
	}
	parts := strings.Split(s, "/")
	if len(parts) != 2 {
		return "", fmt.Errorf("invalid --shift value %q (expected V/A)", raw)
	}
	v, err1 := strconv.ParseFloat(strings.TrimSpace(parts[0]), 64)
	a, err2 := strconv.ParseFloat(strings.TrimSpace(parts[1]), 64)
	if err1 != nil || err2 != nil || v <= 0 || a <= 0 || math.IsNaN(v) || math.IsNaN(a) || math.IsInf(v, 0) || math.IsInf(a, 0) {
		return "", fmt.Errorf("invalid --shift value %q (both V and A must be positive numbers)", raw)
	}
	return strconv.FormatFloat(v, 'g', -1, 64) + "/" + strconv.FormatFloat(a, 'g', -1, 64), nil
}

// ParseBudgetGB parses a `--vram-budget` or `--ram-budget` value like "6gb", "7230mb", "12gib".
func ParseBudgetGB(raw string) (float64, bool, error) {
	s := strings.ToLower(strings.TrimSpace(raw))
	if s == "" || s == "auto" {
		return 0, false, nil
	}
	m := budgetRe.FindStringSubmatch(s)
	if len(m) != 3 {
		return 0, false, fmt.Errorf("invalid memory budget %q (expected auto, <N>gb, or <N>mb)", raw)
	}
	v, err := strconv.ParseFloat(m[1], 64)
	if err != nil || v <= 0 {
		return 0, false, fmt.Errorf("invalid memory budget %q", raw)
	}
	switch m[2] {
	case "mb", "mib":
		return v / 1024.0, true, nil
	default:
		return v, true, nil
	}
}

// ShellQuote formats an argument for copy-pasteable POSIX shells.
func ShellQuote(arg string) string {
	if arg == "" {
		return "''"
	}
	if safeShellTokenRe.MatchString(arg) {
		return arg
	}
	return "'" + strings.ReplaceAll(arg, "'", `'\''`) + "'"
}

// FormatCLICommand produces a readable, copy-pasteable shell command from argv.
func FormatCLICommand(bin string, args []string) string {
	if strings.TrimSpace(bin) == "" {
		bin = "tela"
	}
	parts := make([]string, 0, 1+len(args))
	parts = append(parts, ShellQuote(bin))
	for _, a := range args {
		parts = append(parts, ShellQuote(a))
	}
	return strings.Join(parts, " ")
}
