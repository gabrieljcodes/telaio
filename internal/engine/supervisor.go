package engine

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net"
	"net/http"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/telaio/telaio/internal/compiler"
	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/procguard"
	"github.com/telaio/telaio/internal/sse"
)

// SupervisorConfig tunes daemon timeouts (overridable in tests for sub-second verification).
type SupervisorConfig struct {
	DrainTimeout  time.Duration
	StopGrace     time.Duration
	BootTimeout   time.Duration
	MockStepDelay time.Duration
}

func defaultSupervisorConfig() SupervisorConfig {
	return SupervisorConfig{
		DrainTimeout:  2 * time.Second,
		StopGrace:     2 * time.Second,
		BootTimeout:   180 * time.Second,
		MockStepDelay: 40 * time.Millisecond,
	}
}

// RunCallbacks receives live stage/progress and stderr log events during job execution.
type RunCallbacks struct {
	OnStage func(stage string, progress int)
	OnLog   func(line string)
}

// ExecOutput holds the temporary artifact produced by Supervisor.Execute and its timing metrics.
type ExecOutput struct {
	TempOutputPath string
	Metrics        map[string]any
}

type daemonInstance struct {
	profileHash string
	port        int
	apiKey      string
	keyFile     string
	workDir     string
	cmd         *procguard.ManagedCmd
	baseURL     string
	hasSSE      bool

	ringMu     sync.Mutex
	ring       []string
	stderrDone chan struct{}
}

func (d *daemonInstance) appendLog(line string) {
	d.ringMu.Lock()
	defer d.ringMu.Unlock()
	if len(d.ring) >= 40 {
		d.ring = d.ring[1:]
	}
	d.ring = append(d.ring, line)
}

func (d *daemonInstance) tailSummary() string {
	d.ringMu.Lock()
	defer d.ringMu.Unlock()
	if len(d.ring) == 0 {
		return "(no stderr output)"
	}
	start := 0
	if len(d.ring) > 12 {
		start = len(d.ring) - 12
	}
	return strings.Join(d.ring[start:], " | ")
}

type activeJobSink struct {
	cb      RunCallbacks
	mu      sync.Mutex
	lastPct int
}

func (a *activeJobSink) emitLog(line string) {
	if a == nil || a.cb.OnLog == nil || line == "" {
		return
	}
	a.cb.OnLog(line)
}

func (a *activeJobSink) emitStage(stage string, pct int) {
	if a == nil || a.cb.OnStage == nil {
		return
	}
	a.mu.Lock()
	if pct > 0 && pct <= a.lastPct {
		pct = a.lastPct
	} else if pct > a.lastPct {
		a.lastPct = pct
	}
	cur := a.lastPct
	a.mu.Unlock()
	if stage != "" || cur > 0 {
		a.cb.OnStage(stage, cur)
	}
}

// Supervisor manages the warm loopback `tela serve` daemon keyed by EngineProfileHash,
// CLI fallback runs (`tela render`/`refmod`/`quantize`), and mock execution.
type Supervisor struct {
	cfg      *config.Config
	hub      *sse.Hub
	base     Backend
	scfg     SupervisorConfig
	httpCli  *http.Client
	seq      atomic.Uint64

	mu              sync.Mutex // guards daemon lifecycle & state
	daemon          *daemonInstance
	state           EngineStateSnapshot
	lastMockProfile string

	sinkMu sync.RWMutex
	sink   *activeJobSink
}

// NewSupervisor creates a Supervisor wrapping a LiveBackend or MockBackend.
func NewSupervisor(cfg *config.Config, hub *sse.Hub, base Backend, scfg *SupervisorConfig) *Supervisor {
	eff := defaultSupervisorConfig()
	if scfg != nil {
		if scfg.DrainTimeout > 0 {
			eff.DrainTimeout = scfg.DrainTimeout
		}
		if scfg.StopGrace > 0 {
			eff.StopGrace = scfg.StopGrace
		}
		if scfg.BootTimeout > 0 {
			eff.BootTimeout = scfg.BootTimeout
		}
		if scfg.MockStepDelay > 0 {
			eff.MockStepDelay = scfg.MockStepDelay
		}
	}
	initState := base.State()
	return &Supervisor{
		cfg:   cfg,
		hub:   hub,
		base:  base,
		scfg:  eff,
		state: initState,
		httpCli: &http.Client{
			// Never set Client.Timeout globally because SSE & sync renders can run >60s; use per-request contexts.
			Transport: &http.Transport{
				DisableCompression: true,
				MaxIdleConns:       8,
				IdleConnTimeout:    30 * time.Second,
			},
		},
	}
}

// ToHardwareSnapshot adapts a SystemDiagnosis into compiler.HardwareSnapshot cleanly.
func ToHardwareSnapshot(diag *SystemDiagnosis) *compiler.HardwareSnapshot {
	if diag == nil {
		return nil
	}
	snap := &compiler.HardwareSnapshot{
		TelaFound:     diag.TelaFound,
		TelaVersion:   diag.TelaVersion,
		ArchSupported: diag.ArchSupported,
		ArchWarning:   diag.ArchWarning,
		Capabilities: compiler.Capabilities{
			HasServe:                diag.Capabilities.HasServe,
			HasServeAPIKeyFile:      diag.Capabilities.HasServeAPIKeyFile,
			HasServeAllowLocalPaths: diag.Capabilities.HasServeAllowLocalPaths,
			HasServeEventsSSE:       diag.Capabilities.HasServeEventsSSE,
			HasIdeogram:             diag.Capabilities.HasIdeogram,
			HasUpscaler:             diag.Capabilities.HasUpscaler,
			HasLatentUpscaler:       diag.Capabilities.HasLatentUpscaler,
			HasPlatoKey:             diag.Capabilities.HasPlatoKey,
			HasControlNet:           diag.Capabilities.HasControlNet,
			HasDials:                diag.Capabilities.HasDials,
			HasRefMod:               diag.Capabilities.HasRefMod,
			HasQuantize:             diag.Capabilities.HasQuantize,
		},
	}
	if diag.Doctor != nil {
		snap.GPUName = diag.Doctor.GPU.Name
		snap.GPUCC = diag.Doctor.GPU.CC
		snap.VRAMTotalMB = diag.Doctor.GPU.VRAMTotalMB
		snap.VRAMFreeMB = diag.Doctor.GPU.VRAMFreeMB
		snap.RAMTotalMB = diag.Doctor.Host.RAMTotalMB
	}
	return snap
}

