package media

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"sync"
	"time"

	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/security"
	"github.com/telaio/telaio/internal/store"
)

const (
	DefaultChunkSize       int64 = 8 << 20  // 8 MiB (Cloudflare Tunnel safe)
	DefaultMaxChunkSize    int64 = 32 << 20 // 32 MiB ceiling per chunk
	DefaultMinChunkSize    int64 = 1024     // 1 KiB floor (supports small test chunks)
	DefaultMaxUploadBytes  int64 = 2 << 30  // 2 GiB
	DefaultSingleShotLimit int64 = 32 << 20 // 32 MiB direct upload limit
	DefaultSessionTTL            = 2 * time.Hour
)

var (
	ErrUploadNotFound   = errors.New("upload session not found or expired")
	ErrUploadTooLarge   = errors.New("upload exceeds maximum allowed size")
	ErrInvalidUpload    = errors.New("invalid upload parameters")
	ErrChunkMismatch    = errors.New("chunk index, offset, or byte length mismatch")
	ErrIncompleteUpload = errors.New("upload is missing one or more chunks")
)

// ManagerConfig tunes chunked upload limits, TTL, and probing behavior.
type ManagerConfig struct {
	ChunkSize       int64
	MaxUploadBytes  int64
	SingleShotLimit int64
	SessionTTL      time.Duration
	DisableFFprobe  bool
}

// UploadSession is the public status view of an active chunked upload session.
type UploadSession struct {
	ID             string `json:"id"`
	OrigName       string `json:"orig_name"`
	TotalBytes     int64  `json:"total_bytes"`
	ChunkSize      int64  `json:"chunk_size"`
	TotalChunks    int    `json:"total_chunks"`
	ReceivedChunks []int  `json:"received_chunks"`
	BytesReceived  int64  `json:"bytes_received"`
	ExpiresAt      int64  `json:"expires_at"`
}

type uploadSessionState struct {
	id          string
	origName    string
	totalBytes  int64
	chunkSize   int64
	totalChunks int
	partPath    string
	received    map[int]int64
	expiresAt   time.Time
}

func (s *uploadSessionState) snapshot() *UploadSession {
	indices := make([]int, 0, len(s.received))
	var bytesRec int64
	for idx, n := range s.received {
		indices = append(indices, idx)
		bytesRec += n
	}
	sort.Ints(indices)
	return &UploadSession{
		ID:             s.id,
		OrigName:       s.origName,
		TotalBytes:     s.totalBytes,
		ChunkSize:      s.chunkSize,
		TotalChunks:    s.totalChunks,
		ReceivedChunks: indices,
		BytesReceived:  bytesRec,
		ExpiresAt:      s.expiresAt.Unix(),
	}
}

// Manager coordinates single-shot and idempotent 8 MiB chunked media uploads,
// magic-byte validation, probing, thumbnails, and TTL cleanup.
type Manager struct {
	cfg   *config.Config
	store *store.Store
	opts  ManagerConfig

	mu       sync.Mutex
	sessions map[string]*uploadSessionState
}

func NewManager(cfg *config.Config, st *store.Store, opts *ManagerConfig) *Manager {
	o := ManagerConfig{
		ChunkSize:       DefaultChunkSize,
		MaxUploadBytes:  DefaultMaxUploadBytes,
		SingleShotLimit: DefaultSingleShotLimit,
		SessionTTL:      DefaultSessionTTL,
	}
	if opts != nil {
		if opts.ChunkSize > 0 {
			o.ChunkSize = opts.ChunkSize
		}
		if opts.MaxUploadBytes > 0 {
			o.MaxUploadBytes = opts.MaxUploadBytes
		}
		if opts.SingleShotLimit > 0 {
			o.SingleShotLimit = opts.SingleShotLimit
		}
		if opts.SessionTTL > 0 {
			o.SessionTTL = opts.SessionTTL
		}
		o.DisableFFprobe = opts.DisableFFprobe
	}
	return &Manager{
		cfg:      cfg,
		store:    st,
		opts:     o,
		sessions: make(map[string]*uploadSessionState),
	}
}

func (m *Manager) ChunkSize() int64       { return m.opts.ChunkSize }
func (m *Manager) MaxUploadBytes() int64  { return m.opts.MaxUploadBytes }
func (m *Manager) SingleShotLimit() int64 { return m.opts.SingleShotLimit }

