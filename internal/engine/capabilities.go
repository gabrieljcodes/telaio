package engine

import (
	"bytes"
	"context"
	"os/exec"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/telaio/telaio/internal/procguard"
)

var (
	versionRe = regexp.MustCompile(`(\d+\.\d+\.\d+)`)
	abiRe     = regexp.MustCompile(`abi\s+v?(\d+)`)
)

// ParseTelaVersion extracts semver and ABI number from `tela --version` output
// (e.g. "sfumato tela 0.5.1 (abi v4)" -> "0.5.1", 4).
func ParseTelaVersion(raw string) (string, int) {
	var ver string
	var abi int
	if m := versionRe.FindStringSubmatch(raw); len(m) >= 2 {
		ver = m[1]
	}
	if m := abiRe.FindStringSubmatch(strings.ToLower(raw)); len(m) >= 2 {
		if n, err := strconv.Atoi(m[1]); err == nil {
			abi = n
		}
	}
	return ver, abi
}

// CompareSemver compares two dot-separated semver strings (returns -1, 0, or 1).
func CompareSemver(a, b string) int {
	pa := parseSemverParts(a)
	pb := parseSemverParts(b)
	for i := 0; i < 3; i++ {
		if pa[i] < pb[i] {
			return -1
		}
		if pa[i] > pb[i] {
			return 1
		}
	}
	return 0
}

func parseSemverParts(v string) [3]int {
	var out [3]int
	v = strings.TrimPrefix(strings.TrimSpace(v), "v")
	if idx := strings.IndexAny(v, "-+"); idx >= 0 {
		v = v[:idx]
	}
	parts := strings.Split(v, ".")
	for i := 0; i < len(parts) && i < 3; i++ {
		if n, err := strconv.Atoi(parts[i]); err == nil {
			out[i] = n
		}
	}
	return out
}

// ProbeBinaryCapabilities inspects `tela --version` and `--help` outputs to build a
// version-accurate capability matrix.
func ProbeBinaryCapabilities(ctx context.Context, telaBin string) (string, int, BinaryCapabilities) {
	var caps BinaryCapabilities
	if strings.TrimSpace(telaBin) == "" {
		return "", 0, caps
	}

	var verOut, rootHelp, renderHelp, serveHelp string
	var wg sync.WaitGroup
	wg.Add(4)
	go func() { defer wg.Done(); verOut = runQuickCommand(ctx, telaBin, "--version") }()
	go func() { defer wg.Done(); rootHelp = strings.ToLower(runQuickCommand(ctx, telaBin, "--help")) }()
	go func() { defer wg.Done(); renderHelp = strings.ToLower(runQuickCommand(ctx, telaBin, "render", "--help")) }()
	go func() { defer wg.Done(); serveHelp = strings.ToLower(runQuickCommand(ctx, telaBin, "serve", "--help")) }()
	wg.Wait()

	ver, abi := ParseTelaVersion(verOut)
	combined := rootHelp + "\n" + renderHelp + "\n" + serveHelp

	caps.HasServe = strings.Contains(combined, "tela serve") || strings.Contains(serveHelp, "--listen") || strings.Contains(serveHelp, "--port")
	caps.HasRefMod = strings.Contains(combined, "tela refmod") || strings.Contains(combined, "--refmod")
	caps.HasQuantize = strings.Contains(combined, "tela quantize")

	caps.HasServeAPIKeyFile = strings.Contains(combined, "--api-key-file")
	caps.HasServeAllowLocalPaths = strings.Contains(combined, "--allow-local-paths") || caps.HasServeAPIKeyFile
	caps.HasUpscaler = strings.Contains(combined, "--upscaler")
	caps.HasLatentUpscaler = strings.Contains(combined, "--latent-upscaler") || (ver != "" && CompareSemver(ver, "0.5.20") >= 0)
	caps.HasPlatoKey = strings.Contains(combined, "--plato-key")
	caps.HasControlNet = strings.Contains(combined, "--controlnet")
	caps.HasDials = strings.Contains(combined, "--dial")
	caps.HasIdeogram = strings.Contains(combined, "--snapback") || (ver != "" && CompareSemver(ver, "0.5.20") >= 0)
	caps.HasServeEventsSSE = caps.HasServeAPIKeyFile || (ver != "" && CompareSemver(ver, "0.5.20") >= 0)

	return ver, abi, caps
}

func runQuickCommand(ctx context.Context, bin string, args ...string) string {
	cctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()

	cmd := exec.CommandContext(cctx, bin, args...)
	var buf bytes.Buffer
	cmd.Stdout = &buf
	cmd.Stderr = &buf

	mc := procguard.Wrap(cmd)
	if err := mc.Start(); err != nil {
		return ""
	}
	_ = mc.Wait()
	return buf.String()
}