func (s *Supervisor) Diagnose(ctx context.Context, refresh bool) (*SystemDiagnosis, error) {
	return s.base.Diagnose(ctx, refresh)
}

func (s *Supervisor) State() EngineStateSnapshot {
	s.mu.Lock()
	defer s.mu.Unlock()
	return s.state
}

func (s *Supervisor) DaemonPID() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.daemon == nil || s.daemon.cmd == nil {
		return 0
	}
	return s.daemon.cmd.PID()
}

func (s *Supervisor) DaemonKeyFile() string {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.daemon == nil {
		return ""
	}
	return s.daemon.keyFile
}

// SetMockProfile proxies profile switches when running in --mock mode.
func (s *Supervisor) SetMockProfile(profile string) (*SystemDiagnosis, error) {
	mb, ok := s.base.(*MockBackend)
	if !ok {
		return nil, errors.New("mock backend unavailable")
	}
	diag, err := mb.SetProfile(profile)
	if err == nil {
		s.mu.Lock()
		s.state = mb.State()
		s.mu.Unlock()
	}
	return diag, err
}

func (s *Supervisor) Telemetry(ctx context.Context) (*GPUTelemetry, error) {
	s.mu.Lock()
	d := s.daemon
	s.mu.Unlock()

	if d != nil && !s.cfg.Mock {
		if h, err := s.fetchDaemonHealth(ctx, d); err == nil && h.VRAMTotalMB > 0 {
			used := uint64(0)
			if h.VRAMTotalMB >= h.VRAMFreeMB {
				used = h.VRAMTotalMB - h.VRAMFreeMB
			}
			return &GPUTelemetry{
				GPUName:     h.GPU,
				VRAMUsedMB:  used,
				VRAMFreeMB:  h.VRAMFreeMB,
				VRAMTotalMB: h.VRAMTotalMB,
				Source:      "tela_health",
			}, nil
		}
	}
	return s.base.Telemetry(ctx)
}

func (s *Supervisor) FreeVRAM(ctx context.Context) (*GPUTelemetry, error) {
	if s.cfg.Mock {
		tel, err := s.base.FreeVRAM(ctx)
		if err == nil {
			s.mu.Lock()
			s.state = s.base.State()
			s.mu.Unlock()
		}
		return tel, err
	}

	s.mu.Lock()
	d := s.daemon
	s.mu.Unlock()

	if d != nil {
		s.publishState("parking_vram", d.profileHash, "", "calling POST /free on warm tela serve")
		if err := s.callDaemonFree(ctx, d); err != nil {
			// Fall back to stopping the daemon if /free fails.
			s.mu.Lock()
			s.stopDaemonLocked()
			s.mu.Unlock()
		} else {
			s.publishState("ready", d.profileHash, "", "VRAM parked (~0.5s restore)")
		}
	}

	tel, err := s.Telemetry(ctx)
	if err == nil && s.hub != nil {
		s.hub.Publish("telemetry.gpu", tel)
	}
	return tel, err
}

// Close shuts down any running `tela serve` daemon and cleans up its 0600 key file & temp work dir.
func (s *Supervisor) Close() error {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.stopDaemonLocked()
	s.state.State = "stopped"
	s.state.UpdatedAt = time.Now().Unix()
	return nil
}

// Execute runs a compiled job via mock simulator, warm `tela serve`, or direct CLI subprocess.
func (s *Supervisor) Execute(ctx context.Context, jobID string, compiled *compiler.CompileResult, cb RunCallbacks) (*ExecOutput, error) {
	if s.cfg.Mock {
		return s.executeMock(ctx, jobID, compiled, cb)
	}
	if compiled.ExecutionStrategy == "serve" {
		return s.executeServe(ctx, jobID, compiled, cb)
	}
	return s.executeCLI(ctx, jobID, compiled, cb)
}

func (s *Supervisor) attachSink(cb RunCallbacks) *activeJobSink {
	sink := &activeJobSink{cb: cb}
	s.sinkMu.Lock()
	s.sink = sink
	s.sinkMu.Unlock()
	return sink
}

func (s *Supervisor) detachSink(sink *activeJobSink) {
	s.sinkMu.Lock()
	if s.sink == sink {
		s.sink = nil
	}
	s.sinkMu.Unlock()
}

func (s *Supervisor) currentSink() *activeJobSink {
	s.sinkMu.RLock()
	defer s.sinkMu.RUnlock()
	return s.sink
}

func (s *Supervisor) publishState(state, profileHash, activeModel, msg string) {
	s.mu.Lock()
	s.state.State = state
	if profileHash != "" || state == "idle" || state == "stopped" {
		s.state.ProfileHash = profileHash
	}
	if activeModel != "" || state == "idle" || state == "stopped" {
		s.state.ActiveModel = activeModel
	}
	s.state.Message = msg
	s.state.UpdatedAt = time.Now().Unix()
	snap := s.state
	s.mu.Unlock()

	if s.hub != nil {
		s.hub.Publish("engine.state", snap)
	}
}

