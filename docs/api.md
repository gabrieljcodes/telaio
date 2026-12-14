# REST & SSE API Reference

All routes except open health/auth endpoints require authentication when `--token` (`TELAIO_TOKEN`) is enabled, via either `Authorization: Bearer <token>`, `X-API-Key: <token>`, or the `HttpOnly` `telaio_session` cookie issued by `POST /api/v1/auth/session`.

---

## 1. Health & Authentication (Open)

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/api/v1/healthz` | Liveness check returning `{"status":"ok","version":"..."}`. |
| `GET` | `/api/v1/auth/check` | Returns `200` (`{"auth_enabled": bool, "authenticated": true}`) or `401` with `WWW-Authenticate: Bearer`. |
| `POST` | `/api/v1/auth/session` | Validates `{"token": "..."}` in JSON body (constant-time) and sets `telaio_session` (`HttpOnly`, `SameSite=Lax`, `Secure` when TLS or `X-Forwarded-Proto: https`). |
| `DELETE` | `/api/v1/auth/session` | Clears `telaio_session` cookie (`Max-Age=-1`). |

---

## 2. Server-Sent Events (`GET /api/v1/events`)

Persistent `text/event-stream` channel protected by `RequireAuth` with periodic `: heartbeat <unix>` proxy keepalives and GPU telemetry ticks when clients are connected.

| Event Type | Trigger & Payload Summary |
| :--- | :--- |
| `telemetry.gpu` | GPU name, `cc`, `vram_used_mb`, `vram_free_mb`, `vram_total_mb`, `ram_avail_mb`, `util_pct`, `temp_c`. |
| `engine.state` | Warm daemon & worker transitions (`idle`, `loading_profile`, `running`, `parking_vram`, `restarting`). |
| `job.queued` | Initial persisted `Job` record on `POST /api/v1/jobs`. |
| `job.progress` | `{"job_id", "progress", "stage", ...}` updates across queue/serve/CLI runs. |
| `job.log` | Real-time `stderr` / `[tela:perf]` telemetry lines (`{"job_id", "line"}`). |
| `job.completed` | Finalized `Job` record with `output_media_id`, optional `compare_media_id`, and `metrics_json`. |
| `job.failed` | Error details on compile failure, engine exit, or interruption recovery. |
| `job.cancelled` | Cancelled `Job` record after `DELETE /v1/videos/{id}` or drain/restart. |
| `download.progress` | Throttled progress updates (`bytes_downloaded`, `bytes_total`, `chunks_json`, `status`). |
| `download.completed` | Completed Hugging Face artifact atomically renamed into `$TELA_MODELS`. |
| `download.failed` | Download failure (`insufficient disk space`, HTTP status, network error). |
| `download.cancelled` | Cancelled download (optionally preserving `.part` file). |

---

## 3. System & Engine Diagnostics

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/api/v1/system/doctor` | Runs/returns cached `SystemDiagnosis`: `tela_version`, `arch_supported`, `capabilities`, `doctor` GPU/host/media report, and merged filesystem `inventory`. |
| `POST` | `/api/v1/system/free` | Triggers `POST /free` on warm `tela serve` (or parks VRAM in `--mock`), returning updated `GPUTelemetry`. |
| `POST` | `/api/v1/system/mock-profile` | In `--mock` mode only, switches profile live (`colab-l4`, `rtx4060`, `rtx5090`, `unsupported-a100`) and emits fresh SSE telemetry. |

---

## 4. Compiler Preview & Async Jobs

