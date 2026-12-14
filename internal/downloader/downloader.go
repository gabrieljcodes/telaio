package downloader

import (
	"context"
	"crypto/rand"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/telaio/telaio/internal/catalog"
	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/engine"
	"github.com/telaio/telaio/internal/security"
	"github.com/telaio/telaio/internal/sse"
	"github.com/telaio/telaio/internal/store"
)

const (
	hfTokenSettingKey        = "hf_token"
	DefaultBaseURL           = "https://huggingface.co"
	DefaultConcurrency       = 6
	MaxConcurrency           = 8
	DefaultMinChunkSize      = int64(8 << 20)   // 8 MiB
	DefaultSafetyMarginBytes = uint64(512 << 20) // 512 MiB
	DefaultProgressThrottle  = 250 * time.Millisecond
	DefaultMockStepDelay     = 35 * time.Millisecond
)

var (
	ErrInsufficientDiskSpace = errors.New("insufficient disk space in models directory")
	ErrGatedRepoAuth         = errors.New("hugging face authentication required for gated or private repository")
	ErrInvalidDownload       = errors.New("invalid download request")
	ErrDownloadNotFound      = errors.New("download not found")
	errRangeFallback         = errors.New("server ignored Range header; falling back to single-stream")
)

var hfRepoRe = regexp.MustCompile(`^[A-Za-z0-9._-]+/[A-Za-z0-9._-]+$`)

// Config tunes multi-connection Hugging Face downloads and test hooks.
type Config struct {
	BaseURL           string
	Concurrency       int
	MinChunkSize      int64
	SafetyMarginBytes uint64
	ProgressThrottle  time.Duration
	MockStepDelay     time.Duration
	DiskFree          func(dir string) uint64
	OnComplete        func(ctx context.Context)
	HTTPClient        *http.Client
	DisableMockSim    bool // Forces real HTTP transport even if cfg.Mock is true (for tests)
}

// CustomRequest allows downloading a custom Hugging Face file into a validated $TELA_MODELS subdirectory.
type CustomRequest struct {
	CatalogID string `json:"catalog_id,omitempty"`
	BundleID  string `json:"bundle_id,omitempty"`
	HFRepo    string `json:"hf_repo,omitempty"`
	HFPath    string `json:"hf_path,omitempty"`
	RepoType  string `json:"repo_type,omitempty"` // model | dataset
	Category  string `json:"category,omitempty"`  // diffusion_models | text_encoders | vae | loras | plato_keys | model_patches | latent_upscale_models
	Filename  string `json:"filename,omitempty"`
}

// ChunkState tracks persistent byte-range progress for resume across restarts.
type ChunkState struct {
	Index int   `json:"index"`
	Start int64 `json:"start"`
	End   int64 `json:"end"`
	Done  int64 `json:"done"`
}

func (c ChunkState) Length() int64 { return c.End - c.Start + 1 }
func (c ChunkState) Complete() bool {
	return c.Done >= c.Length()
}

type queuedTask struct {
	id         string
	resolveURL string
	expectedSz uint64
	gated      bool
}

type activeHandle struct {
	cancel     context.CancelFunc
	done       chan struct{}
	removePart bool
}

// Manager orchestrates async multi-connection Hugging Face downloads with SQLite resume state,
// cross-host redirect Authorization stripping, disk preflight, and throttled SSE telemetry.
type Manager struct {
	cfg   *config.Config
	store *store.Store
	hub   *sse.Hub
	opts  Config

	client  *http.Client
	queueCh chan queuedTask

	mu        sync.Mutex
	active    map[string]*activeHandle
	cancelled map[string]bool

	workerCtx    context.Context
	workerCancel context.CancelFunc
	workerDone   chan struct{}
}