// --- Warm `tela serve` Lifecycle ---

func (s *Supervisor) ensureDaemon(ctx context.Context, compiled *compiler.CompileResult, cb RunCallbacks) (*daemonInstance, error) {
	diag, err := s.base.Diagnose(ctx, false)
	if err != nil {
		return nil, fmt.Errorf("probe tela capabilities: %w", err)
	}
	if !diag.TelaFound || diag.TelaBin == "" {
		return nil, errors.New("tela binary not found")
	}

	s.mu.Lock()
	if s.daemon != nil && s.daemon.profileHash == compiled.EngineProfileHash {
		select {
		case <-s.daemon.cmd.Done():
			// Previous daemon crashed/exited unexpectedly; clean up and respawn.
			s.stopDaemonLocked()
		default:
			d := s.daemon
			s.mu.Unlock()
			return d, nil
		}
	}

	switching := s.daemon != nil
	if switching {
		s.stopDaemonLocked()
	}
	s.mu.Unlock()

	if switching {
		s.publishState("switching_profile", compiled.EngineProfileHash, "", "restarting tela serve for new engine profile")
	} else {
		s.publishState("starting", compiled.EngineProfileHash, "", "starting warm tela serve daemon")
	}

	d, err := s.startDaemon(ctx, diag, compiled, cb)
	if err != nil {
		s.publishState("error", "", "", err.Error())
		return nil, err
	}

	s.mu.Lock()
	s.daemon = d
	s.mu.Unlock()
	modelName, _ := compiled.ServePayload["model"].(string)
	s.publishState("ready", d.profileHash, modelName, fmt.Sprintf("tela serve ready on 127.0.0.1:%d", d.port))
	return d, nil
}

func (s *Supervisor) startDaemon(ctx context.Context, diag *SystemDiagnosis, compiled *compiler.CompileResult, cb RunCallbacks) (*daemonInstance, error) {
	port, err := allocateLoopbackPort()
	if err != nil {
		return nil, fmt.Errorf("allocate loopback port: %w", err)
	}

	apiKey, err := randomHex(32)
	if err != nil {
		return nil, fmt.Errorf("generate api key: %w", err)
	}

	id := s.seq.Add(1)
	keyFile := filepath.Join(s.cfg.TmpDir(), fmt.Sprintf("tela_serve_%d_%d.key", os.Getpid(), id))
	if err := writeSecretFile0600(keyFile, apiKey); err != nil {
		return nil, fmt.Errorf("write ephemeral api-key-file: %w", err)
	}
	workDir := filepath.Join(s.cfg.TmpDir(), fmt.Sprintf("tela_work_%d_%d", os.Getpid(), id))
	if err := os.MkdirAll(workDir, 0o700); err != nil {
		_ = os.Remove(keyFile)
		return nil, fmt.Errorf("create serve work dir: %w", err)
	}

	args := []string{"serve", "--listen", fmt.Sprintf("127.0.0.1:%d", port)}
	if diag.Capabilities.HasServeAPIKeyFile {
		args = append(args, "--api-key-file", keyFile, "--allow-local-paths", "--work-dir", workDir, "--job-ttl-s", "300")
	}
	args = append(args, compiled.StartupArgs...)

	cmd := exec.Command(diag.TelaBin, args...)
	env := append(os.Environ(), "NO_COLOR=1")
	if s.cfg.ModelsDir != "" {
		env = append(env, "TELA_MODELS="+s.cfg.ModelsDir)
	}
	if !diag.Capabilities.HasServeAPIKeyFile {
		env = append(env, "TELA_API_KEY="+apiKey, "TELA_WORK_DIR="+workDir)
	}
	cmd.Env = env

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		_ = os.Remove(keyFile)
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("stderr pipe: %w", err)
	}

	mc := procguard.Wrap(cmd)
	if err := mc.Start(); err != nil {
		_ = os.Remove(keyFile)
		_ = os.RemoveAll(workDir)
		return nil, fmt.Errorf("start tela serve: %w", err)
	}

	d := &daemonInstance{
		profileHash: compiled.EngineProfileHash,
		port:        port,
		apiKey:      apiKey,
		keyFile:     keyFile,
		workDir:     workDir,
		cmd:         mc,
		baseURL:     fmt.Sprintf("http://127.0.0.1:%d", port),
		hasSSE:      diag.Capabilities.HasServeEventsSSE,
		stderrDone:  make(chan struct{}),
	}

	// Stream stderr continuously from process birth!
	go func() {
		defer close(d.stderrDone)
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		scanner.Split(ScanCRLF)
		for scanner.Scan() {
			ev := ParseStderrLine(scanner.Text())
			if ev.Line == "" {
				continue
			}
			d.appendLog(ev.Line)
			if sink := s.currentSink(); sink != nil {
				sink.emitLog(ev.Line)
				if ev.Stage != "" || ev.Progress > 0 {
					sink.emitStage(ev.Stage, ev.Progress)
				}
			}
		}
	}()

	// Fail-fast readiness polling racing against process exit & context cancellation.
	bootCtx, cancel := context.WithTimeout(ctx, s.scfg.BootTimeout)
	defer cancel()

	if err := s.waitDaemonReady(bootCtx, d, cb); err != nil {
		_ = d.cmd.Stop(s.scfg.StopGrace)
		select {
		case <-d.stderrDone:
		case <-time.After(300 * time.Millisecond):
		}
		_ = os.Remove(d.keyFile)
		_ = os.RemoveAll(d.workDir)
		return nil, err
	}
	return d, nil
}

