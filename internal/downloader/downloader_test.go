package downloader

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/sse"
	"github.com/telaio/telaio/internal/store"
)

func makeDeterministicPayload(size int) ([]byte, string) {
	buf := make([]byte, size)
	var s uint32 = 0x9E3779B9
	for i := range buf {
		s = s*1664525 + 1013904223
		buf[i] = byte(s >> 24)
	}
	sum := sha256.Sum256(buf)
	return buf, hex.EncodeToString(sum[:])
}

func newTestDownloadEnv(t *testing.T, opts *Config) (*Manager, *config.Config, *store.Store) {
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
	hub := sse.NewHub()
	mgr := NewManager(cfg, st, hub, opts)
	t.Cleanup(mgr.Close)
	return mgr, cfg, st
}

func waitDownloadTerminal(t *testing.T, st *store.Store, id string, timeout time.Duration) *store.Download {
	t.Helper()
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		dl, err := st.GetDownload(context.Background(), id)
		if err == nil && (dl.Status == "completed" || dl.Status == "failed" || dl.Status == "cancelled") {
			return dl
		}
		time.Sleep(15 * time.Millisecond)
	}
	dl, _ := st.GetDownload(context.Background(), id)
	t.Fatalf("timed out waiting for download %s; last state=%+v", id, dl)
	return nil
}

func TestCrossHostRedirectStripsAuthMultiConnectionAndRemapsSubfolder(t *testing.T) {
	payload, wantSHA := makeDeterministicPayload(256 * 1024) // 256 KiB across 4 chunks of 64 KiB
	var (
		s3RangeHits  atomic.Int32
		s3AuthErrors atomic.Int32
		hfAuthHits   atomic.Int32
	)

	// Simulated S3/XetHub storage server on a DIFFERENT port (different host): rejects Authorization with 400!
	s3Server := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "" {
			s3AuthErrors.Add(1)
			http.Error(w, "Only one auth mechanism allowed (presigned URL + Authorization header)", http.StatusBadRequest)
			return
		}
		w.Header().Set("ETag", `"etag-v1"`)
		w.Header().Set("Accept-Ranges", "bytes")
		if r.Header.Get("Range") != "" {
			s3RangeHits.Add(1)
		}
		http.ServeContent(w, r, "minimax-h3-ref2va-int4.safetensors", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer s3Server.Close()

	// Simulated Hugging Face Hub server: requires Bearer token and 302-redirects to presigned S3 URL.
	hfServer := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Header.Get("Authorization") != "Bearer hf_test_secret_token" {
			http.Error(w, "Unauthorized gated repo", http.StatusUnauthorized)
			return
		}
		hfAuthHits.Add(1)
		w.Header().Set("X-Linked-Etag", `"etag-v1"`)
		http.Redirect(w, r, s3Server.URL+"/presigned/blob?sig=abc", http.StatusFound)
	}))
	defer hfServer.Close()

	mgr, cfg, st := newTestDownloadEnv(t, &Config{
		BaseURL:           hfServer.URL,
		Concurrency:       4,
		MinChunkSize:      32 * 1024,
		SafetyMarginBytes: 1024,
		ProgressThrottle:  10 * time.Millisecond,
		DiskFree:          func(string) uint64 { return 10 << 30 },
	})

	if err := mgr.SetHFToken(context.Background(), "hf_test_secret_token"); err != nil {
		t.Fatal(err)
	}
	if !mgr.HasHFToken(context.Background()) {
		t.Fatal("expected HasHFToken true")
	}

	// Catalog item dit_ref2va_int4 lives under dit/ on HF -> must remap to diffusion_models/.
	dls, err := mgr.Enqueue(context.Background(), CustomRequest{CatalogID: "dit_ref2va_int4"})
	if err != nil {
		t.Fatal(err)
	}
	if len(dls) != 1 {
		t.Fatalf("expected 1 download, got %d", len(dls))
	}

	done := waitDownloadTerminal(t, st, dls[0].ID, 5*time.Second)
	if done.Status != "completed" {
		t.Fatalf("expected completed download, got status=%s err=%s", done.Status, done.ErrorMsg)
	}
	if s3AuthErrors.Load() != 0 {
		t.Fatalf("Authorization header leaked across cross-host redirect (%d times)", s3AuthErrors.Load())
	}
	if hfAuthHits.Load() == 0 || s3RangeHits.Load() < 4 {
		t.Fatalf("expected HF auth hits (>0, got %d) and >=4 parallel Range hits (got %d)", hfAuthHits.Load(), s3RangeHits.Load())
	}

	// Verify subfolder remapping: diffusion_models/minimax-h3-ref2va-int4.safetensors (NOT dit/).
	wantTarget := filepath.Join(cfg.ModelsDir, "diffusion_models", "minimax-h3-ref2va-int4.safetensors")
	if done.TargetPath != wantTarget {
		t.Fatalf("target path mismatch: got %s, want %s", done.TargetPath, wantTarget)
	}
	gotBytes, err := os.ReadFile(wantTarget)
	if err != nil {
		t.Fatalf("read downloaded target: %v", err)
	}
	gotSum := sha256.Sum256(gotBytes)
	if hex.EncodeToString(gotSum[:]) != wantSHA {
		t.Fatalf("SHA-256 mismatch on multi-connection download")
	}
	if _, err := os.Stat(done.PartPath); !os.IsNotExist(err) {
		t.Fatalf("expected .part file removed after atomic rename")
	}
}

