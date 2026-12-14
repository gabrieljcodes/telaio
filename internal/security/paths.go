package security

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

var (
	ErrInvalidAssetName = errors.New("invalid bare asset name")
	ErrInvalidSubdir    = errors.New("invalid model subdirectory")
	ErrPathEscape       = errors.New("path escapes allowed root")
	ErrAssetNotFound    = errors.New("asset not found in configured model roots")
)

// ModelSubdirs defines the strict allowlist of subdirectories scanned/resolved under model roots.
var ModelSubdirs = map[string]bool{
	"diffusion_models":      true,
	"upscale_models":        true,
	"text_encoders":         true,
	"vae":                   true,
	"loras":                 true,
	"refmods":               true,
	"plato_keys":            true,
	"model_patches":         true,
	"latent_upscale_models": true,
	"dials":                 true,
}

// ValidateBareAssetName verifies that name is a single bare filename with no path separators,
// drive prefixes, traversal tokens, control characters, or colon modifiers.
func ValidateBareAssetName(name string) error {
	if name == "" {
		return fmt.Errorf("%w: empty name", ErrInvalidAssetName)
	}
	if strings.TrimSpace(name) != name {
		return fmt.Errorf("%w: leading or trailing whitespace", ErrInvalidAssetName)
	}
	if name == "." || name == ".." || strings.HasPrefix(name, ".") {
		return fmt.Errorf("%w: dot-prefixed name %q", ErrInvalidAssetName, name)
	}
	if strings.ContainsAny(name, "/\\:\x00\r\n") {
		return fmt.Errorf("%w: forbidden characters in %q", ErrInvalidAssetName, name)
	}
	if strings.Contains(name, "..") {
		return fmt.Errorf("%w: traversal sequence in %q", ErrInvalidAssetName, name)
	}
	return nil
}

// SafeJoinUnderRoot joins rel under root and verifies that the resulting path (after resolving
// existing symlinks) remains strictly contained within root.
func SafeJoinUnderRoot(root, rel string) (string, error) {
	if strings.TrimSpace(root) == "" || strings.TrimSpace(rel) == "" {
		return "", fmt.Errorf("%w: empty root or relative path", ErrPathEscape)
	}
	if strings.ContainsAny(rel, "\x00\r\n") {
		return "", fmt.Errorf("%w: control character in relative path", ErrPathEscape)
	}
	// Reject Windows-style drive prefixes or UNC paths even on Linux.
	if strings.HasPrefix(rel, `\\`) || (len(rel) >= 2 && rel[1] == ':') {
		return "", fmt.Errorf("%w: absolute or drive-qualified path %q", ErrPathEscape, rel)
	}
	if filepath.IsAbs(rel) || strings.HasPrefix(rel, "/") || strings.HasPrefix(rel, `\`) {
		return "", fmt.Errorf("%w: absolute path %q", ErrPathEscape, rel)
	}

	absRoot, err := filepath.Abs(root)
	if err != nil {
		return "", fmt.Errorf("resolve root: %w", err)
	}
	canonRoot := evalExistingPath(absRoot)

	// Normalize backslashes on Unix so Windows-style traversal strings are caught uniformly.
	normRel := strings.ReplaceAll(rel, `\`, string(filepath.Separator))
	cleanedRel := filepath.Clean(normRel)
	if cleanedRel == "." || cleanedRel == ".." || strings.HasPrefix(cleanedRel, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q", ErrPathEscape, rel)
	}

	candidate := filepath.Join(canonRoot, cleanedRel)
	canonCandidate := evalExistingPath(candidate)

	relCheck, err := filepath.Rel(canonRoot, canonCandidate)
	if err != nil {
		return "", fmt.Errorf("%w: %v", ErrPathEscape, err)
	}
	if relCheck == "." || relCheck == ".." || strings.HasPrefix(relCheck, ".."+string(filepath.Separator)) {
		return "", fmt.Errorf("%w: %q escapes %q", ErrPathEscape, rel, canonRoot)
	}
	return canonCandidate, nil
}

// ResolveAssetInRoots resolves a bare model filename inside <root>/<subdir> across ordered roots.
// Path traversal and symlink escapes outside <root>/<subdir> are strictly rejected.
func ResolveAssetInRoots(roots []string, subdir, bareName string) (string, error) {
	if !ModelSubdirs[subdir] {
		return "", fmt.Errorf("%w: %q", ErrInvalidSubdir, subdir)
	}
	if err := ValidateBareAssetName(bareName); err != nil {
		return "", err
	}

	for _, root := range roots {
		if strings.TrimSpace(root) == "" {
			continue
		}
		base := filepath.Join(root, subdir)
		info, err := os.Stat(base)
		if err != nil || !info.IsDir() {
			continue
		}
		target, err := SafeJoinUnderRoot(base, bareName)
		if err != nil {
			// A symlink inside base pointing outside base must fail closed immediately.
			return "", err
		}
		fi, err := os.Stat(target)
		if err == nil && !fi.IsDir() {
			return target, nil
		}
	}
	return "", fmt.Errorf("%w: %s/%s", ErrAssetNotFound, subdir, bareName)
}

// evalExistingPath resolves symlinks for the deepest existing ancestor of p and re-appends
// the non-existing tail segments.
func evalExistingPath(p string) string {
	clean := filepath.Clean(p)
	if resolved, err := filepath.EvalSymlinks(clean); err == nil {
		return resolved
	}
	var tail []string
	cur := clean
	for {
		parent := filepath.Dir(cur)
		if parent == cur {
			return clean
		}
		tail = append([]string{filepath.Base(cur)}, tail...)
		cur = parent
		if resolved, err := filepath.EvalSymlinks(cur); err == nil {
			parts := append([]string{resolved}, tail...)
			return filepath.Join(parts...)
		}
	}
}
