package compiler

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"
)

// SidecarPath returns the `<out>.json` sidecar path matching tela's `metadata_sidecar_path()`.
func SidecarPath(outputPath string) string {
	ext := filepath.Ext(outputPath)
	if strings.EqualFold(ext, ".json") {
		return outputPath + ".json"
	}
	return strings.TrimSuffix(outputPath, ext) + ".json"
}

// BuildSidecarSpec produces a JSON object 1:1 compatible with `tela render --from <file.json>`
// as parsed by `tela/native/apps/tela/render_spec.cpp:load_spec_file` (`spec_to_json`).
func BuildSidecarSpec(
	telaVersion string,
	req CompileRequest,
	modelName string,
	sizeLabel string,
	width, height, frames int,
	cfg float64,
	seed int64,
	resolvedRefs []string,
	options []string,
) map[string]any {
	if telaVersion == "" {
		telaVersion = "0.5.20"
	}
	spec := map[string]any{
		"tela_version": telaVersion,
		"prompt":       req.Prompt,
		"seed":         seed,
	}
	if strings.TrimSpace(req.PromptNeg) != "" {
		spec["prompt_neg"] = req.PromptNeg
	}
	if strings.TrimSpace(modelName) != "" {
		spec["model"] = modelName
	}

	skipMP := ""
	if sizeLabel != "" {
		if m := mpSizeRe.FindStringSubmatch(strings.ToLower(sizeLabel)); len(m) == 2 && width <= 0 && height <= 0 {
			spec["size"] = sizeLabel
			skipMP = "megapixels=" + m[1]
		} else if width > 0 && height > 0 {
			spec["size"] = fmt.Sprintf("%dx%d", width, height)
		} else {
			spec["size"] = sizeLabel
		}
	}
	if width > 0 {
		spec["width"] = width
	}
	if height > 0 {
		spec["height"] = height
	}
	if frames > 0 {
		spec["frames"] = frames
	}
	if cfg > 0 {
		spec["cfg"] = cfg
	}
	if len(resolvedRefs) > 0 {
		spec["refs"] = append([]string(nil), resolvedRefs...)
	}

	cleanOpts := make([]string, 0, len(options))
	for _, o := range options {
		// render_spec.cpp:parse_spec_json strictly requires key=value form for every options[] entry.
		if !strings.Contains(o, "=") {
			continue
		}
		if skipMP != "" && o == skipMP {
			skipMP = ""
			continue
		}
		cleanOpts = append(cleanOpts, o)
	}
	if len(cleanOpts) > 0 {
		spec["options"] = cleanOpts
	}

	if req.CRF != nil && *req.CRF != 16 {
		spec["crf"] = *req.CRF
	}
	if pf := strings.ToLower(strings.TrimSpace(req.PixFmt)); pf != "" && pf != "yuv420p" {
		spec["pix_fmt"] = pf
	}
	return spec
}

// WriteSidecarAtomic writes spec as pretty-printed JSON atomically (temp file + fsync + rename).
func WriteSidecarAtomic(outputPath string, spec map[string]any) (string, error) {
	if len(spec) == 0 {
		return "", nil
	}
	dst := SidecarPath(outputPath)
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return "", fmt.Errorf("create sidecar dir: %w", err)
	}
	raw, err := json.MarshalIndent(spec, "", "  ")
	if err != nil {
		return "", fmt.Errorf("marshal sidecar: %w", err)
	}
	raw = append(raw, '\n')

	tmp := fmt.Sprintf("%s.tmp.%d.%d", dst, os.Getpid(), time.Now().UnixNano())
	fp, err := os.OpenFile(tmp, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o644)
	if err != nil {
		return "", fmt.Errorf("open sidecar temp: %w", err)
	}
	cleanup := true
	defer func() {
		if cleanup {
			_ = fp.Close()
			_ = os.Remove(tmp)
		}
	}()
	if _, err := fp.Write(raw); err != nil {
		return "", fmt.Errorf("write sidecar: %w", err)
	}
	if err := fp.Sync(); err != nil {
		return "", fmt.Errorf("sync sidecar: %w", err)
	}
	if err := fp.Close(); err != nil {
		return "", fmt.Errorf("close sidecar: %w", err)
	}
	if err := os.Rename(tmp, dst); err != nil {
		return "", fmt.Errorf("rename sidecar: %w", err)
	}
	cleanup = false
	return dst, nil
}