func NewManager(cfg *config.Config, st *store.Store, hub *sse.Hub, opts *Config) *Manager {
	o := Config{
		BaseURL:           strings.TrimSpace(os.Getenv("HF_ENDPOINT")),
		Concurrency:       DefaultConcurrency,
		MinChunkSize:      DefaultMinChunkSize,
		SafetyMarginBytes: DefaultSafetyMarginBytes,
		ProgressThrottle:  DefaultProgressThrottle,
		MockStepDelay:     DefaultMockStepDelay,
		DiskFree:          engine.DiskFreeBytes,
	}
	if o.BaseURL == "" {
		o.BaseURL = DefaultBaseURL
	}
	if opts != nil {
		if strings.TrimSpace(opts.BaseURL) != "" {
			o.BaseURL = strings.TrimSpace(opts.BaseURL)
		}
		if opts.Concurrency > 0 {
			o.Concurrency = opts.Concurrency
		}
		if opts.MinChunkSize > 0 {
			o.MinChunkSize = opts.MinChunkSize
		}
		if opts.SafetyMarginBytes > 0 {
			o.SafetyMarginBytes = opts.SafetyMarginBytes
		}
		if opts.ProgressThrottle > 0 {
			o.ProgressThrottle = opts.ProgressThrottle
		}
		if opts.MockStepDelay > 0 {
			o.MockStepDelay = opts.MockStepDelay
		}
		if opts.DiskFree != nil {
			o.DiskFree = opts.DiskFree
		}
		if opts.OnComplete != nil {
			o.OnComplete = opts.OnComplete
		}
		o.HTTPClient = opts.HTTPClient
		o.DisableMockSim = opts.DisableMockSim
	}
	if o.Concurrency < 1 {
		o.Concurrency = 1
	}
	if o.Concurrency > MaxConcurrency {
		o.Concurrency = MaxConcurrency
	}

	client := o.HTTPClient
	if client == nil {
		tr := http.DefaultTransport.(*http.Transport).Clone()
		tr.MaxIdleConnsPerHost = o.Concurrency + 4
		client = &http.Client{
			Transport: tr,
			Timeout:   0, // Streaming downloads use per-request contexts.
		}
	}
	client.CheckRedirect = crossHostAuthStrippingRedirect

	wctx, wcancel := context.WithCancel(context.Background())
	m := &Manager{
		cfg:          cfg,
		store:        st,
		hub:          hub,
		opts:         o,
		client:       client,
		queueCh:      make(chan queuedTask, 128),
		active:       make(map[string]*activeHandle),
		cancelled:    make(map[string]bool),
		workerCtx:    wctx,
		workerCancel: wcancel,
		workerDone:   make(chan struct{}),
	}
	go m.runWorker()
	return m
}

// crossHostAuthStrippingRedirect preserves Authorization only when staying on the exact initial host
// (e.g. huggingface.co) and strips it on cross-host redirects (S3 / XetHub / CloudFront) to prevent
// S3 400 Bad Request errors and token leakage.
func crossHostAuthStrippingRedirect(req *http.Request, via []*http.Request) error {
	if len(via) >= 10 {
		return errors.New("stopped after 10 redirects")
	}
	if len(via) > 0 {
		origHost := via[0].URL.Host
		if !strings.EqualFold(req.URL.Host, origHost) {
			req.Header.Del("Authorization")
		} else if auth := via[0].Header.Get("Authorization"); auth != "" && req.Header.Get("Authorization") == "" {
			req.Header.Set("Authorization", auth)
		}
	}
	return nil
}

// Close gracefully cancels in-flight downloads and waits for the worker goroutine to exit.
func (m *Manager) Close() {
	m.workerCancel()
	m.mu.Lock()
	for _, h := range m.active {
		h.cancel()
	}
	m.mu.Unlock()
	<-m.workerDone
}

// --- HF Token Management (Never returned in plaintext, never logged) ---

func (m *Manager) SetHFToken(ctx context.Context, token string) error {
	trimmed := strings.TrimSpace(token)
	if trimmed == "" {
		return m.ClearHFToken(ctx)
	}
	if strings.ContainsAny(trimmed, "\r\n\x00") {
		return fmt.Errorf("%w: token contains invalid control characters", ErrInvalidDownload)
	}
	raw, err := json.Marshal(trimmed)
	if err != nil {
		return err
	}
	return m.store.SetSetting(ctx, hfTokenSettingKey, string(raw))
}

func (m *Manager) ClearHFToken(ctx context.Context) error {
	return m.store.DeleteSetting(ctx, hfTokenSettingKey)
}

func (m *Manager) HasHFToken(ctx context.Context) bool {
	return m.getHFToken(ctx) != ""
}

func (m *Manager) getHFToken(ctx context.Context) string {
	if raw, err := m.store.GetSetting(ctx, hfTokenSettingKey); err == nil && raw != "" {
		var tok string
		if jerr := json.Unmarshal([]byte(raw), &tok); jerr == nil && strings.TrimSpace(tok) != "" {
			return strings.TrimSpace(tok)
		}
	}
	if tok := strings.TrimSpace(os.Getenv("HF_TOKEN")); tok != "" {
		return tok
	}
	if tok := strings.TrimSpace(os.Getenv("HUGGING_FACE_HUB_TOKEN")); tok != "" {
		return tok
	}
	return ""
}

// --- Enqueue & Control ---

