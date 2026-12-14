package engine

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/telaio/telaio/internal/compiler"
	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/media"
	"github.com/telaio/telaio/internal/security"
	"github.com/telaio/telaio/internal/sse"
	"github.com/telaio/telaio/internal/store"
)

var (
	ErrCompileInvalid = errors.New("compile validation failed")
	ErrJobRunning     = errors.New("cannot delete running job; cancel it first")
)

type queuedItem struct {
	jobID    string
	compiled *compiler.CompileResult
}

// JobManager manages 100% asynchronous sequential job execution backed by SQLite, SSE, and Supervisor.
type JobManager struct {
	cfg   *config.Config
	store *store.Store
	hub   *sse.Hub
	sup   *Supervisor

	queueCh chan queuedItem

	mu           sync.Mutex
	activeID     string
	activeCancel context.CancelFunc
	cancelled    map[string]bool

	workerCtx    context.Context
	workerCancel context.CancelFunc
	workerDone   chan struct{}
}

func NewJobManager(cfg *config.Config, st *store.Store, hub *sse.Hub, sup *Supervisor) *JobManager {
	wctx, wcancel := context.WithCancel(context.Background())
	jm := &JobManager{
		cfg:          cfg,
		store:        st,
		hub:          hub,
		sup:          sup,
		queueCh:      make(chan queuedItem, 256),
		cancelled:    make(map[string]bool),
		workerCtx:    wctx,
		workerCancel: wcancel,
		workerDone:   make(chan struct{}),
	}
	go jm.runWorker()
	return jm
}

func (jm *JobManager) Close() {
	jm.workerCancel()
	jm.mu.Lock()
	if jm.activeCancel != nil {
		jm.activeCancel()
	}
	jm.mu.Unlock()
	<-jm.workerDone
}

// Preview compiles a request via internal/compiler with strict SQLite media_id lookup and bare asset resolution.
func (jm *JobManager) Preview(ctx context.Context, req compiler.CompileRequest) (*compiler.CompileResult, error) {
	return jm.compile(ctx, req, true)
}

// Submit validates and persists a new job, enqueues it asynchronously, and returns immediately (202 Accepted).
func (jm *JobManager) Submit(ctx context.Context, req compiler.CompileRequest) (*store.Job, *compiler.CompileResult, error) {
	compiled, err := jm.compile(ctx, req, false)
	if err != nil {
		return nil, nil, err
	}
	if !compiled.Valid {
		return nil, compiled, ErrCompileInvalid
	}

	specRaw, err := json.Marshal(req)
	if err != nil {
		return nil, nil, fmt.Errorf("marshal request spec: %w", err)
	}

	jobID := newJobID()
	var cmpID *string
	if compiled.CompareMediaID != "" {
		id := compiled.CompareMediaID
		cmpID = &id
	}
	execPath := compiled.ExecutionStrategy
	if jm.cfg.Mock {
		execPath = "mock"
	}

	job := store.Job{
		ID:             jobID,
		Mode:           compiled.Mode,
		Status:         "queued",
		Progress:       0,
		Stage:          "queued",
		ProfileHash:    compiled.EngineProfileHash,
		ExecutionPath:  execPath,
		SpecJSON:       string(specRaw),
		CLICommand:     compiled.CLICommand,
		CompareMediaID: cmpID,
		MetricsJSON:    "{}",
		CreatedAt:      time.Now().Unix(),
	}
	if err := jm.store.InsertJob(ctx, job); err != nil {
		return nil, nil, fmt.Errorf("insert job: %w", err)
	}

	if jm.hub != nil {
		jm.hub.Publish("job.queued", job)
	}

	select {
	case jm.queueCh <- queuedItem{jobID: jobID, compiled: compiled}:
	default:
		_ = jm.store.FailJob(ctx, jobID, "job queue is full")
		return nil, nil, errors.New("job queue is full")
	}
	return &job, compiled, nil
}

// Cancel cancels a queued or running job cleanly.
func (jm *JobManager) Cancel(ctx context.Context, jobID string) (*store.Job, error) {
	job, err := jm.store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if job.Status != "queued" && job.Status != "running" {
		return job, nil
	}

	jm.mu.Lock()
	jm.cancelled[jobID] = true
	var cancelFn context.CancelFunc
	if jm.activeID == jobID {
		cancelFn = jm.activeCancel
	}
	jm.mu.Unlock()

	if err := jm.store.CancelJob(ctx, jobID); err != nil {
		return nil, err
	}
	if cancelFn != nil {
		cancelFn()
	}

	updated, err := jm.store.GetJob(ctx, jobID)
	if err != nil {
		return nil, err
	}
	if jm.hub != nil {
		jm.hub.Publish("job.cancelled", updated)
	}
	return updated, nil
}