| Method | Path | Status | Description |
| :--- | :--- | :--- | :--- |
| `POST` | `/api/v1/jobs/preview` | `200` | Stateless Single-Source-of-Truth validation via `internal/compiler`. Resolves `media_id`s & model assets, returning `CompileResult` (`valid`, `execution_strategy`, `engine_profile_hash`, `cli_command`, `vram_estimate`, `warnings`, `errors`). |
| `POST` | `/api/v1/jobs` | `202` | Validates via compiler (`422` if `compile_invalid`), persists job to SQLite, enqueues on single-GPU worker, and returns `{"job": ..., "compile": ...}`. |
| `GET` | `/api/v1/jobs` | `200` | Lists job history (`?mode=`, `?status=`, `?limit=`, `?offset=`). |
| `GET` | `/api/v1/jobs/{id}` | `200` | Returns single job metadata and resolved asset status. |
| `POST` | `/api/v1/jobs/{id}/cancel` | `200` | Cancels queued or active job (issues `DELETE /v1/videos/{id}` for async video or context cancel + drain/restart for sync jobs). |
| `DELETE` | `/api/v1/jobs/{id}` | `200` | Deletes finished job record (`409 Conflict` if `queued` or `running`). |

---

## 5. Media Uploads, Probing & `206` Streaming

Client uploads `&lt; 32 MiB` (`24 MiB` frontend threshold) use single-shot `POST`; larger assets use resumable `8 MiB` chunks.

| Method | Path | Description |
| :--- | :--- | :--- |
| `POST` | `/api/v1/media/upload` | Single-shot multipart (`file`) or raw body (`X-Filename` / `?filename=`) up to `32 MiB`. Returns `201` with probed `MediaAsset`. |
| `POST` | `/api/v1/media/upload/init` | Starts chunked session (`orig_name`, `total_bytes`, optional `chunk_size`), returning `upload_id`. |
| `PATCH` | `/api/v1/media/upload/{id}` | Idempotent chunk upload keyed by `chunk_index` / byte offset. |
| `POST` | `/api/v1/media/upload/{id}/complete` | Assembles chunks, validates magic bytes, hashes SHA-256, runs `ffprobe`/image probe, stores thumbnail + `MediaAsset` (`201`). |
| `DELETE` | `/api/v1/media/upload/{id}` | Aborts an in-flight chunked session and deletes temp files. |
| `GET` | `/api/v1/media` | Lists registered uploads and outputs (`id`, dimensions, frames, `fps`, `duration_s`, `has_audio`). |
| `GET` | `/api/v1/media/{id}` | Serves media via `http.ServeContent` (`206 Partial Content`, `Accept-Ranges: bytes`, `ETag`, `HEAD`, `X-Content-Type-Options: nosniff`, `CSP: default-src 'none'; sandbox`). |
| `GET` | `/api/v1/media/{id}/thumb` | Serves cached lightweight thumbnail JPEG (`ffmpeg` / Go image resize) for Filmstrip & reference cards. |

---

## 6. Models, Hugging Face Downloader, RefMods & Recipes

| Method | Path | Description |
| :--- | :--- | :--- |
| `GET` | `/api/v1/models` | Returns curated items (`items`), GPU-filtered `SmartBundleView`s (`bundles`), live `free_bytes`, GPU info, and `has_hf_token` boolean (never raw secrets). |
| `PUT` | `/api/v1/settings/hf-token` | Saves gated Hugging Face read token in SQLite (`settings`). |
| `DELETE` | `/api/v1/settings/hf-token` | Deletes stored Hugging Face token. |
| `POST` | `/api/v1/downloads` | Starts single item (`item_id`) or bundle (`bundle_id`) download with disk headroom preflight (`512 MiB` safety reserve) and parallel range requests (4–8 connections). |
| `GET` | `/api/v1/downloads` | Lists active, completed, failed, and cancelled download rows. |
| `POST` | `/api/v1/downloads/{id}/cancel` | Cancels an active download cleanly. |
| `GET` | `/api/v1/refmods` | Scans `$TELA_MODELS/refmods/` + extra roots, decoding `.safetensors` header JSON (`__metadata__.refmod_meta`) in pure Go. |
| `POST` | `/api/v1/refmods` | Compiles and enqueues a `tela refmod` bake job (`202 Accepted`) from an uploaded `media_id`. |
| `GET` | `/api/v1/recipes` | Lists built-in + custom SQLite recipes. |
| `POST` | `/api/v1/recipes` | Saves a custom parameter preset (`name`, `mode`, `params_json`). |
| `DELETE` | `/api/v1/recipes/{id}` | Deletes a custom preset (`403` / `404` for protected built-ins). |