// Enqueue schedules one or more downloads (by catalog_id, bundle_id, or validated custom HF coordinates)
// and returns immediately so the HTTP handler can respond 202 Accepted.
func (m *Manager) Enqueue(ctx context.Context, req CustomRequest) ([]store.Download, error) {
	if req.BundleID != "" {
		bundle, ok := catalog.LookupBundle(req.BundleID)
		if !ok {
			return nil, fmt.Errorf("%w: unknown bundle_id %q", ErrInvalidDownload, req.BundleID)
		}
		var out []store.Download
		for _, itemID := range bundle.ItemIDs {
			it, ok := catalog.LookupItem(itemID)
			if !ok {
				continue
			}
			// Skip items already installed on disk.
			targetPath, err := m.resolveTargetPath(it.Category, it.Filename)
			if err != nil {
				return nil, err
			}
			if fi, serr := os.Stat(targetPath); serr == nil && !fi.IsDir() && fi.Size() > 0 {
				continue
			}
			dl, err := m.enqueueItem(ctx, it)
			if err != nil {
				return nil, err
			}
			out = append(out, *dl)
		}
		return out, nil
	}

	if req.CatalogID != "" {
		it, ok := catalog.LookupItem(req.CatalogID)
		if !ok {
			return nil, fmt.Errorf("%w: unknown catalog_id %q", ErrInvalidDownload, req.CatalogID)
		}
		dl, err := m.enqueueItem(ctx, it)
		if err != nil {
			return nil, err
		}
		return []store.Download{*dl}, nil
	}

	// Custom HF download with strict validation against traversal.
	repo := strings.TrimSpace(req.HFRepo)
	hfPath := strings.TrimLeft(strings.TrimSpace(req.HFPath), "/")
	category := strings.TrimSpace(req.Category)
	filename := strings.TrimSpace(req.Filename)
	if filename == "" && hfPath != "" {
		filename = filepath.Base(hfPath)
	}
	if !hfRepoRe.MatchString(repo) {
		return nil, fmt.Errorf("%w: invalid hf_repo %q", ErrInvalidDownload, repo)
	}
	if hfPath == "" || strings.Contains(hfPath, "..") || strings.ContainsAny(hfPath, "\\\x00\r\n") {
		return nil, fmt.Errorf("%w: invalid hf_path %q", ErrInvalidDownload, hfPath)
	}
	if !security.ModelSubdirs[category] {
		return nil, fmt.Errorf("%w: invalid target category %q", ErrInvalidDownload, category)
	}
	if err := security.ValidateBareAssetName(filename); err != nil {
		return nil, fmt.Errorf("%w: %v", ErrInvalidDownload, err)
	}

	item := catalog.CatalogItem{
		ID:       "custom",
		Category: category,
		Filename: filename,
		HFRepo:   repo,
		HFPath:   hfPath,
		RepoType: req.RepoType,
	}
	dl, err := m.enqueueItem(ctx, item)
	if err != nil {
		return nil, err
	}
	return []store.Download{*dl}, nil
}

func (m *Manager) enqueueItem(ctx context.Context, item catalog.CatalogItem) (*store.Download, error) {
	targetPath, err := m.resolveTargetPath(item.Category, item.Filename)
	if err != nil {
		return nil, err
	}
	partPath := targetPath + ".part"

	// Check for existing active download or resumable cancelled/failed download for the same target.
	existingList, err := m.store.ListDownloads(ctx, 200)
	if err == nil {
		for _, prev := range existingList {
			if prev.TargetPath != targetPath {
				continue
			}
			if prev.Status == "queued" || prev.Status == "downloading" {
				cp := prev
				return &cp, nil
			}
			if prev.Status == "cancelled" || prev.Status == "failed" {
				if fi, serr := os.Stat(prev.PartPath); serr == nil && !fi.IsDir() {
					// Resume existing record so chunks_json & etag are reused seamlessly.
					if err := m.store.UpdateDownloadStatus(ctx, prev.ID, "queued", ""); err != nil {
						return nil, err
					}
					m.mu.Lock()
					delete(m.cancelled, prev.ID)
					m.mu.Unlock()
					updated, gerr := m.store.GetDownload(ctx, prev.ID)
					if gerr != nil {
						return nil, gerr
					}
					m.publish("download.progress", updated)
					if err := m.pushTask(queuedTask{
						id:         updated.ID,
						resolveURL: item.ResolveURL(m.opts.BaseURL),
						expectedSz: item.SizeBytes,
						gated:      item.Gated,
					}); err != nil {
						_ = m.store.UpdateDownloadStatus(ctx, updated.ID, "failed", err.Error())
						return nil, err
					}
					return updated, nil
				}
			}
			break
		}
	}

	dl := store.Download{
		ID:         newDownloadID(),
		CatalogID:  item.ID,
		HFRepo:     item.HFRepo,
		HFPath:     item.HFPath,
		TargetPath: targetPath,
		PartPath:   partPath,
		Status:     "queued",
		BytesTotal: int64(item.SizeBytes),
		ChunksJSON: "[]",
		CreatedAt:  time.Now().Unix(),
		UpdatedAt:  time.Now().Unix(),
	}
	if err := m.store.InsertDownload(ctx, dl); err != nil {
		return nil, fmt.Errorf("insert download: %w", err)
	}
	m.publish("download.progress", dl)

	if err := m.pushTask(queuedTask{
		id:         dl.ID,
		resolveURL: item.ResolveURL(m.opts.BaseURL),
		expectedSz: item.SizeBytes,
		gated:      item.Gated,
	}); err != nil {
		_ = m.store.UpdateDownloadStatus(ctx, dl.ID, "failed", err.Error())
		return nil, err
	}
	return &dl, nil
}

