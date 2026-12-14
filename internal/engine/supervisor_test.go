package engine

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/telaio/telaio/internal/compiler"
	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/sse"
	"github.com/telaio/telaio/internal/store"
)

// TestHelperProcess acts as a fake `tela` binary when invoked with TELAIO_FAKE_TELA=1.
func TestHelperProcess(t *testing.T) {
	if os.Getenv("TELAIO_FAKE_TELA") != "1" {
		return
	}
	// Strip test flags up to "--"
	args := os.Args
	for i, a := range args {
		if a == "--" {
			args = args[i+1:]
			break
		}
	}
	if len(args) == 0 {
		os.Exit(2)
	}

	switch args[0] {
	case "--version":
		fmt.Println("sfumato tela 0.5.20 (abi v4)")
		os.Exit(0)
	case "--help":
		fmt.Println("tela serve [--api-key-file <path>] [--allow-local-paths] [--work-dir <dir>]")
		fmt.Println("tela render [--upscaler ...] [--plato-key ...] [--controlnet ...] [--snapback on|off]")
		fmt.Println("tela refmod tela quantize")
		os.Exit(0)
	case "doctor":
		fmt.Println(`{"ok":true,"version":"0.5.20","abi_version":4,"gpu":{"ok":true,"device":0,"name":"Fake L4","cc":89,"support":"supported","vram_free_mb":20000,"vram_total_mb":23034},"host":{"ram_total_mb":54000,"ram_avail_mb":48000},"media":{"ffmpeg":true,"ffprobe":true,"codec_gazer":true},"models":{"dir":"/tmp","write_dir":"/tmp","checkpoints":[]}}`)
		os.Exit(0)
	case "serve":
		runFakeTelaServe(args[1:])
		os.Exit(0)
	default:
		os.Exit(0)
	}
}

