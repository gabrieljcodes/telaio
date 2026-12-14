# `telaio` Architecture

Internal engineering specification for `telaio`'s Go orchestrator, deterministic compiler, hybrid process supervisor, SQLite WAL state store, and React studio frontend.

---

## 1. Core Design Principles

1. **Zero Python in UI Runtime:** Compiled to a single static binary (`CGO_ENABLED=0`) bundling `modernc.org/sqlite` (pure-Go SQLite) and the built React/Vite/Tailwind v4 assets (`//go:embed`) with local `@fontsource/jetbrains-mono` and `@fontsource/inter`.
2. **Single Source of Truth in Go (`internal/compiler`):** No mirrored command generator or geometry validator exists in TypeScript. UI controls debounce `POST /api/v1/jobs/preview` (150 ms with `AbortController`) so live CLI previews, warnings, errors, and VRAM estimates always match actual execution.
3. **Always Async Job Execution (`202 Accepted`):** Every render, edit, upscale, and `EngineProfileHash` daemon restart returns `202 Accepted` immediately and executes in a serialized queue worker, preventing Cloudflare Tunnel 100 s HTTP request timeouts while streaming progress over `/api/v1/events`.

---

## 2. System Topology

```
Browser (React 19 + TS + Zustand + Tailwind v4)
   │
   ├── GET /                          (//go:embed web/dist)
   ├── POST /api/v1/auth/session      (Bearer / X-API-Key -> HMAC-SHA256 HttpOnly cookie)
   ├── GET /api/v1/events             (SSE telemetry, job.progress, job.log, download.*)
   ├── PATCH /api/v1/media/upload/*   (Idempotent 8 MiB chunked upload for files >= 24 MiB)
   ├── GET /api/v1/media/{id}         (206 Partial Content + CSP sandbox + nosniff)
   └── POST /api/v1/jobs              (Async 202 enqueue -> single-GPU worker)
          │
          ▼
internal/engine.QueueManager ──► internal/compiler.Compile() ──► internal/engine.Supervisor
                                                                       │
          ┌────────────────────────────────────────────────────────────┴──────────────────────┐
          ▼                                                                                   ▼
Warm Loopback Daemon                                                               Direct CLI Subcommand
tela serve --allow-local-paths --api-key-file <0600>                               tela render|refmod|quantize|doctor
- Reused when EngineProfileHash matches                                            - Drains/parks warm daemon first
- Sync endpoints (/v1/images/*) stream stderr -> SSE job.log                       - Sidecar .json compatible with --from
- Async endpoint (/v1/videos) consumes GET /v1/videos/{id}/events
```

---

## 3. Deterministic Compiler (`internal/compiler`)

Every submission passes through `Compile()` to produce `CompileResult` containing `EngineProfileHash`, `ExecutionStrategy` (`serve` vs `cli`), HTTP payload or CLI `argv`, human-readable quoted CLI preview, sidecar JSON (`--from`), VRAM estimate, `warnings`, and `errors`:

| Rule | Implemented Behavior |
| :--- | :--- |
| **Zero implicit `default.txt` bleed** | Always emits `--checkpoint`, `--sampler`, `--cfg`, and explicit `--lora <spec>` or `--lora none` (H3 / Viggle). |
| **4-bit LoRA mode enforcement** | Rejects `:fold` and requires `:branch` on 4-bit quantized checkpoints (`*-int4`, `*-nvfp4`). `:fold` is permitted on `INT8` / `BF16`. |
| **Explicit path ordering** | Component flags (`--text-encoder`, `--plato-key`, `--video-vae`, `--video-vae-decode`, `--audio-vae`, `--image-vae`, `--vae`, `--dwd-adapter`) are always emitted strictly **before** `--quant ...`. |
| **Geometry & temporal grids** | Width/height must be `>= 256` and multiples of `32px`. Video frames snap to `tela`'s `17k+5` temporal grid (`22`, `73`, `124`, `243`, ...). |
| **Spark + Window guard** | Automatically forces `--spark-reblock-reuse off` whenever `--window-frames > 0` and `--steps <= 4`. |
| **Dual `--shift` normalization** | Normalizes float/single `--shift` (e.g. `6.0` &rarr; `6/3`) cleanly for dual-stream checkpoints. |
| **Ideogram 4.6 dev invariants** | Enforces `euler`, `cfg=1.0`, rejects `--prompt-neg`, restricts DiT quant to `int8`/`bf16`, emits `--snapback`, warns on H3 `<Picture N>` syntax (prefers natural prose). |
| **Viggle Remake invariants** | Emits `--remake on` and defaults `--pins` (`none,0`) alongside swap/edit knot presets. |
| **Plato Key enforcement** | Requires `--plato-key` when `2B`/`4B`/`8B` Qwen3-VL text encoders target MiniMax-H3. |
| **Binary Capability Gate** | Validates target flags (`HasServeAllowLocalPaths`, `HasIdeogram`, `HasUpscaler`, `HasLatentUpscaler`, `HasPlatoKey`, `HasControlNet`, `HasRefMod`, `HasQuantize`) against `DoctorReport`. |