func (m *Manager) pushTask(t queuedTask) error {
	select {
	case m.queueCh <- t:
		return nil
	default:
		return errors.New("download queue is full")
	}
}

func (m *Manager) resolveTargetPath(category, filename string) (string, error) {
	if !security.ModelSubdirs[category] {
		return "", fmt.Errorf("%w: invalid category %q", ErrInvalidDownload, category)
	}
	if err := security.ValidateBareAssetName(filename); err != nil {
		return "", fmt.Errorf("%w: %v", ErrInvalidDownload, err)
	}
	return security.SafeJoinUnderRoot(m.cfg.ModelsDir, filepath.Join(category, filename))
}

// Cancel cleanly stops a queued or active download, optionally removing its .part file.
func (m *Manager) Cancel(ctx context.Context, id string, removePart bool) (*store.Download, error) {
	dl, err := m.store.GetDownload(ctx, id)
	if err != nil {
		if errors.Is(err, store.ErrNotFound) {
			return nil, ErrDownloadNotFound
		}
		return nil, err
	}
	if dl.Status == "completed" {
		return dl, nil
	}

	m.mu.Lock()
	m.cancelled[id] = true
	handle := m.active[id]
	if handle != nil {
		handle.removePart = removePart
		handle.cancel()
	}
	m.mu.Unlock()

	if handle != nil {
		select {
		case <-handle.done:
		case <-ctx.Done():
		case <-time.After(5 * time.Second):
		}
	}

	if removePart {
		_ = os.Remove(dl.PartPath)
		_ = m.store.UpdateDownloadProgress(context.Background(), id, 0, dl.BytesTotal, "", false, "[]")
	}
	_ = m.store.UpdateDownloadStatus(context.Background(), id, "cancelled", "")
	updated, err := m.store.GetDownload(context.Background(), id)
	if err != nil {
		return nil, err
	}
	m.publish("download.cancelled", updated)
	return updated, nil
}

// --- Worker Execution ---

func (m *Manager) runWorker() {
	defer close(m.workerDone)
	for {
		select {
		case <-m.workerCtx.Done():
			return
		case task := <-m.queueCh:
			m.executeTask(task)
		}
	}
}

func (m *Manager) executeTask(task queuedTask) {
	m.mu.Lock()
	if m.cancelled[task.id] {
		delete(m.cancelled, task.id)
		m.mu.Unlock()
		return
	}
	dlCtx, cancel := context.WithCancel(m.workerCtx)
	doneCh := make(chan struct{})
	m.active[task.id] = &activeHandle{cancel: cancel, done: doneCh}
	m.mu.Unlock()

	defer func() {
		cancel()
		close(doneCh)
		m.mu.Lock()
		delete(m.active, task.id)
		delete(m.cancelled, task.id)
		m.mu.Unlock()
	}()

	dl, err := m.store.GetDownload(m.workerCtx, task.id)
	if err != nil {
		return
	}

	_ = m.store.UpdateDownloadStatus(m.workerCtx, task.id, "downloading", "")
	dl.Status = "downloading"
	m.publish("download.progress", dl)

	var runErr error
	if m.cfg.Mock && !m.opts.DisableMockSim {
		runErr = m.runMockDownload(dlCtx, dl, task)
	} else {
		runErr = m.runHTTPDownload(dlCtx, dl, task)
	}

	if runErr != nil {
		if errors.Is(runErr, context.Canceled) || dlCtx.Err() != nil {
			// Status & optional .part removal are handled cleanly by Cancel().
			return
		}
		_ = m.store.UpdateDownloadStatus(context.Background(), task.id, "failed", runErr.Error())
		if updated, gerr := m.store.GetDownload(context.Background(), task.id); gerr == nil {
			m.publish("download.failed", updated)
		}
		return
	}

	_ = m.store.UpdateDownloadStatus(context.Background(), task.id, "completed", "")
	if updated, gerr := m.store.GetDownload(context.Background(), task.id); gerr == nil {
		m.publish("download.completed", updated)
	}
	if m.opts.OnComplete != nil {
		m.opts.OnComplete(context.Background())
	}
}