// InitUpload creates a new chunked upload session and pre-sizes its .part file.
func (m *Manager) InitUpload(origName string, totalBytes, chunkSize int64) (*UploadSession, error) {
	if totalBytes <= 0 {
		return nil, fmt.Errorf("%w: total_bytes must be positive", ErrInvalidUpload)
	}
	if totalBytes > m.opts.MaxUploadBytes {
		return nil, fmt.Errorf("%w: %d exceeds limit %d", ErrUploadTooLarge, totalBytes, m.opts.MaxUploadBytes)
	}
	if chunkSize <= 0 {
		chunkSize = m.opts.ChunkSize
	}
	if chunkSize < DefaultMinChunkSize {
		chunkSize = DefaultMinChunkSize
	}
	if chunkSize > DefaultMaxChunkSize {
		chunkSize = DefaultMaxChunkSize
	}
	if chunkSize > totalBytes {
		chunkSize = totalBytes
	}

	if err := os.MkdirAll(m.cfg.TmpDir(), 0o755); err != nil {
		return nil, fmt.Errorf("create tmp dir: %w", err)
	}

	id := newUploadID()
	partPath := filepath.Join(m.cfg.TmpDir(), "upload_"+id+".part")
	f, err := os.OpenFile(partPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, fmt.Errorf("create upload part file: %w", err)
	}
	if err := f.Truncate(totalBytes); err != nil {
		_ = f.Close()
		_ = os.Remove(partPath)
		return nil, fmt.Errorf("preallocate upload part file: %w", err)
	}
	if err := f.Close(); err != nil {
		_ = os.Remove(partPath)
		return nil, err
	}

	totalChunks := int((totalBytes + chunkSize - 1) / chunkSize)
	st := &uploadSessionState{
		id:          id,
		origName:    sanitizeOrigName(origName),
		totalBytes:  totalBytes,
		chunkSize:   chunkSize,
		totalChunks: totalChunks,
		partPath:    partPath,
		received:    make(map[int]int64, totalChunks),
		expiresAt:   time.Now().Add(m.opts.SessionTTL),
	}

	m.mu.Lock()
	m.sessions[id] = st
	snap := st.snapshot()
	m.mu.Unlock()
	return snap, nil
}

// WriteChunk writes a single chunk idempotently at its deterministic byte offset via WriteAt.
// Duplicate retries or out-of-order arrivals overwrite the exact chunk slice without corrupting the file.
func (m *Manager) WriteChunk(uploadID string, chunkIndex int, providedOffset *int64, body io.Reader) (*UploadSession, error) {
	m.mu.Lock()
	st, ok := m.sessions[uploadID]
	if !ok {
		m.mu.Unlock()
		return nil, ErrUploadNotFound
	}
	if time.Now().After(st.expiresAt) {
		delete(m.sessions, uploadID)
		partPath := st.partPath
		m.mu.Unlock()
		_ = os.Remove(partPath)
		return nil, ErrUploadNotFound
	}
	if chunkIndex < 0 || chunkIndex >= st.totalChunks {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: chunk_index %d out of range [0, %d)", ErrChunkMismatch, chunkIndex, st.totalChunks)
	}
	expectedOffset := int64(chunkIndex) * st.chunkSize
	expectedLen := st.chunkSize
	if remaining := st.totalBytes - expectedOffset; remaining < expectedLen {
		expectedLen = remaining
	}
	if providedOffset != nil && *providedOffset != expectedOffset {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: offset %d does not match expected %d", ErrChunkMismatch, *providedOffset, expectedOffset)
	}
	partPath := st.partPath
	m.mu.Unlock()

	buf, err := io.ReadAll(io.LimitReader(body, expectedLen+1))
	if err != nil {
		return nil, fmt.Errorf("read chunk body: %w", err)
	}
	if int64(len(buf)) != expectedLen {
		return nil, fmt.Errorf("%w: got %d bytes, expected %d", ErrChunkMismatch, len(buf), expectedLen)
	}

	f, err := os.OpenFile(partPath, os.O_RDWR, 0o600)
	if err != nil {
		return nil, fmt.Errorf("open upload part file: %w", err)
	}
	n, werr := f.WriteAt(buf, expectedOffset)
	cerr := f.Close()
	if werr != nil {
		return nil, fmt.Errorf("write chunk at offset %d: %w", expectedOffset, werr)
	}
	if int64(n) != expectedLen {
		return nil, fmt.Errorf("short chunk write: %d != %d", n, expectedLen)
	}
	if cerr != nil {
		return nil, cerr
	}

	m.mu.Lock()
	defer m.mu.Unlock()
	cur, ok := m.sessions[uploadID]
	if !ok {
		return nil, ErrUploadNotFound
	}
	cur.received[chunkIndex] = expectedLen
	cur.expiresAt = time.Now().Add(m.opts.SessionTTL)
	return cur.snapshot(), nil
}