func (s *Supervisor) waitDaemonReady(ctx context.Context, d *daemonInstance, cb RunCallbacks) error {
	ticker := time.NewTicker(50 * time.Millisecond)
	defer ticker.Stop()

	for {
		select {
		case <-d.cmd.Done():
			select {
			case <-d.stderrDone:
			case <-time.After(300 * time.Millisecond):
			}
			tail := d.tailSummary()
			if cb.OnLog != nil {
				cb.OnLog("tela serve exited during startup: " + tail)
			}
			return fmt.Errorf("tela serve failed on startup: %s", tail)
		case <-ctx.Done():
			return fmt.Errorf("tela serve startup cancelled/timed out: %w (stderr: %s)", ctx.Err(), d.tailSummary())
		case <-ticker.C:
			ready, err := s.probeDaemonReady(ctx, d)
			if err == nil && ready {
				return nil
			}
		}
	}
}

func (s *Supervisor) probeDaemonReady(ctx context.Context, d *daemonInstance) (bool, error) {
	pctx, cancel := context.WithTimeout(ctx, 1*time.Second)
	defer cancel()

	req, err := http.NewRequestWithContext(pctx, http.MethodGet, d.baseURL+"/readyz", nil)
	if err != nil {
		return false, err
	}
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return false, err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode == http.StatusOK {
		return true, nil
	}
	if resp.StatusCode == http.StatusNotFound {
		// Fallback for legacy tela 0.5.1 without /readyz
		h, herr := s.fetchDaemonHealth(pctx, d)
		if herr == nil && h.OK && (h.Ready || h.Status == "ok") {
			return true, nil
		}
	}
	return false, nil
}

type daemonHealthResp struct {
	OK             bool   `json:"ok"`
	Ready          bool   `json:"ready"`
	Status         string `json:"status"`
	GPU            string `json:"gpu"`
	VRAMFreeMB     uint64 `json:"vram_free_mb"`
	VRAMTotalMB    uint64 `json:"vram_total_mb"`
	JobsQueued     int    `json:"jobs_queued"`
	JobsInProgress int    `json:"jobs_in_progress"`
}

func (s *Supervisor) fetchDaemonHealth(ctx context.Context, d *daemonInstance) (*daemonHealthResp, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/health", nil)
	if err != nil {
		return nil, err
	}
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, err
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("health HTTP %d", resp.StatusCode)
	}
	var h daemonHealthResp
	if err := json.NewDecoder(resp.Body).Decode(&h); err != nil {
		return nil, err
	}
	return &h, nil
}

func (s *Supervisor) callDaemonFree(ctx context.Context, d *daemonInstance) error {
	fctx, cancel := context.WithTimeout(ctx, 5*time.Second)
	defer cancel()
	req, err := http.NewRequestWithContext(fctx, http.MethodPost, d.baseURL+"/free", nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+d.apiKey)
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return err
	}
	_, _ = io.Copy(io.Discard, resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("/free returned HTTP %d", resp.StatusCode)
	}
	return nil
}

// stopDaemonLocked terminates the running daemon and cleans up its 0600 key file & work dir. Caller must hold s.mu.
func (s *Supervisor) stopDaemonLocked() {
	d := s.daemon
	s.daemon = nil
	if d == nil {
		return
	}
	if d.cmd != nil {
		_ = d.cmd.Stop(s.scfg.StopGrace)
	}
	if d.stderrDone != nil {
		select {
		case <-d.stderrDone:
		case <-time.After(300 * time.Millisecond):
		}
	}
	if d.keyFile != "" {
		_ = os.Remove(d.keyFile)
	}
	if d.workDir != "" {
		_ = os.RemoveAll(d.workDir)
	}
	s.state.State = "idle"
	s.state.ProfileHash = ""
	s.state.ActiveModel = ""
	s.state.UpdatedAt = time.Now().Unix()
}

// --- Execution via `tela serve` (Sync Images & Async Videos) ---

func (s *Supervisor) executeServe(ctx context.Context, jobID string, compiled *compiler.CompileResult, cb RunCallbacks) (*ExecOutput, error) {
	sink := s.attachSink(cb)
	defer s.detachSink(sink)

	d, err := s.ensureDaemon(ctx, compiled, cb)
	if err != nil {
		return nil, err
	}

	if compiled.ServeEndpoint == "/v1/videos" {
		return s.executeServeVideo(ctx, d, jobID, compiled, sink)
	}
	return s.executeServeImageSync(ctx, d, jobID, compiled, sink)
}

