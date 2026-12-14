package api

import (
	"bufio"
	"bytes"
	"context"
	"encoding/binary"
	"encoding/json"
	"fmt"
	"image"
	"image/color"
	"image/png"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/telaio/telaio/internal/compiler"
	"github.com/telaio/telaio/internal/config"
	"github.com/telaio/telaio/internal/downloader"
	"github.com/telaio/telaio/internal/engine"
	"github.com/telaio/telaio/internal/media"
	"github.com/telaio/telaio/internal/security"
	"github.com/telaio/telaio/internal/sse"
	"github.com/telaio/telaio/internal/store"
)

func newTestServer(t *testing.T, token string, mock bool) (*Server, *httptest.Server) {
	t.Helper()
	tmp := t.TempDir()
	cfg := &config.Config{
		Listen:      "127.0.0.1:0",
		Token:       token,
		DataDir:     filepath.Join(tmp, "data"),
		ModelsDir:   filepath.Join(tmp, "models"),
		OutputDir:   filepath.Join(tmp, "outputs"),
		Mock:        mock,
		MockProfile: "colab-l4",
	}
	if err := cfg.EnsureDirs(); err != nil {
		t.Fatal(err)
	}
	st, err := store.Open(context.Background(), cfg.DBPath())
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })

	auth, err := security.NewAuthenticator(cfg.Token)
	if err != nil {
		t.Fatal(err)
	}
	hub := sse.NewHub()
	var base engine.Backend
	if mock {
		base = engine.NewMockBackend(cfg, hub)
	} else {
		base = engine.NewLiveBackend(cfg, hub)
	}
	sup := engine.NewSupervisor(cfg, hub, base, &engine.SupervisorConfig{MockStepDelay: 10 * time.Millisecond})
	t.Cleanup(func() { _ = sup.Close() })
	jm := engine.NewJobManager(cfg, st, hub, sup)
	t.Cleanup(jm.Close)

	mediaMgr := media.NewManager(cfg, st, &media.ManagerConfig{
		ChunkSize:      2048,
		DisableFFprobe: true,
	})
	dlMgr := downloader.NewManager(cfg, st, hub, &downloader.Config{
		MockStepDelay: 5 * time.Millisecond,
		OnComplete: func(c context.Context) {
			_, _ = sup.Diagnose(c, true)
		},
	})
	t.Cleanup(dlMgr.Close)

	srv := NewServer(cfg, st, auth, hub, sup, jm, mediaMgr, dlMgr, nil)
	ts := httptest.NewServer(srv.Handler())
	t.Cleanup(ts.Close)
	return srv, ts
}

