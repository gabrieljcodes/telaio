package engine

import (
	"bytes"
	"regexp"
	"strconv"
	"strings"
)

var (
	ansiEscapeRe = regexp.MustCompile(`\x1b\[[0-9;?]*[a-zA-Z]|\x1b\][^\x07\x1b]*(?:\x07|\x1b\\)`)
	windowStepRe = regexp.MustCompile(`window=(\d+)/(\d+).*?step=(\d+)/(\d+)`)
	stepPairRe   = regexp.MustCompile(`(?i)\bstep[\s=]+(\d+)/(\d+)`)
)

// StderrEvent holds a sanitized line emitted by `tela` stderr plus any extracted stage/progress.
type StderrEvent struct {
	Line     string `json:"line"`
	Stage    string `json:"stage,omitempty"`    // load | encode | sample | decode
	Progress int    `json:"progress,omitempty"` // 0..99 (0 means no progress update)
	IsWarn   bool   `json:"is_warn,omitempty"`
	IsPerf   bool   `json:"is_perf,omitempty"`
}

// ParseStderrLine strips ANSI codes and extracts monotonic stage/progress hints from `tela` stderr logs.
func ParseStderrLine(raw string) StderrEvent {
	clean := strings.TrimSpace(ansiEscapeRe.ReplaceAllString(raw, ""))
	if clean == "" {
		return StderrEvent{}
	}
	ev := StderrEvent{Line: clean}
	low := strings.ToLower(clean)

	if strings.Contains(low, "[tela:perf]") {
		ev.IsPerf = true
	}
	if strings.Contains(low, "[tela:warn]") || strings.Contains(low, "warning:") {
		ev.IsWarn = true
	}

	// 1. Multi-window step progress: window_step phase=seq window=1/3 step=2/6
	if m := windowStepRe.FindStringSubmatch(low); len(m) == 5 {
		w, _ := strconv.Atoi(m[1])
		wt, _ := strconv.Atoi(m[2])
		s, _ := strconv.Atoi(m[3])
		st, _ := strconv.Atoi(m[4])
		if wt > 0 && st > 0 && w >= 1 && s >= 0 {
			frac := float64((w-1)*st+s) / float64(wt*st)
			ev.Stage = "sample"
			ev.Progress = clampPct(18 + int(frac*67.0))
			return ev
		}
	}

	// 2. Single-pass step progress: step 3/12 or step=3/12
	if m := stepPairRe.FindStringSubmatch(low); len(m) == 3 {
		s, _ := strconv.Atoi(m[1])
		st, _ := strconv.Atoi(m[2])
		if st > 0 && s >= 0 {
			frac := float64(s) / float64(st)
			ev.Stage = "sample"
			ev.Progress = clampPct(18 + int(frac*67.0))
			return ev
		}
	}

	// 3. Stage keyword heuristics from tela's native log(...) lines
	switch {
	case strings.HasPrefix(low, "decode ") || strings.HasPrefix(low, "image_vae") || strings.HasPrefix(low, "video_vae") || strings.HasPrefix(low, "dwd_head"):
		ev.Stage = "decode"
		ev.Progress = 88
	case strings.HasPrefix(low, "dit_stream") || strings.HasPrefix(low, "cuda_graph") || strings.HasPrefix(low, "step_cache"):
		ev.Stage = "sample"
		ev.Progress = 22
	case strings.HasPrefix(low, "text_encoder") || strings.HasPrefix(low, "codecs "):
		ev.Stage = "encode"
		ev.Progress = 15
	case strings.HasPrefix(low, "dit_load") || strings.HasPrefix(low, "model ") || strings.HasPrefix(low, "lora_branch") || strings.HasPrefix(low, "controlnet ") || strings.HasPrefix(low, "pdd "):
		ev.Stage = "load"
		ev.Progress = 8
	}

	return ev
}

func clampPct(v int) int {
	if v < 1 {
		return 1
	}
	if v > 99 {
		return 99
	}
	return v
}

// ScanCRLF is a bufio.SplitFunc that splits on either \n or \r so in-place progress lines flush immediately.
func ScanCRLF(data []byte, atEOF bool) (advance int, token []byte, err error) {
	if atEOF && len(data) == 0 {
		return 0, nil, nil
	}
	if i := bytes.IndexAny(data, "\r\n"); i >= 0 {
		adv := i + 1
		if data[i] == '\r' && i+1 < len(data) && data[i+1] == '\n' {
			adv++
		}
		return adv, data[:i], nil
	}
	if atEOF {
		return len(data), data, nil
	}
	return 0, nil, nil
}