func (m *Manager) runMockDownload(ctx context.Context, dl *store.Download, task queuedTask) error {
	if task.gated && !m.HasHFToken(ctx) {
		return fmt.Errorf("%w: configure your HF token before downloading gated model %s", ErrGatedRepoAuth, dl.HFRepo)
	}
	total := dl.BytesTotal
	if total <= 0 {
		total = int64(256 << 20)
	}
	if err := m.checkDiskPreflight(uint64(total), false); err != nil {
		return err
	}

	const steps = 6
	for i := 1; i <= steps; i++ {
		select {
		case <-ctx.Done():
			return ctx.Err()
		case <-time.After(m.opts.MockStepDelay):
		}
		done := (total * int64(i)) / steps
		_ = m.store.UpdateDownloadProgress(context.Background(), dl.ID, done, total, "mock-etag", true, "[]")
		dl.BytesDownloaded = done
		dl.BytesTotal = total
		dl.AcceptRanges = true
		m.publish("download.progress", dl)
	}

	// Write a minimal valid safetensors stub atomically to TargetPath so inventory scan picks it up.
	if err := os.MkdirAll(filepath.Dir(dl.TargetPath), 0o755); err != nil {
		return err
	}
	stub, err := buildMockSafetensorsStub(dl.CatalogID)
	if err != nil {
		return err
	}
	if err := os.WriteFile(dl.PartPath, stub, 0o644); err != nil {
		return err
	}
	if err := os.Rename(dl.PartPath, dl.TargetPath); err != nil {
		return err
	}
	return nil
}

func buildMockSafetensorsStub(catalogID string) ([]byte, error) {
	hdr, err := json.Marshal(map[string]any{
		"__metadata__": map[string]string{
			"telaio_mock": "true",
			"catalog_id":  catalogID,
		},
	})
	if err != nil {
		return nil, err
	}
	buf := make([]byte, 8+len(hdr))
	binary.LittleEndian.PutUint64(buf[:8], uint64(len(hdr)))
	copy(buf[8:], hdr)
	return buf, nil
}

type remoteMeta struct {
	totalBytes   int64
	acceptRanges bool
	etag         string
}

func (m *Manager) runHTTPDownload(ctx context.Context, dl *store.Download, task queuedTask) error {
	token := m.getHFToken(ctx)
	meta, err := m.probeRemote(ctx, task.resolveURL, token)
	if err != nil {
		return err
	}

	// Check whether we can resume existing .part & persisted chunks_json cleanly.
	var prevChunks []ChunkState
	_ = json.Unmarshal([]byte(dl.ChunksJSON), &prevChunks)
	partInfo, partErr := os.Stat(dl.PartPath)
	canResume := partErr == nil && !partInfo.IsDir() &&
		meta.acceptRanges &&
		meta.totalBytes > 0 &&
		meta.etag != "" &&
		dl.ETag != "" &&
		dl.ETag == meta.etag &&
		dl.BytesTotal == meta.totalBytes &&
		partInfo.Size() == meta.totalBytes &&
		len(prevChunks) > 0

	// Preflight disk space check BEFORE touching or allocating .part.
	var requiredBytes uint64
	if canResume {
		requiredBytes = 0 // .part is already preallocated to full size
	} else if meta.totalBytes > 0 {
		requiredBytes = uint64(meta.totalBytes)
	} else if task.expectedSz > 0 {
		requiredBytes = task.expectedSz
	}
	if err := m.checkDiskPreflight(requiredBytes, canResume); err != nil {
		return err
	}

	if err := os.MkdirAll(filepath.Dir(dl.TargetPath), 0o755); err != nil {
		return fmt.Errorf("create target model dir: %w", err)
	}

	// Decide multi-connection range download vs single-stream fallback.
	useMulti := meta.acceptRanges && meta.totalBytes > 0 && (meta.totalBytes >= 2*m.opts.MinChunkSize) && m.opts.Concurrency > 1
	if useMulti {
		var chunks []ChunkState
		if canResume {
			chunks = prevChunks
		} else {
			chunks = buildChunks(meta.totalBytes, m.opts.Concurrency, m.opts.MinChunkSize)
		}
		err := m.downloadMultiRange(ctx, dl, task.resolveURL, token, meta, chunks, canResume)
		if err == nil {
			return m.commitPartFile(dl.PartPath, dl.TargetPath, meta.totalBytes)
		}
		if !errors.Is(err, errRangeFallback) {
			return err
		}
		// Server ignored Range header during transfer -> clean fallback to single-stream.
	}

	if err := m.downloadSingleStream(ctx, dl, task.resolveURL, token, meta); err != nil {
		return err
	}
	return m.commitPartFile(dl.PartPath, dl.TargetPath, meta.totalBytes)
}