func (s *Supervisor) executeServeImageSync(ctx context.Context, d *daemonInstance, jobID string, compiled *compiler.CompileResult, sink *activeJobSink) (*ExecOutput, error) {
	bodyBytes, err := json.Marshal(compiled.ServePayload)
	if err != nil {
		return nil, fmt.Errorf("marshal serve payload: %w", err)
	}

	reqCtx, reqCancel := context.WithCancel(ctx)
	defer reqCancel()

	// Explicit Content-Length via bytes.NewReader so cpp-httplib never sees chunked transfer encoding.
	req, err := http.NewRequestWithContext(reqCtx, http.MethodPost, d.baseURL+compiled.ServeEndpoint, bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(len(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.apiKey)

	type respTuple struct {
		resp *http.Response
		err  error
	}
	doneCh := make(chan respTuple, 1)
	t0 := time.Now()
	go func() {
		r, e := s.httpCli.Do(req)
		doneCh <- respTuple{resp: r, err: e}
	}()

	var resp *http.Response
	select {
	case res := <-doneCh:
		if res.err != nil {
			if ctx.Err() != nil {
				s.drainOrRestartDaemon(d)
				return nil, ctx.Err()
			}
			return nil, fmt.Errorf("tela serve %s: %w (stderr: %s)", compiled.ServeEndpoint, res.err, d.tailSummary())
		}
		resp = res.resp
	case <-ctx.Done():
		reqCancel()
		// Wait briefly for synchronous handler to unwind; if still hung in CUDA, restart via procguard!
		timer := time.NewTimer(s.scfg.DrainTimeout)
		select {
		case res := <-doneCh:
			timer.Stop()
			if res.resp != nil {
				_, _ = io.Copy(io.Discard, res.resp.Body)
				res.resp.Body.Close()
			}
			if !s.waitDaemonIdle(d, s.scfg.DrainTimeout/2) {
				s.restartAfterCancel(d)
			}
		case <-timer.C:
			s.restartAfterCancel(d)
		}
		return nil, ctx.Err()
	}
	defer resp.Body.Close()

	rawResp, err := io.ReadAll(resp.Body)
	if err != nil {
		return nil, fmt.Errorf("read image response: %w", err)
	}
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("tela serve HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(rawResp)))
	}

	var parsed struct {
		Data []struct {
			URL     string `json:"url"`
			B64JSON string `json:"b64_json"`
		} `json:"data"`
		Size string `json:"size"`
	}
	if err := json.Unmarshal(rawResp, &parsed); err != nil || len(parsed.Data) == 0 {
		return nil, fmt.Errorf("invalid image response from tela serve: %s", string(rawResp))
	}

	tmpOut := filepath.Join(s.cfg.TmpDir(), jobID+compiled.OutputExt)
	if parsed.Data[0].URL != "" {
		dlURL := parsed.Data[0].URL
		if strings.HasPrefix(dlURL, "/") {
			dlURL = d.baseURL + dlURL
		}
		if err := s.downloadDaemonArtifact(ctx, d, dlURL, tmpOut); err != nil {
			return nil, err
		}
	} else if parsed.Data[0].B64JSON != "" {
		imgBytes, err := base64.StdEncoding.DecodeString(parsed.Data[0].B64JSON)
		if err != nil {
			return nil, fmt.Errorf("decode b64_json: %w", err)
		}
		if err := os.WriteFile(tmpOut, imgBytes, 0o644); err != nil {
			return nil, err
		}
	} else {
		return nil, errors.New("tela serve image response contained neither url nor b64_json")
	}

	sink.emitStage("decode", 98)
	return &ExecOutput{
		TempOutputPath: tmpOut,
		Metrics: map[string]any{
			"wall_ms": float64(time.Since(t0).Milliseconds()),
			"size":    parsed.Size,
		},
	}, nil
}

func (s *Supervisor) executeServeVideo(ctx context.Context, d *daemonInstance, jobID string, compiled *compiler.CompileResult, sink *activeJobSink) (*ExecOutput, error) {
	bodyBytes, err := json.Marshal(compiled.ServePayload)
	if err != nil {
		return nil, fmt.Errorf("marshal video payload: %w", err)
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, d.baseURL+"/v1/videos", bytes.NewReader(bodyBytes))
	if err != nil {
		return nil, err
	}
	req.ContentLength = int64(len(bodyBytes))
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+d.apiKey)

	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, fmt.Errorf("POST /v1/videos: %w", err)
	}
	raw, _ := io.ReadAll(resp.Body)
	resp.Body.Close()
	if resp.StatusCode != http.StatusAccepted && resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("POST /v1/videos HTTP %d: %s", resp.StatusCode, strings.TrimSpace(string(raw)))
	}

	var created struct {
		ID string `json:"id"`
	}
	if err := json.Unmarshal(raw, &created); err != nil || created.ID == "" {
		return nil, fmt.Errorf("missing video job id in response: %s", string(raw))
	}
	vidID := created.ID

	// Cancel helper: tries DELETE /v1/videos/{id} first, escalates to procguard restart only if not drained.
	cancelVideo := func() {
		delCtx, delCancel := context.WithTimeout(context.Background(), 3*time.Second)
		defer delCancel()
		delReq, _ := http.NewRequestWithContext(delCtx, http.MethodDelete, d.baseURL+"/v1/videos/"+vidID, nil)
		delReq.Header.Set("Authorization", "Bearer "+d.apiKey)
		delResp, derr := s.httpCli.Do(delReq)
		needRestart := derr != nil
		if delResp != nil {
			_, _ = io.Copy(io.Discard, delResp.Body)
			delResp.Body.Close()
			if delResp.StatusCode == http.StatusConflict || delResp.StatusCode >= 500 {
				needRestart = true
			}
		}
		if needRestart || !s.waitDaemonIdle(d, s.scfg.DrainTimeout) {
			s.restartAfterCancel(d)
		}
	}

	var finalMetrics map[string]any
	if d.hasSSE {
		metrics, done, err := s.streamVideoEvents(ctx, d, vidID, sink)
		if err != nil {
			if ctx.Err() != nil {
				cancelVideo()
				return nil, ctx.Err()
			}
			return nil, err
		}
		if done {
			finalMetrics = metrics
		}
	}
	if finalMetrics == nil {
		metrics, err := s.pollVideoJob(ctx, d, vidID, sink)
		if err != nil {
			if ctx.Err() != nil {
				cancelVideo()
				return nil, ctx.Err()
			}
			return nil, err
		}
		finalMetrics = metrics
	}

	tmpOut := filepath.Join(s.cfg.TmpDir(), jobID+".mp4")
	if err := s.downloadDaemonArtifact(ctx, d, d.baseURL+"/v1/videos/"+vidID+"/content", tmpOut); err != nil {
		return nil, err
	}

	// Reclaim temp artifact inside tela serve immediately.
	delCtx, delCancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer delCancel()
	delReq, _ := http.NewRequestWithContext(delCtx, http.MethodDelete, d.baseURL+"/v1/videos/"+vidID, nil)
	delReq.Header.Set("Authorization", "Bearer "+d.apiKey)
	if dr, derr := s.httpCli.Do(delReq); derr == nil && dr != nil {
		_, _ = io.Copy(io.Discard, dr.Body)
		dr.Body.Close()
	}

	return &ExecOutput{TempOutputPath: tmpOut, Metrics: finalMetrics}, nil
}