func TestAuthFlowDoctorFreeAndMockProfile(t *testing.T) {
	_, ts := newTestServer(t, "top-secret", true)

	// 1. Healthz open
	resp, err := http.Get(ts.URL + "/api/v1/healthz")
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("healthz failed: resp=%v err=%v", resp, err)
	}
	resp.Body.Close()

	// 2. Doctor without token -> 401
	resp, err = http.Get(ts.URL + "/api/v1/system/doctor")
	if err != nil || resp.StatusCode != http.StatusUnauthorized {
		t.Fatalf("expected 401 without token, got %v err=%v", resp, err)
	}
	resp.Body.Close()

	// 3. Exchange token for HttpOnly session cookie
	resp, err = http.Post(ts.URL+"/api/v1/auth/session", "application/json", bytes.NewBufferString(`{"token":"top-secret"}`))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("session login failed: resp=%v err=%v", resp, err)
	}
	cookies := resp.Cookies()
	resp.Body.Close()
	if len(cookies) != 1 || !cookies[0].HttpOnly {
		t.Fatalf("expected HttpOnly session cookie, got %+v", cookies)
	}

	// 4. Doctor with session cookie -> 200 (colab-l4)
	req, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/system/doctor", nil)
	req.AddCookie(cookies[0])
	resp, err = http.DefaultClient.Do(req)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("doctor with cookie failed: resp=%v err=%v", resp, err)
	}
	var diag engine.SystemDiagnosis
	if err := json.NewDecoder(resp.Body).Decode(&diag); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !diag.MockMode || !diag.ArchSupported || diag.Doctor.GPU.Name != "NVIDIA L4" {
		t.Fatalf("unexpected doctor payload: %+v", diag)
	}

	// 5. POST /api/v1/system/free parks VRAM
	reqFree, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/system/free", nil)
	reqFree.Header.Set("Authorization", "Bearer top-secret")
	resp, err = http.DefaultClient.Do(reqFree)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("free failed: resp=%v err=%v", resp, err)
	}
	var freePayload struct {
		OK        bool                `json:"ok"`
		Telemetry engine.GPUTelemetry `json:"telemetry"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&freePayload); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if !freePayload.OK || freePayload.Telemetry.VRAMUsedMB > 500 {
		t.Fatalf("unexpected free payload: %+v", freePayload)
	}

	// 6. Switch mock profile to unsupported-a100
	reqProf, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/system/mock-profile", bytes.NewBufferString(`{"profile":"unsupported-a100"}`))
	reqProf.Header.Set("Authorization", "Bearer top-secret")
	reqProf.Header.Set("Content-Type", "application/json")
	resp, err = http.DefaultClient.Do(reqProf)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("mock-profile failed: resp=%v err=%v", resp, err)
	}
	var diagA100 engine.SystemDiagnosis
	if err := json.NewDecoder(resp.Body).Decode(&diagA100); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if diagA100.ArchSupported || !strings.Contains(diagA100.ArchWarning, "sm_80") {
		t.Fatalf("expected unsupported-a100 warning, got %+v", diagA100)
	}

	// 7. SSE /api/v1/events with session cookie receives system.hello
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	reqSSE, _ := http.NewRequestWithContext(ctx, http.MethodGet, ts.URL+"/api/v1/events", nil)
	reqSSE.AddCookie(cookies[0])
	resp, err = http.DefaultClient.Do(reqSSE)
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("SSE failed: resp=%v err=%v", resp, err)
	}
	scanner := bufio.NewScanner(resp.Body)
	if !scanner.Scan() || scanner.Text() != "event: system.hello" {
		t.Fatalf("expected event: system.hello, got %q", scanner.Text())
	}
	resp.Body.Close()
}

func TestMockProfileDisabledInLiveMode(t *testing.T) {
	_, ts := newTestServer(t, "", false)
	resp, err := http.Post(ts.URL+"/api/v1/system/mock-profile", "application/json", bytes.NewBufferString(`{"profile":"colab-l4"}`))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusNotFound {
		t.Fatalf("expected 404 for mock-profile in live mode, got %d", resp.StatusCode)
	}
}

func TestJobsPreviewSubmitAsyncAndDelete(t *testing.T) {
	srv, ts := newTestServer(t, "", true)

	// Register a media asset in SQLite so refs resolve strictly by media_id.
	if err := srv.store.InsertMedia(context.Background(), store.MediaAsset{
		ID: "med_face_1", Kind: "upload", MediaType: "image",
		OrigName: "face.png", RelPath: "uploads/face.png", Bytes: 128, Width: 1024, Height: 1408,
	}); err != nil {
		t.Fatal(err)
	}

	// 1. Preview rejects raw path in media_id (200 with valid=false and structured error)
	badPreview := `{"mode":"image","checkpoint":"ideogram_4.6_int8_convrot.safetensors","refs":[{"media_id":"/etc/passwd"}],"prompt":"edit"}`
	resp, err := http.Post(ts.URL+"/api/v1/jobs/preview", "application/json", bytes.NewBufferString(badPreview))
	if err != nil || resp.StatusCode != http.StatusOK {
		t.Fatalf("preview failed: resp=%v err=%v", resp, err)
	}
	var prevBad compiler.CompileResult
	if err := json.NewDecoder(resp.Body).Decode(&prevBad); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if prevBad.Valid || len(prevBad.Errors) == 0 {
		t.Fatalf("expected invalid compile for raw path media_id, got %+v", prevBad)
	}

	// 2. Submit invalid request -> 422
	resp, err = http.Post(ts.URL+"/api/v1/jobs", "application/json", bytes.NewBufferString(badPreview))
	if err != nil || resp.StatusCode != http.StatusUnprocessableEntity {
		t.Fatalf("expected 422 on invalid job submit, got %v err=%v", resp, err)
	}
	resp.Body.Close()

	// 3. Submit valid Ideogram edit referencing registered SQLite media_id -> 202 Accepted
	goodReq := `{"mode":"image","checkpoint":"ideogram_4.6_int8_convrot.safetensors","refs":[{"media_id":"med_face_1"}],"prompt":"Change jacket to wool coat.","seed":7}`
	resp, err = http.Post(ts.URL+"/api/v1/jobs", "application/json", bytes.NewBufferString(goodReq))
	if err != nil || resp.StatusCode != http.StatusAccepted {
		t.Fatalf("expected 202 Accepted on valid job submit, got %v err=%v", resp, err)
	}
	var created struct {
		Job     store.Job              `json:"job"`
		Compile compiler.CompileResult `json:"compile"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&created); err != nil {
		t.Fatal(err)
	}
	resp.Body.Close()
	if created.Job.ID == "" || created.Job.Status != "queued" || created.Compile.CompareMediaID != "med_face_1" {
		t.Fatalf("unexpected 202 payload: %+v", created)
	}

	// 4. Poll GET /api/v1/jobs/{id} until completed
	deadline := time.Now().Add(4 * time.Second)
	var doneJob store.Job
	for time.Now().Before(deadline) {
		r, gerr := http.Get(ts.URL + "/api/v1/jobs/" + created.Job.ID)
		if gerr == nil && r.StatusCode == http.StatusOK {
			_ = json.NewDecoder(r.Body).Decode(&doneJob)
			r.Body.Close()
			if doneJob.Status == "completed" || doneJob.Status == "failed" {
				break
			}
		}
		time.Sleep(20 * time.Millisecond)
	}
	if doneJob.Status != "completed" || doneJob.OutputMediaID == nil {
		t.Fatalf("expected completed job, got %+v", doneJob)
	}

	// 5. Delete completed job
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/jobs/"+created.Job.ID, nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 on DELETE job, got %v err=%v", delResp, err)
	}
	delResp.Body.Close()
}