func (m *Manager) checkDiskPreflight(requiredBytes uint64, resumingPreallocated bool) error {
	if resumingPreallocated || requiredBytes == 0 || m.opts.DiskFree == nil {
		return nil
	}
	free := m.opts.DiskFree(m.cfg.ModelsDir)
	if free == 0 {
		return nil
	}
	needed := requiredBytes + m.opts.SafetyMarginBytes
	if needed > free {
		return fmt.Errorf("%w: need %.2f GiB (incl. margin), only %.2f GiB free in %s",
			ErrInsufficientDiskSpace,
			float64(needed)/float64(1<<30),
			float64(free)/float64(1<<30),
			m.cfg.ModelsDir,
		)
	}
	return nil
}

func (m *Manager) probeRemote(ctx context.Context, rawURL, token string) (remoteMeta, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodHead, rawURL, nil)
	if err != nil {
		return remoteMeta{}, err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := m.client.Do(req)
	if err == nil {
		defer resp.Body.Close()
		if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
			return remoteMeta{}, fmt.Errorf("%w (HTTP %d): accept the repo license on huggingface.co and set your HF token", ErrGatedRepoAuth, resp.StatusCode)
		}
		if resp.StatusCode >= 200 && resp.StatusCode < 300 {
			meta := remoteMeta{
				totalBytes:   resp.ContentLength,
				acceptRanges: strings.Contains(strings.ToLower(resp.Header.Get("Accept-Ranges")), "bytes"),
				etag:         extractETag(resp.Header),
			}
			if meta.totalBytes > 0 && meta.acceptRanges {
				return meta, nil
			}
			// If HEAD didn't advertise Accept-Ranges or Content-Length, verify via 1-byte Range GET.
			if rmeta, ok, rerr := m.probeRangeZero(ctx, rawURL, token); rerr != nil {
				return remoteMeta{}, rerr
			} else if ok {
				if rmeta.etag == "" {
					rmeta.etag = meta.etag
				}
				return rmeta, nil
			}
			return meta, nil
		}
		if resp.StatusCode != http.StatusMethodNotAllowed && resp.StatusCode != http.StatusNotImplemented {
			return remoteMeta{}, fmt.Errorf("hugging face HEAD returned HTTP %d", resp.StatusCode)
		}
	}

	// Fallback when HEAD is unsupported.
	rmeta, ok, rerr := m.probeRangeZero(ctx, rawURL, token)
	if rerr != nil {
		return remoteMeta{}, rerr
	}
	if ok {
		return rmeta, nil
	}
	if err != nil {
		return remoteMeta{}, err
	}
	return remoteMeta{}, errors.New("unable to probe remote file metadata")
}

func (m *Manager) probeRangeZero(ctx context.Context, rawURL, token string) (remoteMeta, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return remoteMeta{}, false, err
	}
	req.Header.Set("Range", "bytes=0-0")
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}
	resp, err := m.client.Do(req)
	if err != nil {
		return remoteMeta{}, false, err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return remoteMeta{}, false, fmt.Errorf("%w (HTTP %d): accept the repo license on huggingface.co and set your HF token", ErrGatedRepoAuth, resp.StatusCode)
	}
	if resp.StatusCode == http.StatusPartialContent {
		total := parseContentRangeTotal(resp.Header.Get("Content-Range"))
		return remoteMeta{
			totalBytes:   total,
			acceptRanges: total > 0,
			etag:         extractETag(resp.Header),
		}, true, nil
	}
	if resp.StatusCode == http.StatusOK {
		return remoteMeta{
			totalBytes:   resp.ContentLength,
			acceptRanges: false,
			etag:         extractETag(resp.Header),
		}, true, nil
	}
	return remoteMeta{}, false, fmt.Errorf("hugging face probe returned HTTP %d", resp.StatusCode)
}