type videoStatusPayload struct {
	ID       string         `json:"id"`
	Status   string         `json:"status"`
	Progress int            `json:"progress"`
	Error    *struct{ Message string `json:"message"` } `json:"error"`
	Tela     map[string]any `json:"tela"`
}

func (s *Supervisor) streamVideoEvents(ctx context.Context, d *daemonInstance, vidID string, sink *activeJobSink) (map[string]any, bool, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/v1/videos/"+vidID+"/events", nil)
	if err != nil {
		return nil, false, err
	}
	req.Header.Set("Authorization", "Bearer "+d.apiKey)
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return nil, false, err
	}
	defer resp.Body.Close()
	if resp.StatusCode == http.StatusNotFound {
		return nil, false, nil // fallback to polling
	}
	if resp.StatusCode != http.StatusOK {
		return nil, false, fmt.Errorf("video events HTTP %d", resp.StatusCode)
	}

	scanner := bufio.NewScanner(resp.Body)
	scanner.Buffer(make([]byte, 0, 16*1024), 256*1024)
	for scanner.Scan() {
		line := scanner.Text()
		if !strings.HasPrefix(line, "data:") {
			continue
		}
		var payload videoStatusPayload
		if err := json.Unmarshal([]byte(strings.TrimSpace(strings.TrimPrefix(line, "data:"))), &payload); err != nil {
			continue
		}
		if payload.Progress > 0 {
			sink.emitStage(stageFromProgress(payload.Progress), payload.Progress)
		}
		switch payload.Status {
		case "completed":
			m := payload.Tela
			if m == nil {
				m = map[string]any{}
			}
			return m, true, nil
		case "failed":
			msg := "video render failed"
			if payload.Error != nil && payload.Error.Message != "" {
				msg = payload.Error.Message
			}
			return nil, true, errors.New(msg)
		}
	}
	if ctx.Err() != nil {
		return nil, false, ctx.Err()
	}
	return nil, false, nil
}

func (s *Supervisor) pollVideoJob(ctx context.Context, d *daemonInstance, vidID string, sink *activeJobSink) (map[string]any, error) {
	ticker := time.NewTicker(150 * time.Millisecond)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return nil, ctx.Err()
		case <-ticker.C:
			req, err := http.NewRequestWithContext(ctx, http.MethodGet, d.baseURL+"/v1/videos/"+vidID, nil)
			if err != nil {
				return nil, err
			}
			req.Header.Set("Authorization", "Bearer "+d.apiKey)
			resp, err := s.httpCli.Do(req)
			if err != nil {
				return nil, err
			}
			raw, _ := io.ReadAll(resp.Body)
			resp.Body.Close()
			if resp.StatusCode != http.StatusOK {
				return nil, fmt.Errorf("GET /v1/videos/%s HTTP %d: %s", vidID, resp.StatusCode, strings.TrimSpace(string(raw)))
			}
			var payload videoStatusPayload
			if err := json.Unmarshal(raw, &payload); err != nil {
				continue
			}
			if payload.Progress > 0 {
				sink.emitStage(stageFromProgress(payload.Progress), payload.Progress)
			}
			if payload.Status == "completed" {
				if payload.Tela == nil {
					return map[string]any{}, nil
				}
				return payload.Tela, nil
			}
			if payload.Status == "failed" {
				msg := "video render failed"
				if payload.Error != nil && payload.Error.Message != "" {
					msg = payload.Error.Message
				}
				return nil, errors.New(msg)
			}
		}
	}
}

func (s *Supervisor) downloadDaemonArtifact(ctx context.Context, d *daemonInstance, targetURL, dstPath string) error {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, targetURL, nil)
	if err != nil {
		return err
	}
	req.Header.Set("Authorization", "Bearer "+d.apiKey)
	resp, err := s.httpCli.Do(req)
	if err != nil {
		return fmt.Errorf("download artifact: %w", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return fmt.Errorf("download artifact HTTP %d", resp.StatusCode)
	}
	if err := os.MkdirAll(filepath.Dir(dstPath), 0o755); err != nil {
		return err
	}
	fp, err := os.Create(dstPath)
	if err != nil {
		return err
	}
	_, copyErr := io.Copy(fp, resp.Body)
	closeErr := fp.Close()
	if copyErr != nil {
		_ = os.Remove(dstPath)
		return copyErr
	}
	return closeErr
}

func (s *Supervisor) waitDaemonIdle(d *daemonInstance, timeout time.Duration) bool {
	if timeout <= 0 {
		return false
	}
	deadline := time.Now().Add(timeout)
	for time.Now().Before(deadline) {
		select {
		case <-d.cmd.Done():
			return false
		default:
		}
		hctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
		h, err := s.fetchDaemonHealth(hctx, d)
		cancel()
		if err == nil && h.OK && h.JobsInProgress == 0 {
			return true
		}
		time.Sleep(40 * time.Millisecond)
	}
	return false
}

func (s *Supervisor) drainOrRestartDaemon(d *daemonInstance) {
	if !s.waitDaemonIdle(d, s.scfg.DrainTimeout) {
		s.restartAfterCancel(d)
	}
}