// Delete removes a non-running job from SQLite.
func (jm *JobManager) Delete(ctx context.Context, jobID string) error {
	job, err := jm.store.GetJob(ctx, jobID)
	if err != nil {
		return err
	}
	if job.Status == "running" {
		return ErrJobRunning
	}
	jm.mu.Lock()
	jm.cancelled[jobID] = true
	jm.mu.Unlock()
	return jm.store.DeleteJob(ctx, jobID)
}

func (jm *JobManager) compile(ctx context.Context, req compiler.CompileRequest, previewOnly bool) (*compiler.CompileResult, error) {
	diag, err := jm.sup.Diagnose(ctx, false)
	if err != nil {
		return nil, err
	}

	cctx := compiler.CompileContext{
		Device:      jm.cfg.Device,
		ModelsDir:   jm.cfg.ModelsDir,
		ModelRoots:  jm.cfg.ModelRoots(),
		Hardware:    ToHardwareSnapshot(diag),
		LookupMedia: jm.makeMediaLookup(ctx),
		PreviewOnly: previewOnly,
	}
	if jm.cfg.Mock {
		// In mock mode, accept bare names that exist in mock inventory without requiring 20GB files on disk.
		cctx.ResolveAsset = func(subdir, bareName string) (string, error) {
			if err := security.ValidateBareAssetName(bareName); err != nil {
				return "", err
			}
			return filepath.Join(jm.cfg.ModelsDir, subdir, bareName), nil
		}
	} else {
		cctx.ResolveAsset = func(subdir, bareName string) (string, error) {
			return security.ResolveAssetInRoots(jm.cfg.ModelRoots(), subdir, bareName)
		}
	}

	return compiler.Compile(req, cctx), nil
}

func (jm *JobManager) makeMediaLookup(ctx context.Context) func(string) (*compiler.ResolvedMedia, error) {
	return func(mediaID string) (*compiler.ResolvedMedia, error) {
		asset, err := jm.store.GetMediaByID(ctx, mediaID)
		if err != nil {
			return nil, err
		}
		root := jm.cfg.DataDir
		if asset.Kind == "output" {
			root = jm.cfg.OutputDir
		}
		absPath, err := security.SafeJoinUnderRoot(root, asset.RelPath)
		if err != nil {
			return nil, err
		}
		return &compiler.ResolvedMedia{
			ID:        asset.ID,
			AbsPath:   absPath,
			MediaType: asset.MediaType,
			Width:     asset.Width,
			Height:    asset.Height,
			Frames:    asset.Frames,
			FPS:       asset.FPS,
			DurationS: asset.DurationS,
			HasAudio:  asset.HasAudio,
		}, nil
	}
}

func (jm *JobManager) runWorker() {
	defer close(jm.workerDone)
	for {
		select {
		case <-jm.workerCtx.Done():
			return
		case item := <-jm.queueCh:
			jm.processItem(item)
		}
	}
}