func (m *Manager) downloadMultiRange(ctx context.Context, dl *store.Download, rawURL, token string, meta remoteMeta, chunks []ChunkState, resuming bool) error {
	flags := os.O_CREATE | os.O_RDWR
	if !resuming {
		flags |= os.O_TRUNC
	}
	partFile, err := os.OpenFile(dl.PartPath, flags, 0o644)
	if err != nil {
		return fmt.Errorf("open part file: %w", err)
	}
	if !resuming {
		if err := partFile.Truncate(meta.totalBytes); err != nil {
			_ = partFile.Close()
			return fmt.Errorf("preallocate part file: %w", err)
		}
	}

	var (
		mu             sync.Mutex
		lastEmit       time.Time
		lastEmitPct    int = -1
		totalCompleted int64
	)
	for _, c := range chunks {
		totalCompleted += c.Done
	}

	persistAndEmit := func(force bool) {
		mu.Lock()
		now := time.Now()
		pct := 0
		if meta.totalBytes > 0 {
			pct = int((totalCompleted * 100) / meta.totalBytes)
		}
		if !force && now.Sub(lastEmit) < m.opts.ProgressThrottle && pct == lastEmitPct {
			mu.Unlock()
			return
		}
		lastEmit = now
		lastEmitPct = pct
		doneCopy := totalCompleted
		chunksRaw, _ := json.Marshal(chunks)
		mu.Unlock()

		_ = m.store.UpdateDownloadProgress(context.Background(), dl.ID, doneCopy, meta.totalBytes, meta.etag, true, string(chunksRaw))
		snap := *dl
		snap.Status = "downloading"
		snap.BytesTotal = meta.totalBytes
		snap.BytesDownloaded = doneCopy
		snap.ETag = meta.etag
		snap.AcceptRanges = true
		snap.ChunksJSON = string(chunksRaw)
		m.publish("download.progress", snap)
	}

	persistAndEmit(true)

	subCtx, subCancel := context.WithCancel(ctx)
	defer subCancel()

	var (
		wg       sync.WaitGroup
		errMu    sync.Mutex
		firstErr error
	)
	recordErr := func(e error) {
		errMu.Lock()
		if firstErr == nil {
			firstErr = e
			subCancel()
		}
		errMu.Unlock()
	}

	sem := make(chan struct{}, m.opts.Concurrency)
	for idx := range chunks {
		if chunks[idx].Complete() {
			continue
		}
		wg.Add(1)
		go func(chunkIdx int) {
			defer wg.Done()
			select {
			case sem <- struct{}{}:
				defer func() { <-sem }()
			case <-subCtx.Done():
				return
			}

			mu.Lock()
			c := chunks[chunkIdx]
			mu.Unlock()

			rangeStart := c.Start + c.Done
			rangeEnd := c.End
			if rangeStart > rangeEnd {
				return
			}

			req, rerr := http.NewRequestWithContext(subCtx, http.MethodGet, rawURL, nil)
			if rerr != nil {
				recordErr(rerr)
				return
			}
			req.Header.Set("Range", fmt.Sprintf("bytes=%d-%d", rangeStart, rangeEnd))
			if token != "" {
				req.Header.Set("Authorization", "Bearer "+token)
			}

			resp, rerr := m.client.Do(req)
			if rerr != nil {
				recordErr(rerr)
				return
			}
			defer resp.Body.Close()

			if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
				recordErr(fmt.Errorf("%w (HTTP %d)", ErrGatedRepoAuth, resp.StatusCode))
				return
			}
			if resp.StatusCode == http.StatusOK {
				recordErr(errRangeFallback)
				return
			}
			if resp.StatusCode != http.StatusPartialContent {
				recordErr(fmt.Errorf("chunk %d HTTP %d", chunkIdx, resp.StatusCode))
				return
			}

			buf := make([]byte, 64*1024)
			writePos := rangeStart
			for {
				n, readErr := resp.Body.Read(buf)
				if n > 0 {
					remaining := rangeEnd - writePos + 1
					if int64(n) > remaining {
						n = int(remaining)
					}
					if _, werr := partFile.WriteAt(buf[:n], writePos); werr != nil {
						recordErr(fmt.Errorf("write chunk %d at %d: %w", chunkIdx, writePos, werr))
						return
					}
					writePos += int64(n)
					mu.Lock()
					chunks[chunkIdx].Done += int64(n)
					totalCompleted += int64(n)
					mu.Unlock()
					persistAndEmit(false)
				}
				if readErr != nil {
					if errors.Is(readErr, io.EOF) {
						break
					}
					recordErr(readErr)
					return
				}
				if writePos > rangeEnd {
					break
				}
			}

			mu.Lock()
			doneNow := chunks[chunkIdx].Complete()
			mu.Unlock()
			if !doneNow {
				recordErr(fmt.Errorf("chunk %d ended early before byte %d", chunkIdx, rangeEnd))
			}
		}(idx)
	}

	wg.Wait()
	persistAndEmit(true)

	syncErr := partFile.Sync()
	closeErr := partFile.Close()
	if firstErr != nil {
		return firstErr
	}
	if ctx.Err() != nil {
		return ctx.Err()
	}
	if syncErr != nil {
		return syncErr
	}
	return closeErr
}