// CompleteUpload verifies all chunks are present, validates magic bytes, hashes SHA-256,
// atomically moves the file into uploads/, probes metadata, generates a thumbnail, and inserts SQLite.
func (m *Manager) CompleteUpload(ctx context.Context, uploadID string) (*store.MediaAsset, error) {
	m.mu.Lock()
	st, ok := m.sessions[uploadID]
	if !ok {
		m.mu.Unlock()
		return nil, ErrUploadNotFound
	}
	if time.Now().After(st.expiresAt) {
		delete(m.sessions, uploadID)
		partPath := st.partPath
		m.mu.Unlock()
		_ = os.Remove(partPath)
		return nil, ErrUploadNotFound
	}
	if len(st.received) < st.totalChunks {
		m.mu.Unlock()
		return nil, fmt.Errorf("%w: received %d/%d chunks", ErrIncompleteUpload, len(st.received), st.totalChunks)
	}
	// Claim ownership of the session so concurrent Complete calls cannot double-finalize.
	delete(m.sessions, uploadID)
	m.mu.Unlock()

	cleanupPart := true
	defer func() {
		if cleanupPart {
			_ = os.Remove(st.partPath)
		}
	}()

	mediaType, _, ext, err := DetectFile(st.partPath)
	if err != nil {
		return nil, err
	}

	digest, sizeBytes, err := hashAndSizeFile(st.partPath)
	if err != nil {
		return nil, fmt.Errorf("hash uploaded file: %w", err)
	}
	if sizeBytes != st.totalBytes {
		return nil, fmt.Errorf("%w: final size %d != expected %d", ErrChunkMismatch, sizeBytes, st.totalBytes)
	}

	asset, err := m.finalizeUploadedPart(ctx, st.partPath, st.origName, mediaType, ext, digest, sizeBytes)
	if err != nil {
		return nil, err
	}
	cleanupPart = false
	return asset, nil
}

// AbortUpload cancels an active upload session and deletes its temporary .part file.
func (m *Manager) AbortUpload(uploadID string) error {
	m.mu.Lock()
	st, ok := m.sessions[uploadID]
	if ok {
		delete(m.sessions, uploadID)
	}
	m.mu.Unlock()
	if !ok {
		return ErrUploadNotFound
	}
	_ = os.Remove(st.partPath)
	return nil
}

// SaveSingleUpload handles direct uploads (< SingleShotLimit) with identical magic-byte validation,
// atomic persistence, probing, thumbnail generation, and SQLite registration.
func (m *Manager) SaveSingleUpload(ctx context.Context, origName string, body io.Reader) (*store.MediaAsset, error) {
	if err := os.MkdirAll(m.cfg.TmpDir(), 0o755); err != nil {
		return nil, fmt.Errorf("create tmp dir: %w", err)
	}

	tmpPath := filepath.Join(m.cfg.TmpDir(), "upload_"+newUploadID()+".part")
	cleanup := true
	defer func() {
		if cleanup {
			_ = os.Remove(tmpPath)
		}
	}()

	f, err := os.OpenFile(tmpPath, os.O_CREATE|os.O_RDWR|os.O_TRUNC, 0o600)
	if err != nil {
		return nil, err
	}
	h := sha256.New()
	n, copyErr := io.Copy(io.MultiWriter(f, h), io.LimitReader(body, m.opts.SingleShotLimit+1))
	closeErr := f.Close()
	if copyErr != nil {
		return nil, fmt.Errorf("read upload body: %w", copyErr)
	}
	if closeErr != nil {
		return nil, closeErr
	}
	if n == 0 {
		return nil, fmt.Errorf("%w: empty upload body", ErrInvalidUpload)
	}
	if n > m.opts.SingleShotLimit {
		return nil, fmt.Errorf("%w: single-shot upload exceeds %d bytes; use chunked upload", ErrUploadTooLarge, m.opts.SingleShotLimit)
	}

	mediaType, _, ext, err := DetectFile(tmpPath)
	if err != nil {
		return nil, err
	}

	digest := hex.EncodeToString(h.Sum(nil))
	asset, err := m.finalizeUploadedPart(ctx, tmpPath, sanitizeOrigName(origName), mediaType, ext, digest, n)
	if err != nil {
		return nil, err
	}
	cleanup = false
	return asset, nil
}