func (s *Supervisor) restartAfterCancel(d *daemonInstance) {
	s.mu.Lock()
	if s.daemon == d {
		s.stopDaemonLocked()
	}
	s.mu.Unlock()
	s.publishState("idle", "", "", "restarted tela serve after cancellation to liberate GPU")
}

// --- Direct CLI Execution (`tela render` / `refmod` / `quantize`) ---

func (s *Supervisor) executeCLI(ctx context.Context, jobID string, compiled *compiler.CompileResult, cb RunCallbacks) (*ExecOutput, error) {
	diag, err := s.base.Diagnose(ctx, false)
	if err != nil {
		return nil, err
	}
	if !diag.TelaFound || diag.TelaBin == "" {
		return nil, errors.New("tela binary not found")
	}

	// Park VRAM on any warm daemon before spawning a CLI subprocess to avoid OOM.
	s.mu.Lock()
	d := s.daemon
	s.mu.Unlock()
	if d != nil {
		if err := s.callDaemonFree(ctx, d); err != nil {
			s.mu.Lock()
			s.stopDaemonLocked()
			s.mu.Unlock()
		}
	}

	args := append([]string(nil), compiled.CLIArgs...)
	tmpOut := filepath.Join(s.cfg.TmpDir(), jobID+compiled.OutputExt)
	if compiled.Mode != "refmod" && compiled.Mode != "quantize" {
		args = append(args, "--metadata", "none", "-o", tmpOut)
	} else {
		tmpOut = "" // refmod writes directly into $TELA_MODELS/refmods/, quantize into its -o target
	}

	cmd := exec.Command(diag.TelaBin, args...)
	env := append(os.Environ(), "NO_COLOR=1")
	if s.cfg.ModelsDir != "" {
		env = append(env, "TELA_MODELS="+s.cfg.ModelsDir)
	}
	cmd.Env = env

	stderrPipe, err := cmd.StderrPipe()
	if err != nil {
		return nil, err
	}
	mc := procguard.Wrap(cmd)
	t0 := time.Now()
	if err := mc.Start(); err != nil {
		return nil, fmt.Errorf("start tela CLI: %w", err)
	}

	sink := &activeJobSink{cb: cb}
	var tailLines []string
	var tailMu sync.Mutex
	stderrDone := make(chan struct{})
	go func() {
		defer close(stderrDone)
		scanner := bufio.NewScanner(stderrPipe)
		scanner.Buffer(make([]byte, 0, 64*1024), 1024*1024)
		scanner.Split(ScanCRLF)
		for scanner.Scan() {
			ev := ParseStderrLine(scanner.Text())
			if ev.Line == "" {
				continue
			}
			tailMu.Lock()
			if len(tailLines) >= 20 {
				tailLines = tailLines[1:]
			}
			tailLines = append(tailLines, ev.Line)
			tailMu.Unlock()
			sink.emitLog(ev.Line)
			if ev.Stage != "" || ev.Progress > 0 {
				sink.emitStage(ev.Stage, ev.Progress)
			}
		}
	}()

	select {
	case <-mc.Done():
		<-stderrDone
		if err := mc.Wait(); err != nil {
			tailMu.Lock()
			msg := strings.Join(tailLines, " | ")
			tailMu.Unlock()
			return nil, fmt.Errorf("tela CLI failed: %w (%s)", err, msg)
		}
	case <-ctx.Done():
		_ = mc.Stop(s.scfg.StopGrace)
		<-stderrDone
		return nil, ctx.Err()
	}

	return &ExecOutput{
		TempOutputPath: tmpOut,
		Metrics: map[string]any{
			"wall_ms": float64(time.Since(t0).Milliseconds()),
		},
	}, nil
}

// --- Mock Execution Simulator ---

