package store

import (
	"context"
	"path/filepath"
	"strings"
	"testing"
)

func TestSQLitePragmasAndCRUD(t *testing.T) {
	ctx := context.Background()
	dbPath := filepath.Join(t.TempDir(), "db", "telaio.db")
	st, err := Open(ctx, dbPath)
	if err != nil {
		t.Fatalf("Open failed: %v", err)
	}
	defer st.Close()

	// Verify WAL and foreign_keys PRAGMAs are active on the connection.
	var journalMode string
	if err := st.DB().QueryRowContext(ctx, `PRAGMA journal_mode;`).Scan(&journalMode); err != nil {
		t.Fatalf("PRAGMA journal_mode failed: %v", err)
	}
	if strings.ToLower(journalMode) != "wal" {
		t.Fatalf("expected WAL journal_mode, got %q", journalMode)
	}
	var fk int
	if err := st.DB().QueryRowContext(ctx, `PRAGMA foreign_keys;`).Scan(&fk); err != nil {
		t.Fatalf("PRAGMA foreign_keys failed: %v", err)
	}
	if fk != 1 {
		t.Fatalf("expected foreign_keys=1, got %d", fk)
	}

	// Settings CRUD
	if err := st.SetSetting(ctx, "default_vram_budget", `"12gb"`); err != nil {
		t.Fatalf("SetSetting failed: %v", err)
	}
	val, err := st.GetSetting(ctx, "default_vram_budget")
	if err != nil || val != `"12gb"` {
		t.Fatalf("GetSetting unexpected: val=%q err=%v", val, err)
	}

	// Media + Job FK + ON DELETE SET NULL
	mediaIn := MediaAsset{
		ID: "med_in", Kind: "upload", MediaType: "video", OrigName: "guide.mp4",
		RelPath: "uploads/guide.mp4", Bytes: 1024, Width: 736, Height: 1312, Frames: 73, FPS: 24, HasAudio: true,
	}
	mediaOut := MediaAsset{
		ID: "med_out", Kind: "output", MediaType: "video", OrigName: "swap.mp4",
		RelPath: "outputs/swap.mp4", Bytes: 2048, Width: 736, Height: 1312, Frames: 73, FPS: 24, HasAudio: true,
	}
	if err := st.InsertMedia(ctx, mediaIn); err != nil {
		t.Fatalf("InsertMedia in: %v", err)
	}
	if err := st.InsertMedia(ctx, mediaOut); err != nil {
		t.Fatalf("InsertMedia out: %v", err)
	}

	cmpID := mediaIn.ID
	outID := mediaOut.ID
	job := Job{
		ID: "job_1", Mode: "swap", Status: "running", Progress: 45, Stage: "sample",
		ProfileHash: "prof_abc", ExecutionPath: "serve",
		SpecJSON: `{"prompt":"test"}`, CLICommand: "tela render ...",
		CompareMediaID: &cmpID,
	}
	if err := st.InsertJob(ctx, job); err != nil {
		t.Fatalf("InsertJob: %v", err)
	}
	if err := st.CompleteJob(ctx, job.ID, &outID, `{"wall_ms":4200}`); err != nil {
		t.Fatalf("CompleteJob: %v", err)
	}

	gotJob, err := st.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob: %v", err)
	}
	if gotJob.Status != "completed" || gotJob.Progress != 100 || gotJob.OutputMediaID == nil || *gotJob.OutputMediaID != outID {
		t.Fatalf("unexpected completed job: %+v", gotJob)
	}

	// Deleting mediaOut must null out output_media_id via ON DELETE SET NULL.
	if err := st.DeleteMedia(ctx, mediaOut.ID); err != nil {
		t.Fatalf("DeleteMedia: %v", err)
	}
	gotJob, err = st.GetJob(ctx, job.ID)
	if err != nil {
		t.Fatalf("GetJob after media delete: %v", err)
	}
	if gotJob.OutputMediaID != nil {
		t.Fatalf("expected OutputMediaID to be nil after ON DELETE SET NULL, got %v", *gotJob.OutputMediaID)
	}

	// RecoverInterruptedJobs
	runningJob := Job{
		ID: "job_2", Mode: "video", Status: "running", Progress: 12, Stage: "encode",
		SpecJSON: `{}`, CLICommand: "tela render ...",
	}
	if err := st.InsertJob(ctx, runningJob); err != nil {
		t.Fatalf("InsertJob running: %v", err)
	}
	n, err := st.RecoverInterruptedJobs(ctx)
	if err != nil || n != 1 {
		t.Fatalf("expected 1 recovered job, got n=%d err=%v", n, err)
	}
	got2, err := st.GetJob(ctx, "job_2")
	if err != nil || got2.Status != "failed" || !strings.Contains(got2.ErrorMsg, "interrupted") {
		t.Fatalf("unexpected recovered job: %+v err=%v", got2, err)
	}

	// Recipes CRUD
	if err := st.UpsertRecipe(ctx, Recipe{ID: "rec_1", Name: "AnyFlow2 4-step", Mode: "video", ParamsJSON: `{"steps":4}`, Pinned: true}); err != nil {
		t.Fatalf("UpsertRecipe: %v", err)
	}
	recs, err := st.ListRecipes(ctx, "video")
	if err != nil || len(recs) != 1 || !recs[0].Pinned {
		t.Fatalf("ListRecipes unexpected: %+v err=%v", recs, err)
	}

	// Downloads CRUD with multi-connection range metadata
	dl := Download{
		ID: "dl_1", CatalogID: "dit_ref2va_int4", HFRepo: "sfumato-ai/MiniMax-H3-INT4",
		HFPath: "dit/minimax-h3-ref2va-int4.safetensors", TargetPath: "/models/diffusion_models/minimax-h3-ref2va-int4.safetensors",
		PartPath: "/models/diffusion_models/minimax-h3-ref2va-int4.safetensors.part", Status: "downloading",
	}
	if err := st.InsertDownload(ctx, dl); err != nil {
		t.Fatalf("InsertDownload: %v", err)
	}
	if err := st.UpdateDownloadProgress(ctx, dl.ID, 5120, 10240, `"etag123"`, true, `[{"start":0,"end":5119,"done":true}]`); err != nil {
		t.Fatalf("UpdateDownloadProgress: %v", err)
	}
	gotDL, err := st.GetDownload(ctx, dl.ID)
	if err != nil || !gotDL.AcceptRanges || gotDL.ETag != `"etag123"` || gotDL.BytesDownloaded != 5120 {
		t.Fatalf("GetDownload unexpected: %+v err=%v", gotDL, err)
	}
}
