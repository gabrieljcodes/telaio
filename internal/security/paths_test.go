package security

import (
	"errors"
	"os"
	"path/filepath"
	"runtime"
	"testing"
)

func TestValidateBareAssetName(t *testing.T) {
	valid := []string{
		"minimax_h3_ref2va_pruned_int8_convrot.safetensors",
		"ideogram_4.6_int8_convrot.safetensors",
		"la_dama_1mp.safetensors",
		"model-v1.3_int4.safetensors",
	}
	for _, name := range valid {
		if err := ValidateBareAssetName(name); err != nil {
			t.Fatalf("expected valid name %q, got %v", name, err)
		}
	}

	invalid := []string{
		"",
		".",
		"..",
		".hidden.safetensors",
		"../secret.safetensors",
		"sub/model.safetensors",
		`sub\model.safetensors`,
		`C:\model.safetensors`,
		"model.safetensors:1.0",
		"model\x00.safetensors",
		"model\n.safetensors",
		" model.safetensors",
	}
	for _, name := range invalid {
		if err := ValidateBareAssetName(name); err == nil {
			t.Fatalf("expected invalid name %q to be rejected", name)
		}
	}
}

func TestSafeJoinUnderRoot(t *testing.T) {
	root := t.TempDir()
	outside := t.TempDir()

	got, err := SafeJoinUnderRoot(root, "2026-12-13/out.mp4")
	if err != nil {
		t.Fatalf("expected valid relative path, got %v", err)
	}
	expected := filepath.Join(evalExistingPath(root), "2026-12-13", "out.mp4")
	if got != expected {
		t.Fatalf("expected %s, got %s", expected, got)
	}

	for _, bad := range []string{
		"../escape.mp4",
		"a/../../escape.mp4",
		"/etc/passwd",
		`C:\Windows\win.ini`,
		`\\server\share\file`,
		`a\..\..\escape.mp4`,
		".",
	} {
		if _, err := SafeJoinUnderRoot(root, bad); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected ErrPathEscape for %q, got %v", bad, err)
		}
	}

	if runtime.GOOS != "windows" {
		secret := filepath.Join(outside, "secret.safetensors")
		if err := os.WriteFile(secret, []byte("secret"), 0o600); err != nil {
			t.Fatal(err)
		}
		link := filepath.Join(root, "escape.safetensors")
		if err := os.Symlink(secret, link); err != nil {
			t.Fatal(err)
		}
		if _, err := SafeJoinUnderRoot(root, "escape.safetensors"); !errors.Is(err, ErrPathEscape) {
			t.Fatalf("expected symlink escape to be blocked, got %v", err)
		}
	}
}

func TestResolveAssetInRoots(t *testing.T) {
	root1 := t.TempDir()
	root2 := t.TempDir()

	if err := os.MkdirAll(filepath.Join(root1, "diffusion_models"), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.MkdirAll(filepath.Join(root2, "diffusion_models"), 0o755); err != nil {
		t.Fatal(err)
	}
	f1 := filepath.Join(root1, "diffusion_models", "first.safetensors")
	f2 := filepath.Join(root2, "diffusion_models", "second.safetensors")
	if err := os.WriteFile(f1, []byte("1"), 0o644); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(f2, []byte("2"), 0o644); err != nil {
		t.Fatal(err)
	}

	roots := []string{root1, root2}
	got, err := ResolveAssetInRoots(roots, "diffusion_models", "second.safetensors")
	if err != nil {
		t.Fatalf("expected asset from root2, got %v", err)
	}
	if got != evalExistingPath(f2) {
		t.Fatalf("unexpected resolved path: %s", got)
	}

	if _, err := ResolveAssetInRoots(roots, "invalid_dir", "first.safetensors"); !errors.Is(err, ErrInvalidSubdir) {
		t.Fatalf("expected ErrInvalidSubdir, got %v", err)
	}
	if _, err := ResolveAssetInRoots(roots, "diffusion_models", "../first.safetensors"); !errors.Is(err, ErrInvalidAssetName) {
		t.Fatalf("expected ErrInvalidAssetName, got %v", err)
	}
	if _, err := ResolveAssetInRoots(roots, "diffusion_models", "missing.safetensors"); !errors.Is(err, ErrAssetNotFound) {
		t.Fatalf("expected ErrAssetNotFound, got %v", err)
	}
}