func (s *Supervisor) executeMock(ctx context.Context, jobID string, compiled *compiler.CompileResult, cb RunCallbacks) (*ExecOutput, error) {
	t0 := time.Now()
	s.mu.Lock()
	prevHash := s.lastMockProfile
	s.mu.Unlock()

	if compiled.EngineProfileHash != "" && prevHash != compiled.EngineProfileHash {
		s.publishState("switching_profile", compiled.EngineProfileHash, "", "mock switching profile")
		if cb.OnLog != nil {
			cb.OnLog("[tela:mock] profile switch -> " + compiled.EngineProfileHash)
		}
		if err := sleepCtx(ctx, s.scfg.MockStepDelay); err != nil {
			return nil, err
		}
		s.mu.Lock()
		s.lastMockProfile = compiled.EngineProfileHash
		s.mu.Unlock()
		modelName, _ := compiled.ServePayload["model"].(string)
		s.publishState("ready", compiled.EngineProfileHash, modelName, "mock engine warm")
	}

	steps := []struct {
		stage string
		pct   int
		log   string
	}{
		{"encode", 15, "text_encoder prefix=hit (mock)"},
		{"sample", 35, "step 1/4 (mock)"},
		{"sample", 55, "step 2/4 (mock)"},
		{"sample", 72, "step 3/4 (mock)"},
		{"sample", 85, "step 4/4 (mock)"},
		{"decode", 95, "[tela:perf] event=mock_decode_done wall_ms=120"},
	}
	for _, st := range steps {
		if cb.OnStage != nil {
			cb.OnStage(st.stage, st.pct)
		}
		if cb.OnLog != nil {
			cb.OnLog(st.log)
		}
		if err := sleepCtx(ctx, s.scfg.MockStepDelay); err != nil {
			return nil, err
		}
	}

	tmpOut := filepath.Join(s.cfg.TmpDir(), jobID+compiled.OutputExt)
	if err := os.MkdirAll(filepath.Dir(tmpOut), 0o755); err != nil {
		return nil, err
	}

	w, h := compiled.Width, compiled.Height
	if w <= 0 || w > 512 {
		w = 320
	}
	if h <= 0 || h > 512 {
		h = 256
	}

	switch compiled.OutputExt {
	case ".mp4":
		if err := generateMockMP4(ctx, tmpOut, w, h); err != nil {
			// Fallback minimal placeholder bytes if ffmpeg is unavailable in test env.
			if werr := os.WriteFile(tmpOut, []byte("mock-mp4-"+jobID), 0o644); werr != nil {
				return nil, werr
			}
		}
	case ".safetensors":
		if compiled.Mode == "refmod" {
			var outBase, rmLabel, rmConcept string
			for i := 0; i+1 < len(compiled.CLIArgs); i++ {
				switch compiled.CLIArgs[i] {
				case "-o":
					outBase = compiled.CLIArgs[i+1]
				case "--name":
					rmLabel = compiled.CLIArgs[i+1]
				case "--concept":
					rmConcept = compiled.CLIArgs[i+1]
				}
			}
			if outBase == "" {
				outBase = jobID
			}
			if !strings.HasSuffix(strings.ToLower(outBase), ".safetensors") {
				outBase += ".safetensors"
			}
			metaRaw, _ := json.Marshal(map[string]any{
				"label":   rmLabel,
				"kind":    "image",
				"concept": rmConcept,
			})
			hdrRaw, _ := json.Marshal(map[string]any{
				"__metadata__": map[string]string{
					"telaio_mock": "true",
					"refmod_meta": string(metaRaw),
				},
			})
			stBuf := make([]byte, 8+len(hdrRaw))
			binary.LittleEndian.PutUint64(stBuf[:8], uint64(len(hdrRaw)))
			copy(stBuf[8:], hdrRaw)
			rmTarget := filepath.Join(s.cfg.ModelsDir, "refmods", filepath.Base(outBase))
			if err := os.MkdirAll(filepath.Dir(rmTarget), 0o755); err != nil {
				return nil, err
			}
			if err := os.WriteFile(rmTarget, stBuf, 0o644); err != nil {
				return nil, err
			}
			tmpOut = ""
		} else {
			hdrRaw, _ := json.Marshal(map[string]any{"__metadata__": map[string]string{"mock": "true"}})
			stBuf := make([]byte, 8+len(hdrRaw))
			binary.LittleEndian.PutUint64(stBuf[:8], uint64(len(hdrRaw)))
			copy(stBuf[8:], hdrRaw)
			if err := os.WriteFile(tmpOut, stBuf, 0o644); err != nil {
				return nil, err
			}
		}
	default:
		if err := generateMockPNG(tmpOut, w, h, compiled.ResolvedSeed); err != nil {
			return nil, err
		}
	}

	return &ExecOutput{
		TempOutputPath: tmpOut,
		Metrics: map[string]any{
			"wall_ms":   float64(time.Since(t0).Milliseconds()),
			"dit_ms":    85.0,
			"encode_ms": 12.0,
			"decode_ms": 18.0,
			"cache_hit": prevHash == compiled.EngineProfileHash && prevHash != "",
			"mock":      true,
		},
	}, nil
}

func generateMockPNG(path string, w, h int, seed int64) error {
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	shift := int(seed & 0xFF)
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			// Swiss brutalist monochrome dither/grid test pattern.
			v := uint8(14 + ((x+y+shift)/12)%32)
			if x%32 == 0 || y%32 == 0 {
				v = 48
			}
			img.SetRGBA(x, y, color.RGBA{R: v, G: v, B: v + 3, A: 255})
		}
	}
	fp, err := os.Create(path)
	if err != nil {
		return err
	}
	encErr := png.Encode(fp, img)
	closeErr := fp.Close()
	if encErr != nil {
		return encErr
	}
	return closeErr
}

func generateMockMP4(ctx context.Context, path string, w, h int) error {
	ffBin, err := exec.LookPath("ffmpeg")
	if err != nil {
		return err
	}
	fctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	cmd := exec.CommandContext(fctx, ffBin,
		"-y", "-hide_banner", "-loglevel", "error",
		"-f", "lavfi", "-i", fmt.Sprintf("testsrc2=size=%dx%d:rate=24:duration=1", w, h),
		"-f", "lavfi", "-i", "sine=frequency=440:duration=1",
		"-c:v", "libx264", "-pix_fmt", "yuv420p", "-preset", "ultrafast",
		"-c:a", "aac", "-shortest", path,
	)
	mc := procguard.Wrap(cmd)
	if err := mc.Start(); err != nil {
		return err
	}
	return mc.Wait()
}

func allocateLoopbackPort() (int, error) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return 0, err
	}
	port := ln.Addr().(*net.TCPAddr).Port
	_ = ln.Close()
	return port, nil
}

func randomHex(nBytes int) (string, error) {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return "", err
	}
	return hex.EncodeToString(b), nil
}

func writeSecretFile0600(path, content string) error {
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	fp, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0o600)
	if err != nil {
		return err
	}
	_, werr := fp.WriteString(content + "\n")
	cerr := fp.Close()
	if werr != nil {
		_ = os.Remove(path)
		return werr
	}
	return cerr
}

func stageFromProgress(pct int) string {
	switch {
	case pct < 18:
		return "encode"
	case pct < 86:
		return "sample"
	default:
		return "decode"
	}
}

func sleepCtx(ctx context.Context, d time.Duration) error {
	t := time.NewTimer(d)
	defer t.Stop()
	select {
	case <-ctx.Done():
		return ctx.Err()
	case <-t.C:
		return nil
	}
}