func (m *Manager) finalizeUploadedPart(ctx context.Context, partPath, origName, mediaType, ext, digest string, sizeBytes int64) (*store.MediaAsset, error) {
	if err := os.MkdirAll(m.cfg.UploadsDir(), 0o755); err != nil {
		return nil, fmt.Errorf("create uploads dir: %w", err)
	}

	mediaID := newMediaID()
	fileName := mediaID + ext
	dstPath := filepath.Join(m.cfg.UploadsDir(), fileName)
	relPath := filepath.ToSlash(filepath.Join("uploads", fileName))

	if err := moveFileAtomic(partPath, dstPath); err != nil {
		return nil, fmt.Errorf("commit uploaded file: %w", err)
	}

	probed := ProbeFile(ctx, dstPath, mediaType, m.opts.DisableFFprobe)
	_, _ = EnsureThumbnail(ctx, dstPath, mediaType, m.cfg.ThumbsDir(), mediaID)

	asset := store.MediaAsset{
		ID:        mediaID,
		Kind:      "upload",
		MediaType: mediaType,
		OrigName:  origName,
		RelPath:   relPath,
		SHA256:    digest,
		Bytes:     sizeBytes,
		Width:     probed.Width,
		Height:    probed.Height,
		Frames:    probed.Frames,
		FPS:       probed.FPS,
		DurationS: probed.DurationS,
		HasAudio:  probed.HasAudio,
		CreatedAt: time.Now().Unix(),
	}
	if err := m.store.InsertMedia(ctx, asset); err != nil {
		_ = os.Remove(dstPath)
		return nil, fmt.Errorf("insert media asset: %w", err)
	}
	return &asset, nil
}

// ResolveAssetPath validates and returns the confined filesystem path of a registered MediaAsset.
func (m *Manager) ResolveAssetPath(asset *store.MediaAsset) (string, error) {
	if asset == nil {
		return "", ErrInvalidUpload
	}
	root := m.cfg.DataDir
	if asset.Kind == "output" {
		root = m.cfg.OutputDir
	}
	return security.SafeJoinUnderRoot(root, asset.RelPath)
}

// ThumbnailPath returns (generating on demand if missing) the JPEG thumbnail path for a registered MediaAsset.
func (m *Manager) ThumbnailPath(ctx context.Context, asset *store.MediaAsset) (string, error) {
	srcPath, err := m.ResolveAssetPath(asset)
	if err != nil {
		return "", err
	}
	return EnsureThumbnail(ctx, srcPath, asset.MediaType, m.cfg.ThumbsDir(), asset.ID)
}

// CleanupExpired purges expired in-memory upload sessions and orphaned upload_*.part files on disk.
func (m *Manager) CleanupExpired() int {
	now := time.Now()
	removed := 0

	var toRemove []string
	activeParts := make(map[string]bool)

	m.mu.Lock()
	for id, st := range m.sessions {
		if now.After(st.expiresAt) {
			delete(m.sessions, id)
			toRemove = append(toRemove, st.partPath)
		} else {
			activeParts[filepath.Base(st.partPath)] = true
		}
	}
	m.mu.Unlock()

	for _, p := range toRemove {
		if err := os.Remove(p); err == nil {
			removed++
		}
	}

	entries, err := os.ReadDir(m.cfg.TmpDir())
	if err == nil {
		for _, e := range entries {
			if e.IsDir() {
				continue
			}
			name := e.Name()
			if !strings.HasPrefix(name, "upload_") || !strings.HasSuffix(name, ".part") {
				continue
			}
			if activeParts[name] {
				continue
			}
			if info, ierr := e.Info(); ierr == nil && now.Sub(info.ModTime()) > m.opts.SessionTTL {
				if err := os.Remove(filepath.Join(m.cfg.TmpDir(), name)); err == nil {
					removed++
				}
			}
		}
	}
	return removed
}

// StartJanitor periodically removes expired upload sessions and orphaned .part files until ctx is cancelled.
func (m *Manager) StartJanitor(ctx context.Context) {
	m.CleanupExpired()
	ticker := time.NewTicker(10 * time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			m.CleanupExpired()
		}
	}
}

func hashAndSizeFile(path string) (string, int64, error) {
	f, err := os.Open(path)
	if err != nil {
		return "", 0, err
	}
	defer f.Close()
	h := sha256.New()
	n, err := io.Copy(h, f)
	if err != nil {
		return "", 0, err
	}
	return hex.EncodeToString(h.Sum(nil)), n, nil
}

func moveFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.OpenFile(tmp, os.O_CREATE|os.O_WRONLY|os.O_TRUNC, 0o644)
	if err != nil {
		return err
	}
	if _, err := io.Copy(out, in); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Sync(); err != nil {
		_ = out.Close()
		_ = os.Remove(tmp)
		return err
	}
	if err := out.Close(); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	if err := os.Rename(tmp, dst); err != nil {
		_ = os.Remove(tmp)
		return err
	}
	_ = os.Remove(src)
	return nil
}

func sanitizeOrigName(raw string) string {
	base := filepath.Base(strings.ReplaceAll(strings.TrimSpace(raw), `\`, "/"))
	if base == "" || base == "." || base == "/" {
		return "upload"
	}
	return base
}

func newUploadID() string {
	b := make([]byte, 8)
	_, _ = rand.Read(b)
	return "upl_" + hex.EncodeToString(b)
}

func newMediaID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("med_%d_%s", time.Now().UnixMilli(), hex.EncodeToString(b))
}