func TestDownloadCancelPreservesPartResumesAndRestartsOnETagChange(t *testing.T) {
	payload, wantSHA := makeDeterministicPayload(192 * 1024) // 3 chunks of 64 KiB

	var (
		mu          sync.Mutex
		currentETag = `"etag-resume-1"`
		blockChunk2 = true
		chunk2Ready = make(chan struct{})
		rangeStarts []int64
	)

	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		etag := currentETag
		block := blockChunk2
		mu.Unlock()

		w.Header().Set("ETag", etag)
		w.Header().Set("Accept-Ranges", "bytes")
		rng := r.Header.Get("Range")
		if r.Method == http.MethodGet && strings.HasPrefix(rng, "bytes=") {
			var start, end int64
			_, _ = fmt.Sscanf(rng, "bytes=%d-%d", &start, &end)
			mu.Lock()
			rangeStarts = append(rangeStarts, start)
			mu.Unlock()

			// Stall chunk 2 on first run so chunk 0 & 1 complete, then test cancels cleanly.
			if block && start >= 128*1024 {
				select {
				case <-chunk2Ready:
				default:
					close(chunk2Ready)
				}
				<-r.Context().Done()
				return
			}
		}
		http.ServeContent(w, r, "ostris_h3_image_vae_fp16.safetensors", time.Unix(1700000000, 0), bytes.NewReader(payload))
	}))
	defer srv.Close()

	mgr, _, st := newTestDownloadEnv(t, &Config{
		BaseURL:           srv.URL,
		Concurrency:       3,
		MinChunkSize:      64 * 1024,
		SafetyMarginBytes: 1024,
		ProgressThrottle:  5 * time.Millisecond,
		DiskFree:          func(string) uint64 { return 10 << 30 },
	})

	// 1. Start download, wait until chunk 2 stalls while chunk 0 & 1 finish, then cancel preserving .part.
	dls, err := mgr.Enqueue(context.Background(), CustomRequest{CatalogID: "image_vae_2d"})
	if err != nil {
		t.Fatal(err)
	}
	dlID := dls[0].ID

	select {
	case <-chunk2Ready:
	case <-time.After(3 * time.Second):
		t.Fatal("timed out waiting for chunk 2 request")
	}
	// Allow chunks 0 & 1 to flush writes.
	time.Sleep(80 * time.Millisecond)

	cancelled, err := mgr.Cancel(context.Background(), dlID, false)
	if err != nil {
		t.Fatal(err)
	}
	if cancelled.Status != "cancelled" {
		t.Fatalf("expected cancelled status, got %s", cancelled.Status)
	}
	if _, err := os.Stat(cancelled.PartPath); err != nil {
		t.Fatalf("expected .part preserved on cancel(removePart=false): %v", err)
	}
	var savedChunks []ChunkState
	_ = json.Unmarshal([]byte(cancelled.ChunksJSON), &savedChunks)
	completedCount := 0
	for _, c := range savedChunks {
		if c.Complete() {
			completedCount++
		}
	}
	if completedCount == 0 {
		t.Fatalf("expected >=1 completed chunk persisted before cancel, got %+v", savedChunks)
	}

	// 2. Resume with SAME ETag: completed chunks must NOT be re-requested!
	mu.Lock()
	blockChunk2 = false
	rangeStarts = nil
	mu.Unlock()

	resumed, err := mgr.Enqueue(context.Background(), CustomRequest{CatalogID: "image_vae_2d"})
	if err != nil {
		t.Fatal(err)
	}
	if resumed[0].ID != dlID {
		t.Fatalf("expected resume to reuse download ID %s, got %s", dlID, resumed[0].ID)
	}
	done := waitDownloadTerminal(t, st, dlID, 5*time.Second)
	if done.Status != "completed" {
		t.Fatalf("resumed download failed: %+v", done)
	}
	mu.Lock()
	resumedStarts := append([]int64(nil), rangeStarts...)
	mu.Unlock()
	if len(resumedStarts) >= 3 {
		t.Fatalf("expected resume to skip already-completed chunks, but requested %d ranges: %v", len(resumedStarts), resumedStarts)
	}
	got, err := os.ReadFile(done.TargetPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(got)
	if hex.EncodeToString(sum[:]) != wantSHA {
		t.Fatal("resumed file SHA-256 mismatch")
	}

	// 3. Verify ETag change discards stale .part and restarts cleanly from byte 0.
	_ = os.Remove(done.TargetPath)
	stalePart := done.PartPath
	_ = os.WriteFile(stalePart, make([]byte, len(payload)), 0o644)
	_ = st.UpdateDownloadStatus(context.Background(), dlID, "cancelled", "")
	_ = st.UpdateDownloadProgress(context.Background(), dlID, int64(len(payload)/2), int64(len(payload)), `"etag-old-stale"`, true, `[{"index":0,"start":0,"end":65535,"done":65536}]`)

	mu.Lock()
	currentETag = `"etag-new-v2"`
	rangeStarts = nil
	mu.Unlock()

	restarted, err := mgr.Enqueue(context.Background(), CustomRequest{CatalogID: "image_vae_2d"})
	if err != nil {
		t.Fatal(err)
	}
	done2 := waitDownloadTerminal(t, st, restarted[0].ID, 5*time.Second)
	if done2.Status != "completed" || done2.ETag != `"etag-new-v2"` {
		t.Fatalf("expected clean restart on ETag mismatch, got %+v", done2)
	}
	mu.Lock()
	restartedStarts := append([]int64(nil), rangeStarts...)
	mu.Unlock()
	if len(restartedStarts) < 3 {
		t.Fatalf("expected all 3 chunks re-fetched after ETag change, got ranges: %v", restartedStarts)
	}
}