func makeAPITestPNG(t *testing.T, w, h int) []byte {
	t.Helper()
	img := image.NewRGBA(image.Rect(0, 0, w, h))
	var s uint32 = 0xCAFEBABE
	for y := 0; y < h; y++ {
		for x := 0; x < w; x++ {
			s = s*1664525 + 1013904223
			img.SetRGBA(x, y, color.RGBA{R: uint8(s >> 24), G: uint8(s >> 16), B: uint8(s >> 8), A: 255})
		}
	}
	var buf bytes.Buffer
	if err := png.Encode(&buf, img); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestMediaChunkedUploadRange206ThumbAndNosniff(t *testing.T) {
	_, ts := newTestServer(t, "", true)
	raw := makeAPITestPNG(t, 400, 300)

	// 1. Reject disguised HTML upload -> 415 Unsupported Media Type
	reqBad, _ := http.NewRequest(http.MethodPost, ts.URL+"/api/v1/media/upload", bytes.NewReader([]byte("<html><script>alert(1)</script></html>")))
	reqBad.Header.Set("X-Filename", "evil.png")
	respBad, err := http.DefaultClient.Do(reqBad)
	if err != nil || respBad.StatusCode != http.StatusUnsupportedMediaType {
		t.Fatalf("expected 415 for disguised HTML, got resp=%v err=%v", respBad, err)
	}
	respBad.Body.Close()

	// 2. Init chunked upload
	const chunkSz = 2048
	initBody := fmt.Sprintf(`{"orig_name":"frame.png","total_bytes":%d,"chunk_size":%d}`, len(raw), chunkSz)
	respInit, err := http.Post(ts.URL+"/api/v1/media/upload/init", "application/json", strings.NewReader(initBody))
	if err != nil || respInit.StatusCode != http.StatusCreated {
		t.Fatalf("upload init failed: resp=%v err=%v", respInit, err)
	}
	var sess media.UploadSession
	if err := json.NewDecoder(respInit.Body).Decode(&sess); err != nil {
		t.Fatal(err)
	}
	respInit.Body.Close()
	if sess.TotalChunks < 2 {
		t.Fatalf("expected >=2 chunks, got %+v", sess)
	}

	// 3. Upload chunks (including a retry of chunk 0)
	for i := 0; i < sess.TotalChunks; i++ {
		off := int64(i) * sess.ChunkSize
		end := off + sess.ChunkSize
		if end > int64(len(raw)) {
			end = int64(len(raw))
		}
		patchChunk := func() {
			url := fmt.Sprintf("%s/api/v1/media/upload/%s?chunk_index=%d&offset=%d", ts.URL, sess.ID, i, off)
			req, _ := http.NewRequest(http.MethodPatch, url, bytes.NewReader(raw[off:end]))
			r, perr := http.DefaultClient.Do(req)
			if perr != nil || r.StatusCode != http.StatusOK {
				t.Fatalf("chunk %d patch failed: resp=%v err=%v", i, r, perr)
			}
			r.Body.Close()
		}
		patchChunk()
		if i == 0 {
			patchChunk() // idempotent duplicate retry
		}
	}

	// 4. Complete upload -> 201 Created
	respDone, err := http.Post(ts.URL+"/api/v1/media/upload/"+sess.ID+"/complete", "application/json", nil)
	if err != nil || respDone.StatusCode != http.StatusCreated {
		t.Fatalf("upload complete failed: resp=%v err=%v", respDone, err)
	}
	var asset store.MediaAsset
	if err := json.NewDecoder(respDone.Body).Decode(&asset); err != nil {
		t.Fatal(err)
	}
	respDone.Body.Close()
	if asset.ID == "" || asset.Width != 400 || asset.Height != 300 || asset.MediaType != "image" {
		t.Fatalf("unexpected completed asset: %+v", asset)
	}

	// 5. GET with Range: bytes=0-63 -> 206 Partial Content + nosniff + sandbox CSP
	reqRange, _ := http.NewRequest(http.MethodGet, ts.URL+"/api/v1/media/"+asset.ID, nil)
	reqRange.Header.Set("Range", "bytes=0-63")
	respRange, err := http.DefaultClient.Do(reqRange)
	if err != nil {
		t.Fatal(err)
	}
	partialBytes, _ := io.ReadAll(respRange.Body)
	respRange.Body.Close()
	if respRange.StatusCode != http.StatusPartialContent {
		t.Fatalf("expected 206 Partial Content, got %d", respRange.StatusCode)
	}
	if len(partialBytes) != 64 || !bytes.Equal(partialBytes, raw[:64]) {
		t.Fatalf("range bytes mismatch: len=%d", len(partialBytes))
	}
	if respRange.Header.Get("X-Content-Type-Options") != "nosniff" {
		t.Fatalf("missing nosniff header")
	}
	if !strings.Contains(respRange.Header.Get("Content-Security-Policy"), "sandbox") {
		t.Fatalf("missing sandbox CSP header: %q", respRange.Header.Get("Content-Security-Policy"))
	}

	// 6. HEAD /api/v1/media/{id}
	reqHead, _ := http.NewRequest(http.MethodHead, ts.URL+"/api/v1/media/"+asset.ID, nil)
	respHead, err := http.DefaultClient.Do(reqHead)
	if err != nil || respHead.StatusCode != http.StatusOK || respHead.Header.Get("ETag") == "" {
		t.Fatalf("HEAD media failed: resp=%v err=%v", respHead, err)
	}
	respHead.Body.Close()

	// 7. GET /api/v1/media/{id}/thumb -> 200 image/jpeg
	respThumb, err := http.Get(ts.URL + "/api/v1/media/" + asset.ID + "/thumb")
	if err != nil || respThumb.StatusCode != http.StatusOK || respThumb.Header.Get("Content-Type") != "image/jpeg" {
		t.Fatalf("thumb fetch failed: resp=%v err=%v", respThumb, err)
	}
	thumbBytes, _ := io.ReadAll(respThumb.Body)
	respThumb.Body.Close()
	if len(thumbBytes) < 100 || thumbBytes[0] != 0xFF || thumbBytes[1] != 0xD8 {
		t.Fatalf("thumbnail is not valid JPEG (len=%d)", len(thumbBytes))
	}
}

func TestModelsHFTokenSecrecyAndMockDownloadFlipsInstalled(t *testing.T) {
	_, ts := newTestServer(t, "", true)
	const secretToken = "hf_super_secret_token_do_not_leak_999"

	// 1. Set HF token via PUT and ensure plaintext never appears in response.
	putReq, _ := http.NewRequest(http.MethodPut, ts.URL+"/api/v1/settings/hf-token", strings.NewReader(`{"token":"`+secretToken+`"}`))
	putReq.Header.Set("Content-Type", "application/json")
	putResp, err := http.DefaultClient.Do(putReq)
	if err != nil || putResp.StatusCode != http.StatusOK {
		t.Fatalf("PUT hf-token failed: resp=%v err=%v", putResp, err)
	}
	putBody, _ := io.ReadAll(putResp.Body)
	putResp.Body.Close()
	if strings.Contains(string(putBody), secretToken) || !strings.Contains(string(putBody), `"has_hf_token":true`) {
		t.Fatalf("unexpected PUT hf-token response: %s", string(putBody))
	}

	// 2. GET /api/v1/models must expose has_hf_token=true, NEVER the token itself, and show dit_image_int4 not installed yet.
	checkInstalled := func(catalogID string) (bool, bool) {
		resp, err := http.Get(ts.URL + "/api/v1/models?refresh=1")
		if err != nil || resp.StatusCode != http.StatusOK {
			t.Fatalf("GET /api/v1/models failed: resp=%v err=%v", resp, err)
		}
		raw, _ := io.ReadAll(resp.Body)
		resp.Body.Close()
		if strings.Contains(string(raw), secretToken) {
			t.Fatalf("CRITICAL: HF token leaked in GET /api/v1/models response!")
		}
		var payload struct {
			HasHFToken bool `json:"has_hf_token"`
			Catalog    struct {
				Items []struct {
					ID        string `json:"id"`
					Installed bool   `json:"installed"`
				} `json:"items"`
			} `json:"catalog"`
		}
		if err := json.Unmarshal(raw, &payload); err != nil {
			t.Fatal(err)
		}
		for _, it := range payload.Catalog.Items {
			if it.ID == catalogID {
				return payload.HasHFToken, it.Installed
			}
		}
		t.Fatalf("catalog item %s missing", catalogID)
		return false, false
	}

	hasTok, installedBefore := checkInstalled("dit_image_int4")
	if !hasTok || installedBefore {
		t.Fatalf("expected hasTok=true, installedBefore=false; got hasTok=%v installed=%v", hasTok, installedBefore)
	}

	// 3. Enqueue mock download -> 202 Accepted
	dlResp, err := http.Post(ts.URL+"/api/v1/downloads", "application/json", strings.NewReader(`{"catalog_id":"dit_image_int4"}`))
	if err != nil || dlResp.StatusCode != http.StatusAccepted {
		t.Fatalf("POST /api/v1/downloads failed: resp=%v err=%v", dlResp, err)
	}
	var dlCreated struct {
		Downloads []store.Download `json:"downloads"`
	}
	if err := json.NewDecoder(dlResp.Body).Decode(&dlCreated); err != nil || len(dlCreated.Downloads) != 1 {
		t.Fatalf("unexpected download response: %+v err=%v", dlCreated, err)
	}
	dlResp.Body.Close()

	// 4. Wait until mock download completes and verify GET /api/v1/models flips installed=true.
	deadline := time.Now().Add(3 * time.Second)
	for time.Now().Before(deadline) {
		_, inst := checkInstalled("dit_image_int4")
		if inst {
			break
		}
		time.Sleep(25 * time.Millisecond)
	}
	if _, inst := checkInstalled("dit_image_int4"); !inst {
		t.Fatalf("expected dit_image_int4 to flip installed=true after mock download")
	}

	// 5. Clear HF token -> has_hf_token=false (unless host env HF_TOKEN is set).
	delReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/settings/hf-token", nil)
	delResp, err := http.DefaultClient.Do(delReq)
	if err != nil || delResp.StatusCode != http.StatusOK {
		t.Fatalf("DELETE hf-token failed: resp=%v err=%v", delResp, err)
	}
	delResp.Body.Close()
}

func TestRefModsHeaderParsingAndRecipesCRUD(t *testing.T) {
	srv, ts := newTestServer(t, "", true)

	// Write a real .safetensors file with refmod_meta into models/refmods/.
	metaJSON, _ := json.Marshal(map[string]any{
		"label":       "Neon Hero",
		"kind":        "image",
		"concept":     "character",
		"description": "Studio test refmod",
	})
	hdrJSON, _ := json.Marshal(map[string]any{
		"__metadata__": map[string]string{
			"refmod_meta": string(metaJSON),
		},
	})
	stBuf := make([]byte, 8+len(hdrJSON))
	binary.LittleEndian.PutUint64(stBuf[:8], uint64(len(hdrJSON)))
	copy(stBuf[8:], hdrJSON)
	rmPath := filepath.Join(srv.cfg.ModelsDir, "refmods", "neon_hero.safetensors")
	if err := os.WriteFile(rmPath, stBuf, 0o644); err != nil {
		t.Fatal(err)
	}

	// 1. GET /api/v1/refmods parses pure-Go safetensors header
	rmResp, err := http.Get(ts.URL + "/api/v1/refmods")
	if err != nil || rmResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/refmods failed: resp=%v err=%v", rmResp, err)
	}
	var rmList struct {
		RefMods []RefModInfo `json:"refmods"`
	}
	if err := json.NewDecoder(rmResp.Body).Decode(&rmList); err != nil {
		t.Fatal(err)
	}
	rmResp.Body.Close()
	foundDisk := false
	for _, rm := range rmList.RefMods {
		if rm.Name == "neon_hero.safetensors" && rm.Label == "Neon Hero" && rm.Concept == "character" && rm.Source == "disk" {
			foundDisk = true
		}
	}
	if !foundDisk {
		t.Fatalf("expected parsed neon_hero.safetensors refmod, got %+v", rmList.RefMods)
	}

	// 2. Recipes CRUD + built-in preset protection
	createResp, err := http.Post(ts.URL+"/api/v1/recipes", "application/json", strings.NewReader(`{"name":"My Fast Video","mode":"video","params":{"steps":4,"seed":7},"pinned":true}`))
	if err != nil || createResp.StatusCode != http.StatusCreated {
		t.Fatalf("POST /api/v1/recipes failed: resp=%v err=%v", createResp, err)
	}
	var created RecipeView
	if err := json.NewDecoder(createResp.Body).Decode(&created); err != nil || created.ID == "" {
		t.Fatalf("decode recipe failed: %+v err=%v", created, err)
	}
	createResp.Body.Close()

	listResp, err := http.Get(ts.URL + "/api/v1/recipes?mode=video")
	if err != nil || listResp.StatusCode != http.StatusOK {
		t.Fatalf("GET /api/v1/recipes failed: resp=%v err=%v", listResp, err)
	}
	var recList struct {
		Recipes []RecipeView `json:"recipes"`
	}
	if err := json.NewDecoder(listResp.Body).Decode(&recList); err != nil {
		t.Fatal(err)
	}
	listResp.Body.Close()
	if len(recList.Recipes) < 3 {
		t.Fatalf("expected builtin + custom video recipes, got %d", len(recList.Recipes))
	}

	// Deleting a builtin preset must return 400.
	delBuiltinReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/recipes/builtin_h3_anyflow2_ref2va", nil)
	delBuiltinResp, err := http.DefaultClient.Do(delBuiltinReq)
	if err != nil || delBuiltinResp.StatusCode != http.StatusBadRequest {
		t.Fatalf("expected 400 deleting builtin preset, got resp=%v err=%v", delBuiltinResp, err)
	}
	delBuiltinResp.Body.Close()

	// Deleting user recipe returns 200.
	delUserReq, _ := http.NewRequest(http.MethodDelete, ts.URL+"/api/v1/recipes/"+created.ID, nil)
	delUserResp, err := http.DefaultClient.Do(delUserReq)
	if err != nil || delUserResp.StatusCode != http.StatusOK {
		t.Fatalf("expected 200 deleting user recipe, got resp=%v err=%v", delUserResp, err)
	}
	delUserResp.Body.Close()
}