func (jm *JobManager) processItem(item queuedItem) {
	jm.mu.Lock()
	if jm.cancelled[item.jobID] {
		delete(jm.cancelled, item.jobID)
		jm.mu.Unlock()
		return
	}
	jobCtx, jobCancel := context.WithCancel(jm.workerCtx)
	jm.activeID = item.jobID
	jm.activeCancel = jobCancel
	jm.mu.Unlock()

	defer func() {
		jobCancel()
		jm.mu.Lock()
		if jm.activeID == item.jobID {
			jm.activeID = ""
			jm.activeCancel = nil
		}
		delete(jm.cancelled, item.jobID)
		jm.mu.Unlock()
	}()

	_ = jm.store.UpdateJobProgress(jm.workerCtx, item.jobID, "running", "starting", 1)
	if jm.hub != nil {
		jm.hub.Publish("job.progress", map[string]any{
			"job_id":   item.jobID,
			"status":   "running",
			"stage":    "starting",
			"progress": 1,
		})
	}

	cb := RunCallbacks{
		OnStage: func(stage string, progress int) {
			_ = jm.store.UpdateJobProgress(jm.workerCtx, item.jobID, "running", stage, progress)
			if jm.hub != nil {
				jm.hub.Publish("job.progress", map[string]any{
					"job_id":   item.jobID,
					"status":   "running",
					"stage":    stage,
					"progress": progress,
				})
			}
		},
		OnLog: func(line string) {
			if jm.hub != nil {
				jm.hub.Publish("job.log", map[string]any{
					"job_id": item.jobID,
					"line":   line,
				})
			}
		},
	}

	out, err := jm.sup.Execute(jobCtx, item.jobID, item.compiled, cb)
	if err != nil {
		if errors.Is(err, context.Canceled) || jobCtx.Err() != nil {
			_ = jm.store.CancelJob(context.Background(), item.jobID)
			return
		}
		_ = jm.store.FailJob(context.Background(), item.jobID, err.Error())
		if jm.hub != nil {
			jm.hub.Publish("job.failed", map[string]any{
				"job_id": item.jobID,
				"error":  err.Error(),
			})
		}
		return
	}

	var outMediaID *string
	if out != nil && out.TempOutputPath != "" {
		dateDir := time.Now().Format("2006-01-02")
		relPath := filepath.ToSlash(filepath.Join(dateDir, item.jobID+item.compiled.OutputExt))
		finalPath := filepath.Join(jm.cfg.OutputDir, dateDir, item.jobID+item.compiled.OutputExt)
		if err := moveFileAtomic(out.TempOutputPath, finalPath); err != nil {
			_ = jm.store.FailJob(context.Background(), item.jobID, "persist output: "+err.Error())
			if jm.hub != nil {
				jm.hub.Publish("job.failed", map[string]any{"job_id": item.jobID, "error": err.Error()})
			}
			return
		}

		// Write `--from`-compatible sidecar `.json` next to the rendered media file.
		if len(item.compiled.SidecarSpec) > 0 {
			_, _ = compiler.WriteSidecarAtomic(finalPath, item.compiled.SidecarSpec)
		}

		fi, _ := os.Stat(finalPath)
		var sizeBytes int64
		if fi != nil {
			sizeBytes = fi.Size()
		}
		mediaType := "image"
		if item.compiled.OutputExt == ".mp4" {
			mediaType = "video"
		}
		medID := "med_" + item.jobID
		width := item.compiled.Width
		height := item.compiled.Height
		frames := item.compiled.Frames
		fps := float64(0)
		if mediaType == "video" {
			fps = 24
		}
		var durationS float64
		var hasAudio bool
		probed := media.ProbeFile(context.Background(), finalPath, mediaType, false)
		if width == 0 && probed.Width > 0 {
			width = probed.Width
		}
		if height == 0 && probed.Height > 0 {
			height = probed.Height
		}
		if frames == 0 && probed.Frames > 0 {
			frames = probed.Frames
		}
		if probed.FPS > 0 {
			fps = probed.FPS
		}
		if probed.DurationS > 0 {
			durationS = probed.DurationS
		}
		hasAudio = probed.HasAudio
		_, _ = media.EnsureThumbnail(context.Background(), finalPath, mediaType, jm.cfg.ThumbsDir(), medID)

		if err := jm.store.InsertMedia(context.Background(), store.MediaAsset{
			ID:        medID,
			Kind:      "output",
			MediaType: mediaType,
			OrigName:  filepath.Base(finalPath),
			RelPath:   relPath,
			Bytes:     sizeBytes,
			Width:     width,
			Height:    height,
			Frames:    frames,
			FPS:       fps,
			DurationS: durationS,
			HasAudio:  hasAudio,
			CreatedAt: time.Now().Unix(),
		}); err == nil {
			outMediaID = &medID
		}
	}

	metricsRaw := "{}"
	if out != nil && out.Metrics != nil {
		if b, merr := json.Marshal(out.Metrics); merr == nil {
			metricsRaw = string(b)
		}
	}
	_ = jm.store.CompleteJob(context.Background(), item.jobID, outMediaID, metricsRaw)
	if job, gerr := jm.store.GetJob(context.Background(), item.jobID); gerr == nil && job.Status == "completed" && jm.hub != nil {
		jm.hub.Publish("job.completed", job)
	}
}

func moveFileAtomic(src, dst string) error {
	if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
		return err
	}
	if err := os.Rename(src, dst); err == nil {
		return nil
	}
	// Cross-filesystem fallback: copy to temp in dst dir then rename.
	in, err := os.Open(src)
	if err != nil {
		return err
	}
	defer in.Close()
	tmp := dst + ".tmp"
	out, err := os.Create(tmp)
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

func newJobID() string {
	b := make([]byte, 6)
	_, _ = rand.Read(b)
	return fmt.Sprintf("job_%d_%s", time.Now().UnixMilli(), hex.EncodeToString(b))
}