---

## 4. `EngineProfileHash` & Supervisor Lifecycle (`internal/engine`)

Upstream `tela serve` isolates per-request options from engine-wide `HttpPolicy::deny` flags. `telaio` computes a SHA-256 fingerprint (`EngineProfileHash`) over all startup-bound tokens:

- `--device`, `--models`
- Family & active `--checkpoint` (pinned into hash whenever LoRAs are present so folded LoRAs cannot bleed across checkpoints)
- `--text-encoder`, `--plato-key`, VAEs, `--dwd-adapter`
- All `--quant` pairs (`dit`, `text`, `attn`, `vae-video-enc`, `vae-video-dec`)
- `--vram-budget`, `--ram-budget`, `--gpu-limit`, `--cuda-graph`
- Explicit `--lora` stack

### Daemon Isolation & Crash Safety
- **Loopback Isolation:** Dynamically binds an unused port on `127.0.0.1` (never colliding with user `tela serve` on `:8765`) with a randomly generated `0600` `--api-key-file` deleted on shutdown.
- **Fast-Fail Boot Telemetry:** `stderr` is streamed immediately on spawn; OOM, missing files, or unsupported-flag exits surface their real `stderr` tail before waiting on `/readyz` timeout (`180 s`).
- **Cancellation Escalation:**
  - *Async `/v1/videos`*: issues `DELETE /v1/videos/{id}` before escalating.
  - *Sync `/v1/images/*` & upscales*: cancels request context, awaits short drain window (`2 s` default), and performs controlled daemon restart via `procguard` if CUDA remains busy.
- **Anti-Zombie Guarantees (`internal/procguard`):** Child processes run in Linux `PR_SET_PDEATHSIG` process groups (`-pgid` `SIGTERM`/`SIGKILL`) and Windows Win32 Job Objects (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`).

---

## 5. SQLite Schema (`internal/store`)

Pure-Go `modernc.org/sqlite` opens `<data-dir>/telaio.db` with `WAL`, `foreign_keys=ON`, and busy timeouts:

| Table | Purpose |
| :--- | :--- |
| `settings` | Persisted app configuration (`hf_token`, active state). |
| `media_assets` | Uploaded refs (`kind=upload`), completed renders (`kind=output`), SHA-256, probed `width`, `height`, `frames`, `fps`, `duration_s`, `has_audio`. |
| `jobs` | Queued/active/completed/cancelled jobs, `profile_hash`, `execution_path`, `spec_json`, `cli_command`, `output_media_id`, `compare_media_id`, `metrics_json`. Startup recovery marks interrupted active rows failed cleanly. |
| `recipes` | User-saved presets serialized alongside built-in recipes. |
| `downloads` | Hugging Face download queue, `.part` path, `ETag`, `accept_ranges`, and `chunks_json` byte ranges for resume across restarts. |

---

## 6. Security & Sandbox Controls (`internal/security`, `internal/media`)

- **No Client Filesystem Paths:** All media references in REST requests resolve exclusively by `media_id` inside `data_dir`. Model assets (`checkpoint`, `lora`, `refmod`, `plato_key`, VAEs, ControlNet) pass `ValidateBareAssetName` (rejecting separators, colons, `..`, dot prefixes, and control characters) and `SafeJoinUnderRoot` (verifying symlink targets stay under `$TELA_MODELS` or read-only roots).
- **Magic-Byte Media Probing:** Uploaded images/videos/audio are validated via real file header magic bytes (`internal/media`) and probed with `ffprobe` (pure-Go `image.DecodeConfig` fallback when `ffprobe` is absent).
- **Hardened Serving:** Raw media (`GET /api/v1/media/{id}`) uses `http.ServeContent` (`206 Partial Content`, `ETag`, `HEAD`) with `X-Content-Type-Options: nosniff`, `Referrer-Policy: no-referrer`, and `Content-Security-Policy: default-src 'none'; sandbox`.
- **Token Security:** Bearer / `X-API-Key` validation uses constant-time comparison and mints an `HMAC-SHA256` `HttpOnly`, `SameSite=Lax` cookie (`telaio_session`, `Secure` set behind `TLS` or `X-Forwarded-Proto: https`) so HTML5 `<video>` byte-range requests and SSE `EventSource` never embed secrets in query parameters.