func (m *Manager) downloadSingleStream(ctx context.Context, dl *store.Download, rawURL, token string, meta remoteMeta) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, rawURL, nil)
	if err != nil {
		return err
	}
	if token != "" {
		req.Header.Set("Authorization", "Bearer "+token)
	}

	resp, err := m.client.Do(req)
	if err != nil {
		return err
	}
	defer resp.Body.Close()

	if resp.StatusCode == http.StatusUnauthorized || resp.StatusCode == http.StatusForbidden {
		return fmt.Errorf("%w (HTTP %d)", ErrGatedRepoAuth, resp.StatusCode)
	}
	if resp.StatusCode < 200 || resp.StatusCode >= 300 {
		return fmt.Errorf("download HTTP %d", resp.StatusCode)
	}
	total := meta.totalBytes
	if total <= 0 && resp.ContentLength > 0 {
		total = resp.ContentLength
	}
	etag := meta.etag
	if etag == "" {
		etag = extractETag(resp.Header)
	}

	partFile, err := os.OpenFile(dl.PartPath, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return fmt.Errorf("open single-stream part file: %w", err)
	}

	buf := make([]byte, 64*1024)
	var written int64
	var lastEmit time.Time
	lastPct := -1

	emit := func(force bool) {
		now := time.Now()
		pct := 0
		if total > 0 {
			pct = int((written * 100) / total)
		}
		if !force && now.Sub(lastEmit) < m.opts.ProgressThrottle && pct == lastPct {
			return
		}
		lastEmit = now
		lastPct = pct
		_ = m.store.UpdateDownloadProgress(context.Background(), dl.ID, written, total, etag, false, "[]")
		snap := *dl
		snap.Status = "downloading"
		snap.BytesTotal = total
		snap.BytesDownloaded = written
		snap.ETag = etag
		snap.AcceptRanges = false
		m.publish("download.progress", snap)
	}

	emit(true)
	for {
		n, rerr := resp.Body.Read(buf)
		if n > 0 {
			if _, werr := partFile.Write(buf[:n]); werr != nil {
				_ = partFile.Close()
				return werr
			}
			written += int64(n)
			emit(false)
		}
		if rerr != nil {
			if errors.Is(rerr, io.EOF) {
				break
			}
			_ = partFile.Close()
			return rerr
		}
	}

	emit(true)
	if err := partFile.Sync(); err != nil {
		_ = partFile.Close()
		return err
	}
	return partFile.Close()
}

func (m *Manager) commitPartFile(partPath, targetPath string, expectedTotal int64) error {
	fi, err := os.Stat(partPath)
	if err != nil {
		return fmt.Errorf("stat completed part file: %w", err)
	}
	if expectedTotal > 0 && fi.Size() != expectedTotal {
		return fmt.Errorf("completed file size %d != expected %d", fi.Size(), expectedTotal)
	}
	if err := os.MkdirAll(filepath.Dir(targetPath), 0o755); err != nil {
		return err
	}
	if err := os.Rename(partPath, targetPath); err != nil {
		return fmt.Errorf("atomic rename part to target: %w", err)
	}
	return nil
}

func (m *Manager) publish(eventType string, payload any) {
	if m.hub != nil {
		m.hub.Publish(eventType, payload)
	}
}

func buildChunks(totalBytes int64, concurrency int, minChunkSize int64) []ChunkState {
	n := concurrency
	if minChunkSize > 0 {
		maxN := int(totalBytes / minChunkSize)
		if maxN < 1 {
			maxN = 1
		}
		if n > maxN {
			n = maxN
		}
	}
	if n < 1 {
		n = 1
	}
	chunkLen := (totalBytes + int64(n) - 1) / int64(n)
	chunks := make([]ChunkState, 0, n)
	for i := 0; i < n; i++ {
		start := int64(i) * chunkLen
		if start >= totalBytes {
			break
		}
		end := start + chunkLen - 1
		if end >= totalBytes {
			end = totalBytes - 1
		}
		chunks = append(chunks, ChunkState{
			Index: i,
			Start: start,
			End:   end,
			Done:  0,
		})
	}
	return chunks
}

func extractETag(h http.Header) string {
	if v := strings.TrimSpace(h.Get("X-Linked-Etag")); v != "" {
		return v
	}
	return strings.TrimSpace(h.Get("ETag"))
}

func parseContentRangeTotal(raw string) int64 {
	// Format: "bytes 0-0/123456"
	raw = strings.TrimSpace(raw)
	slash := strings.LastIndexByte(raw, '/')
	if slash < 0 || slash+1 >= len(raw) {
		return 0
	}
	n, err := strconv.ParseInt(strings.TrimSpace(raw[slash+1:]), 10, 64)
	if err != nil || n < 0 {
		return 0
	}
	return n
}

func newDownloadID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("dl_%d_%s", time.Now().UnixMilli(), hex.EncodeToString(b))
}
