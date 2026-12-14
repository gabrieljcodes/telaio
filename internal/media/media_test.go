package media

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/color"
	"image/jpeg"
	"image/png"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/store"
)

func makeTestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var state uint32 = 0x12345678
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			state = state*1664525 + 1013904223
			img.SetRGBA(x, y, color.RGBA{
				R: uint8(state >> 24),
				G: uint8(state >> 16),
				B: uint8(state >> 8),
				A: 255,
			})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func newTestMediaManager(t *testing.T, opts *ManagerConfig) (*Manager, *config.Config, *store.Store) {
	t.Helper()
	tmp := t.TempDir()
	cfg := &config.Config{
		DataDir:   filepath.Join(tmp, "data"),
		ModelsDir: filepath.Join(tmp, "models"),
		OutputDir: filepath.Join(tmp, "outputs"),
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	return NewManager(cfg, st, opts), cfg, st
}

func TestDetectMediaTypeStrictAllowlist(t *testing.T) {
	pngBytes := makeTestPNG(t, 16, 16)
	var jpgBuf bytes.Buffer
	_ = jpeg.Encode(&jpgBuf, image.NewRGBA(image.Rect(0, 0, 8, 8)), nil)

	validCases := []struct {
		name      string
		data      []byte
		wantType  string
		wantMIME  string
		wantExt   string
	}{
		{"png", pngBytes, "image", "image/png", ".png"},
		{"jpeg", jpgBuf.Bytes(), "image", "image/jpeg", ".jpg"},
		{"webp", []byte("RIFF\x24\x00\x00\x00WEBPVP8 "), "image", "image/webp", ".webp"},
		{"mp4", []byte("\x00\x00\x00\x18ftypisom\x00\x00\x02\x00"), "video", "video/mp4", ".mp4"},
		{"mov", []byte("\x00\x00\x00\x14ftypqt  \x00\x00\x02\x00"), "video", "video/quicktime", ".mov"},
		{"m4a", []byte("\x00\x00\x00\x14ftypM4A \x00\x00\x00\x00"), "audio", "audio/mp4", ".m4a"},
		{"webm", append([]byte{0x1A, 0x45, 0xDF, 0xA3}, []byte("....webm....")...), "video", "video/webm", ".webm"},
		{"wav", []byte("RIFF\x24\x00\x00\x00WAVEfmt "), "audio", "audio/wav", ".wav"},
		{"flac", []byte("fLaC\x00\x00\x00\x22"), "audio", "audio/flac", ".flac"},
		{"ogg", []byte("OggS\x00\x02\x00\x00"), "audio", "audio/ogg", ".ogg"},
		{"mp3_id3", []byte("ID3\x03\x00\x00\x00\x00\x00\x00"), "audio", "audio/mpeg", ".mp3"},
	}
	for _, tc := range validCases {
		mt, mime, ext, err := DetectMediaType(tc.data)
		if err != nil {
			t.Fatalf("%s: unexpected err: %v", tc.name, err)
		}
		if mt != tc.wantType || mime != tc.wantMIME || ext != tc.wantExt {
			t.Fatalf("%s: got (%s, %s, %s), want (%s, %s, %s)", tc.name, mt, mime, ext, tc.wantType, tc.wantMIME, tc.wantExt)
		}
	}

	rejectCases := []struct {
		name string
		data []byte
	}{
		{"html_disguised", []byte("<html><script>alert(1)</script></html>")},
		{"svg_disguised", []byte(`<svg xmlns="http://www.w3.org/2000/svg" onload="alert(1)"/>`)},
		{"zip", []byte("PK\x03\x04\x14\x00\x00\x00")},
		{"pdf", []byte("%PDF-1.7\n")},
		{"elf", []byte("\x7fELF\x02\x01\x01\x00")},
		{"plain_text", []byte("hello world not a media file")},
	}
	for _, tc := range rejectCases {
		if _, _, _, err := DetectMediaType(tc.data); !errors.Is(err, ErrUnsupportedMediaFormat) {
			t.Fatalf("%s: expected ErrUnsupportedMediaFormat, got %v", tc.name, err)
		}
	}
}

func TestChunkedUploadIdempotentOutOfOrderAndPureGoProbeThumb(t *testing.T) {
	mgr, _, _ := newTestMediaManager(t, &ManagerConfig{
		ChunkSize:      2048,
		DisableFFprobe: true, // Prove pure-Go fallback probes PNG dimensions without ffprobe.
	})

	// Generate a 640x480 PNG (> 2048 bytes so it splits across multiple chunks).
	raw := makeTestPNG(t, 640, 480)
	if len(raw) < 4096 {
		// Pad with a harmless PNG tEXt-style trailing comment? No, keep valid PNG by making it larger.
		raw = makeTestPNG(t, 900, 600)
	}
	sum := sha256.Sum256(raw)
	wantSHA := hex.EncodeToString(sum[:])

	const chunkSize int64 = 1500
	sess, err := mgr.InitUpload("portrait.png", int64(len(raw)), chunkSize)
	if err != nil {
		t.Fatal(err)
	}
	if sess.TotalChunks < 3 {
		t.Fatalf("expected >=3 chunks, got %d (len=%d)", sess.TotalChunks, len(raw))
	}

	// Send chunks out of order (last -> first) AND retry chunk 1 twice to verify idempotent WriteAt.
	order := make([]int, 0, sess.TotalChunks+1)
	for i := sess.TotalChunks - 1; i >= 0; i-- {
		order = append(order, i)
	}
	order = append(order, 1) // duplicate retry of chunk 1

	for _, idx := range order {
		off := int64(idx) * sess.ChunkSize
		end := off + sess.ChunkSize
		if end > int64(len(raw)) {
			end = int64(len(raw))
		}
		updated, werr := mgr.WriteChunk(sess.ID, idx, &off, bytes.NewReader(raw[off:end]))
		if werr != nil {
			t.Fatalf("chunk %d write failed: %v", idx, werr)
		}
		if updated.BytesReceived > int64(len(raw)) {
			t.Fatalf("duplicate chunk inflated BytesReceived: %d > %d", updated.BytesReceived, len(raw))
		}
	}

	// Wrong offset must fail cleanly.
	badOff := int64(999999)
	if _, err := mgr.WriteChunk(sess.ID, 0, &badOff, bytes.NewReader(raw[:sess.ChunkSize])); !errors.Is(err, ErrChunkMismatch) {
		t.Fatalf("expected ErrChunkMismatch on bad offset, got %v", err)
	}

	asset, err := mgr.CompleteUpload(context.Background(), sess.ID)
	if err != nil {
		t.Fatalf("complete upload failed: %v", err)
	}
	if asset.SHA256 != wantSHA {
		t.Fatalf("sha256 mismatch: got %s, want %s", asset.SHA256, wantSHA)
	}
	if asset.MediaType != "image" || asset.Bytes != int64(len(raw)) {
		t.Fatalf("unexpected asset metadata: %+v", asset)
	}
	if asset.Width <= 0 || asset.Height <= 0 {
		t.Fatalf("expected pure-Go probed dimensions, got %dx%d", asset.Width, asset.Height)
	}

	// Verify thumbnail exists and is bounded to <= 320px longest side.
	thumbPath, err := mgr.ThumbnailPath(context.Background(), asset)
	if err != nil {
		t.Fatalf("thumbnail path failed: %v", err)
	}
	tf, err := os.Open(thumbPath)
	if err != nil {
		t.Fatal(err)
	}
	defer tf.Close()
	tcfg, format, err := image.DecodeConfig(tf)
	if err != nil {
		t.Fatalf("decode thumb failed: %v", err)
	}
	if format != "jpeg" || tcfg.Width > MaxThumbDimension || tcfg.Height > MaxThumbDimension {
		t.Fatalf("unexpected thumbnail format/size: %s %dx%d", format, tcfg.Width, tcfg.Height)
	}
}

func TestSingleUploadRejectsDisguisedHTMLAndCleanupExpiredParts(t *testing.T) {
	mgr, cfg, _ := newTestMediaManager(t, &ManagerConfig{
		SessionTTL: 40 * time.Millisecond,
	})

	// Disguised evil.png containing HTML/XSS must be rejected by magic bytes.
	if _, err := mgr.SaveSingleUpload(context.Background(), "evil.png", bytes.NewReader([]byte("<html><script>alert(1)</script></html>"))); !errors.Is(err, ErrUnsupportedMediaFormat) {
		t.Fatalf("expected ErrUnsupportedMediaFormat for disguised HTML, got %v", err)
	}

	// Start an abandoned chunked upload and wait for TTL expiry, then verify CleanupExpired deletes its .part file.
	sess, err := mgr.InitUpload("abandoned.mp4", 4096, 2048)
	if err != nil {
		t.Fatal(err)
	}
	partPath := filepath.Join(cfg.TmpDir(), "upload_"+sess.ID+".part")
	if _, err := os.Stat(partPath); err != nil {
		t.Fatalf("expected part file to exist: %v", err)
	}

	time.Sleep(60 * time.Millisecond)
	removed := mgr.CleanupExpired()
	if removed < 1 {
		t.Fatalf("expected CleanupExpired to remove >=1 expired session, got %d", removed)
	}
	if _, err := os.Stat(partPath); !os.IsNotExist(err) {
		t.Fatalf("expected expired .part file to be removed, stat err=%v", err)
	}
}