func TestSingleStreamFallbackAndDiskPreflight(t *testing.T) {
	payload, wantSHA := makeDeterministicPayload(96 * 1024)

	// Server does NOT support Accept-Ranges and always returns 200 OK.
	noRangeSrv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Length", fmt.Sprintf("%d", len(payload)))
		if r.Method == http.MethodHead {
			w.WriteHeader(http.StatusOK)
			return
		}
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(payload)
	}))
	defer noRangeSrv.Close()

	// 1. Single-stream fallback succeeds with exact SHA-256.
	mgr, _, st := newTestDownloadEnv(t, &Config{
		BaseURL:           noRangeSrv.URL,
		Concurrency:       4,
		MinChunkSize:      16 * 1024,
		SafetyMarginBytes: 1024,
		DiskFree:          func(string) uint64 { return 10 << 30 },
	})
	dls, err := mgr.Enqueue(context.Background(), CustomRequest{CatalogID: "relayvsr_x2_vae"})
	if err != nil {
		t.Fatal(err)
	}
	done := waitDownloadTerminal(t, st, dls[0].ID, 5*time.Second)
	if done.Status != "completed" || done.AcceptRanges {
		t.Fatalf("expected single-stream completion with accept_ranges=false, got %+v", done)
	}
	got, err := os.ReadFile(done.TargetPath)
	if err != nil {
		t.Fatal(err)
	}
	sum := sha256.Sum256(got)
	if hex.EncodeToString(sum[:]) != wantSHA {
		t.Fatal("single-stream SHA-256 mismatch")
	}

	// 2. Disk preflight rejects when free bytes < total + safety margin BEFORE creating .part.
	mgrLowDisk, _, stLow := newTestDownloadEnv(t, &Config{
		BaseURL:           noRangeSrv.URL,
		Concurrency:       4,
		MinChunkSize:      16 * 1024,
		SafetyMarginBytes: 64 * 1024,
		DiskFree:          func(string) uint64 { return 32 * 1024 }, // smaller than payload + margin
	})
	dls2, err := mgrLowDisk.Enqueue(context.Background(), CustomRequest{CatalogID: "relayvsr_x2_vae"})
	if err != nil {
		t.Fatal(err)
	}
	failed := waitDownloadTerminal(t, stLow, dls2[0].ID, 5*time.Second)
	if failed.Status != "failed" || !strings.Contains(failed.ErrorMsg, "insufficient disk space") {
		t.Fatalf("expected disk preflight failure, got %+v", failed)
	}
	if _, err := os.Stat(failed.PartPath); !os.IsNotExist(err) {
		t.Fatalf("expected .part NOT created when disk preflight fails")
	}
}