func runFakeTelaServe(args []string) {
	mode := os.Getenv("TELAIO_FAKE_MODE")
	if mode == "boot_oom" {
		fmt.Fprintln(os.Stderr, "tela: error: CUDA out of memory trying to allocate 21.0 GiB")
		os.Exit(1)
	}

	var listenAddr, apiKeyFile string
	for i := 0; i < len(args); i++ {
		if args[i] == "--listen" && i+1 < len(args) {
			listenAddr = args[i+1]
			i++
		} else if args[i] == "--api-key-file" && i+1 < len(args) {
			apiKeyFile = args[i+1]
			i++
		}
	}
	var expectedKey string
	if apiKeyFile != "" {
		b, err := os.ReadFile(apiKeyFile)
		if err != nil {
			fmt.Fprintf(os.Stderr, "tela serve: cannot read api-key-file: %v\n", err)
			os.Exit(1)
		}
		expectedKey = strings.TrimSpace(string(b))
	}

	checkAuth := func(w http.ResponseWriter, r *http.Request) bool {
		if expectedKey == "" {
			return true
		}
		if r.Header.Get("Authorization") != "Bearer "+expectedKey {
			http.Error(w, `{"error":{"code":"invalid_api_key"}}`, http.StatusUnauthorized)
			return false
		}
		return true
	}

	var (
		inProgress atomic.Int32
		vidMu      sync.Mutex
		vidCancel  = map[string]chan struct{}{}
	)
	mux := http.NewServeMux()
	mux.HandleFunc("/readyz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"status":"ok","ready":true}`))
	})
	mux.HandleFunc("/health", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = fmt.Fprintf(w, `{"ok":true,"ready":true,"status":"ok","gpu":"Fake L4","vram_free_mb":14000,"vram_total_mb":23034,"jobs_queued":0,"jobs_in_progress":%d}`, inProgress.Load())
	})
	mux.HandleFunc("/free", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"ok":true,"vram_free_mb":22600,"vram_total_mb":23034}`))
	})
	mux.HandleFunc("/v1/images/generations", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		if r.ContentLength < 0 {
			http.Error(w, "Content-Length required", http.StatusLengthRequired)
			return
		}
		inProgress.Add(1)
		defer inProgress.Add(-1)

		if mode == "hang_sync" {
			fmt.Fprintln(os.Stderr, "text_encoder prefix=miss")
			fmt.Fprintln(os.Stderr, "step 1/12")
			// Intentionally block ignoring r.Context() to simulate a stuck CUDA kernel!
			time.Sleep(15 * time.Second)
			return
		}

		fmt.Fprintln(os.Stderr, "text_encoder prefix=hit")
		fmt.Fprintln(os.Stderr, "step 1/4")
		time.Sleep(15 * time.Millisecond)
		fmt.Fprintln(os.Stderr, "step 4/4")
		fmt.Fprintln(os.Stderr, "decode image_vae: ostris")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"data":[{"url":"/v1/images/img_1/content"}],"size":"320x256"}`))
	})
	mux.HandleFunc("/v1/images/img_1/content", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "image/png")
		_, _ = w.Write([]byte("\x89PNG\r\n\x1a\nfake-png-bytes"))
	})
	mux.HandleFunc("/v1/videos", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		if r.Method == http.MethodPost {
			inProgress.Add(1)
			vidMu.Lock()
			ch := make(chan struct{})
			vidCancel["vid_1"] = ch
			vidMu.Unlock()
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusAccepted)
			_, _ = w.Write([]byte(`{"id":"vid_1","status":"queued"}`))
			return
		}
	})
	mux.HandleFunc("/v1/videos/vid_1/events", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		w.Header().Set("Content-Type", "text/event-stream")
		flusher, _ := w.(http.Flusher)
		_, _ = w.Write([]byte("event: progress\ndata: {\"id\":\"vid_1\",\"status\":\"in_progress\",\"progress\":25}\n\n"))
		if flusher != nil {
			flusher.Flush()
		}
		vidMu.Lock()
		ch := vidCancel["vid_1"]
		vidMu.Unlock()
		select {
		case <-ch:
		case <-r.Context().Done():
		case <-time.After(10 * time.Second):
		}
	})
	mux.HandleFunc("/v1/videos/vid_1", func(w http.ResponseWriter, r *http.Request) {
		if !checkAuth(w, r) {
			return
		}
		if r.Method == http.MethodDelete {
			vidMu.Lock()
			if ch, ok := vidCancel["vid_1"]; ok {
				delete(vidCancel, "vid_1")
				close(ch)
				inProgress.Add(-1)
			}
			vidMu.Unlock()
			if marker := os.Getenv("TELAIO_DELETE_MARKER"); marker != "" {
				_ = os.WriteFile(marker, []byte("deleted"), 0o644)
			}
			w.Header().Set("Content-Type", "application/json")
			_, _ = w.Write([]byte(`{"id":"vid_1","deleted":true}`))
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"id":"vid_1","status":"in_progress","progress":30}`))
	})

	fmt.Fprintf(os.Stderr, "tela serve: listening on %s gpu=Fake L4\n", listenAddr)
	fmt.Fprintf(os.Stderr, "tela serve: ready model=fake.safetensors ready_s=0.01\n")
	if err := http.ListenAndServe(listenAddr, mux); err != nil {
		os.Exit(1)
	}
}

func makeFakeTelaWrapper(t *testing.T, extraEnv ...string) string {
	t.Helper()
	if runtime.GOOS == "windows" {
		t.Skip("POSIX wrapper script test")
	}
	exe, err := os.Executable()
	if err != nil {
		t.Fatal(err)
	}
	wrapper := filepath.Join(t.TempDir(), "fake-tela.sh")
	var envLines strings.Builder
	envLines.WriteString("export TELAIO_FAKE_TELA=1\n")
	for _, kv := range extraEnv {
		envLines.WriteString("export " + kv + "\n")
	}
	script := fmt.Sprintf("#!/bin/sh\n%sexec %q -test.run=^TestHelperProcess$ -- \"$@\"\n", envLines.String(), exe)
	if err := os.WriteFile(wrapper, []byte(script), 0o755); err != nil {
		t.Fatal(err)
	}
	return wrapper
}

func newTestSupervisor(t *testing.T, telaBin string, scfg *SupervisorConfig) (*Supervisor, *config.Config) {
	t.Helper()
	tmp := t.TempDir()
	cfg := &config.Config{
		Listen:    "127.0.0.1:0",
		DataDir:   filepath.Join(tmp, "data"),
		ModelsDir: filepath.Join(tmp, "models"),
		OutputDir: filepath.Join(tmp, "outputs"),
		TelaBin:   telaBin,
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	hub := sse.NewHub()
	live := NewLiveBackend(cfg, hub)
	sup := NewSupervisor(cfg, hub, live, scfg)
	t.Cleanup(func() { _ = sup.Close() })
	return sup, cfg
}

func TestSupervisorFailFastBootError(t *testing.T) {
	fakeBin := makeFakeTelaWrapper(t, "TELAIO_FAKE_MODE=boot_oom")
	sup, _ := newTestSupervisor(t, fakeBin, &SupervisorConfig{BootTimeout: 10 * time.Second})
	// Pre-warm Diagnose cache so timing measures fail-fast daemon boot specifically (even under -race).
	if _, err := sup.Diagnose(context.Background(), true); err != nil {
		t.Fatalf("Diagnose failed: %v", err)
	}

	compiled := &compiler.CompileResult{
		Valid:             true,
		Mode:              "image",
		ExecutionStrategy: "serve",
		ServeEndpoint:     "/v1/images/generations",
		EngineProfileHash: "prof_oom",
		OutputExt:         ".png",
		ServePayload:      map[string]any{"prompt": "hi", "response_format": "url"},
	}

	start := time.Now()
	_, err := sup.Execute(context.Background(), "job_oom", compiled, RunCallbacks{})
	elapsed := time.Since(start)
	if err == nil {
		t.Fatalf("expected fail-fast startup error, got nil")
	}
	if !strings.Contains(err.Error(), "CUDA out of memory") {
		t.Fatalf("expected exact stderr OOM error, got: %v", err)
	}
	if elapsed > 3*time.Second {
		t.Fatalf("expected fail-fast (<3s), took %v", elapsed)
	}
}

func TestSupervisorWarmReuseKeyFile0600AndSyncStderrProgress(t *testing.T) {
	fakeBin := makeFakeTelaWrapper(t)
	sup, _ := newTestSupervisor(t, fakeBin, &SupervisorConfig{BootTimeout: 5 * time.Second})

	compiled1 := &compiler.CompileResult{
		Valid:             true,
		Mode:              "image",
		ExecutionStrategy: "serve",
		ServeEndpoint:     "/v1/images/generations",
		EngineProfileHash: "prof_alpha",
		OutputExt:         ".png",
		ServePayload:      map[string]any{"prompt": "A", "response_format": "url"},
	}

	var mu sync.Mutex
	var stages []string
	var maxPct int
	var logs []string
	cb := RunCallbacks{
		OnStage: func(st string, pct int) {
			mu.Lock()
			stages = append(stages, st)
			if pct > maxPct {
				maxPct = pct
			}
			mu.Unlock()
		},
		OnLog: func(line string) {
			mu.Lock()
			logs = append(logs, line)
			mu.Unlock()
		},
	}

	out1, err := sup.Execute(context.Background(), "job_1", compiled1, cb)
	if err != nil {
		t.Fatalf("job 1 failed: %v", err)
	}
	if _, err := os.Stat(out1.TempOutputPath); err != nil {
		t.Fatalf("expected output file: %v", err)
	}
	pid1 := sup.DaemonPID()
	key1 := sup.DaemonKeyFile()
	if pid1 <= 0 || key1 == "" {
		t.Fatalf("expected warm daemon PID & keyFile, got pid=%d key=%q", pid1, key1)
	}
	fi, err := os.Stat(key1)
	if err != nil {
		t.Fatalf("key file missing while daemon running: %v", err)
	}
	if fi.Mode().Perm() != 0o600 {
		t.Fatalf("expected api-key-file mode 0600, got %o", fi.Mode().Perm())
	}

	mu.Lock()
	if maxPct < 85 || len(logs) == 0 {
		t.Fatalf("expected stderr progress >= 85 and logs from sync image render, got maxPct=%d stages=%v logs=%v", maxPct, stages, logs)
	}
	mu.Unlock()

	// Job 2 with SAME profile hash must reuse the exact same warm PID!
	if _, err := sup.Execute(context.Background(), "job_2", compiled1, RunCallbacks{}); err != nil {
		t.Fatalf("job 2 failed: %v", err)
	}
	if sup.DaemonPID() != pid1 {
		t.Fatalf("expected warm PID reuse %d, got %d", pid1, sup.DaemonPID())
	}

	// Job 3 with DIFFERENT profile hash must restart daemon & remove old 0600 key file!
	compiled3 := *compiled1
	compiled3.EngineProfileHash = "prof_beta"
	if _, err := sup.Execute(context.Background(), "job_3", &compiled3, RunCallbacks{}); err != nil {
		t.Fatalf("job 3 failed: %v", err)
	}
	pid2 := sup.DaemonPID()
	key2 := sup.DaemonKeyFile()
	if pid2 == pid1 || pid2 <= 0 {
		t.Fatalf("expected new PID on profile change, got pid1=%d pid2=%d", pid1, pid2)
	}
	if _, err := os.Stat(key1); !os.IsNotExist(err) {
		t.Fatalf("expected old key file %s to be deleted after profile switch", key1)
	}

	if err := sup.Close(); err != nil {
		t.Fatalf("Close failed: %v", err)
	}
	if _, err := os.Stat(key2); !os.IsNotExist(err) {
		t.Fatalf("expected key file %s to be deleted on Close()", key2)
	}
}

func TestSupervisorAsyncVideoCancelCallsDeleteFirst(t *testing.T) {
	marker := filepath.Join(t.TempDir(), "deleted.marker")
	fakeBin := makeFakeTelaWrapper(t, "TELAIO_DELETE_MARKER="+marker)
	sup, _ := newTestSupervisor(t, fakeBin, &SupervisorConfig{BootTimeout: 5 * time.Second, DrainTimeout: 1 * time.Second})

	compiled := &compiler.CompileResult{
		Valid:             true,
		Mode:              "video",
		ExecutionStrategy: "serve",
		ServeEndpoint:     "/v1/videos",
		EngineProfileHash: "prof_vid",
		OutputExt:         ".mp4",
		ServePayload:      map[string]any{"prompt": "test", "frames": 73},
	}

	ctx, cancel := context.WithCancel(context.Background())
	gotProgress := make(chan struct{}, 1)
	errCh := make(chan error, 1)
	go func() {
		_, err := sup.Execute(ctx, "job_vid_cancel", compiled, RunCallbacks{
			OnStage: func(_ string, pct int) {
				if pct >= 25 {
					select {
					case gotProgress <- struct{}{}:
					default:
					}
				}
			},
		})
		errCh <- err
	}()

	select {
	case <-gotProgress:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for async video progress")
	}
	pidBefore := sup.DaemonPID()
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for async video cancellation")
	}

	if _, err := os.Stat(marker); err != nil {
		t.Fatalf("expected DELETE /v1/videos/vid_1 to have been called first: %v", err)
	}
	// Daemon drained cleanly so it should remain alive with the same PID!
	if sup.DaemonPID() != pidBefore {
		t.Fatalf("expected daemon PID %d to stay warm after clean DELETE cancel, got %d", pidBefore, sup.DaemonPID())
	}
}

func TestSupervisorHungSyncCancelEscalatesToRestart(t *testing.T) {
	fakeBin := makeFakeTelaWrapper(t, "TELAIO_FAKE_MODE=hang_sync")
	sup, _ := newTestSupervisor(t, fakeBin, &SupervisorConfig{
		BootTimeout:  5 * time.Second,
		DrainTimeout: 120 * time.Millisecond,
		StopGrace:    120 * time.Millisecond,
	})

	compiled := &compiler.CompileResult{
		Valid:             true,
		Mode:              "image",
		ExecutionStrategy: "serve",
		ServeEndpoint:     "/v1/images/generations",
		EngineProfileHash: "prof_hang",
		OutputExt:         ".png",
		ServePayload:      map[string]any{"prompt": "hang", "response_format": "url"},
	}

	ctx, cancel := context.WithCancel(context.Background())
	started := make(chan struct{}, 1)
	errCh := make(chan error, 1)
	go func() {
		_, err := sup.Execute(ctx, "job_hang", compiled, RunCallbacks{
			OnLog: func(line string) {
				if strings.Contains(line, "step 1/12") {
					select {
					case started <- struct{}{}:
					default:
					}
				}
			},
		})
		errCh <- err
	}()

	select {
	case <-started:
	case <-time.After(10 * time.Second):
		t.Fatalf("timed out waiting for hung sync job to start")
	}
	keyFile := sup.DaemonKeyFile()
	cancel()

	select {
	case err := <-errCh:
		if !errors.Is(err, context.Canceled) {
			t.Fatalf("expected context.Canceled, got %v", err)
		}
	case <-time.After(4 * time.Second):
		t.Fatalf("timed out waiting for hung sync restart escalation")
	}

	if sup.DaemonPID() != 0 {
		t.Fatalf("expected hung daemon to be terminated via procguard, still has PID %d", sup.DaemonPID())
	}
	if _, err := os.Stat(keyFile); !os.IsNotExist(err) {
		t.Fatalf("expected key file %s to be cleaned up after forced restart", keyFile)
	}
}

func TestJobManagerMockEndToEndAndSidecar(t *testing.T) {
	tmp := t.TempDir()
	cfg := &config.Config{
		Listen:      "127.0.0.1:0",
		DataDir:     filepath.Join(tmp, "data"),
		ModelsDir:   filepath.Join(tmp, "models"),
		OutputDir:   filepath.Join(tmp, "outputs"),
		Mock:        true,
		MockProfile: "colab-l4",
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	defer st.Close()

	hub := sse.NewHub()
	mb := NewMockBackend(cfg, hub)
	sup := NewSupervisor(cfg, hub, mb, &SupervisorConfig{MockStepDelay: 10 * time.Millisecond})
	defer sup.Close()

	jm := NewJobManager(cfg, st, hub, sup)
	defer jm.Close()

	job, compiled, err := jm.Submit(context.Background(), compiler.CompileRequest{
		Mode:       "image",
		Checkpoint: "ideogram_4.6_int8_convrot.safetensors",
		Prompt:     `Minimalist Swiss poster reading "TELAIO".`,
		Size:       "1024x1024",
		Seed:       42,
	})
	if err != nil || !compiled.Valid || job.Status != "queued" {
		t.Fatalf("Submit failed: job=%+v compiled=%+v err=%v", job, compiled, err)
	}

	deadline := time.Now().Add(4 * time.Second)
	var finalJob *store.Job
	for time.Now().Before(deadline) {
		j, gerr := st.GetJob(context.Background(), job.ID)
		if gerr == nil && (j.Status == "completed" || j.Status == "failed") {
			finalJob = j
			break
		}
		time.Sleep(20 * time.Millisecond)
	}
	if finalJob == nil || finalJob.Status != "completed" || finalJob.OutputMediaID == nil {
		t.Fatalf("expected completed mock job, got %+v", finalJob)
	}

	asset, err := st.GetMediaByID(context.Background(), *finalJob.OutputMediaID)
	if err != nil {
		t.Fatalf("GetMediaByID failed: %v", err)
	}
	outPath := filepath.Join(cfg.OutputDir, filepath.FromSlash(asset.RelPath))
	if _, err := os.Stat(outPath); err != nil {
		t.Fatalf("expected output PNG at %s: %v", outPath, err)
	}
	sidecarRaw, err := os.ReadFile(compiler.SidecarPath(outPath))
	if err != nil {
		t.Fatalf("expected sidecar JSON next to %s: %v", outPath, err)
	}
	var sc map[string]any
	if err := json.Unmarshal(sidecarRaw, &sc); err != nil {
		t.Fatalf("invalid sidecar JSON: %v", err)
	}
	if sc["model"] != "ideogram_4.6_int8_convrot.safetensors" {
		t.Fatalf("unexpected sidecar model: %v", sc)
	}
}

func TestSupervisorAgainstLocalHostTelaFailFast(t *testing.T) {
	telaBin, err := exec.LookPath("tela")
	if err != nil {
		t.Skip("local tela binary not in PATH")
	}
	sup, _ := newTestSupervisor(t, telaBin, &SupervisorConfig{BootTimeout: 8 * time.Second, StopGrace: 1 * time.Second})

	compiled := &compiler.CompileResult{
		Valid:             true,
		Mode:              "video",
		ExecutionStrategy: "serve",
		ServeEndpoint:     "/v1/videos",
		EngineProfileHash: "prof_host_missing",
		StartupArgs:       []string{"--checkpoint", "definitely_missing_test_ckpt_999.safetensors"},
		OutputExt:         ".mp4",
		ServePayload:      map[string]any{"prompt": "test", "frames": 22},
	}

	start := time.Now()
	_, execErr := sup.Execute(context.Background(), "job_host_missing", compiled, RunCallbacks{})
	if execErr == nil {
		t.Fatalf("expected fail-fast error against local tela with missing checkpoint")
	}
	if time.Since(start) > 5*time.Second {
		t.Fatalf("expected fail-fast (<5s) against local tela, took %v (err=%v)", time.Since(start), execErr)
	}
	if sup.DaemonPID() != 0 {
		t.Fatalf("expected zero surviving daemon PID, got %d", sup.DaemonPID())
	}
}
