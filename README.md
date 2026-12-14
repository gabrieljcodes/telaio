<p align="center">
  <picture>
    <source media="(prefers-color-scheme: dark)" srcset="docs/assets/telaio-banner-dark.png">
    <source media="(prefers-color-scheme: light)" srcset="docs/assets/telaio-banner-light.png">
    <img alt="telaio: Bare-metal WebUI and hybrid process supervisor for sfumato-ai/tela" src="docs/assets/telaio-banner-dark.png" width="100%">
  </picture>
</p>

<h3 align="center">
Zero-Python, single-binary WebUI and hybrid process supervisor for <code>sfumato-ai/tela</code> — built for local Linux/Windows workstations and tunneled cloud GPUs.
</h3>

<p align="center">
  <img src="https://img.shields.io/badge/license-AGPL--3.0-16161A?style=flat-square&labelColor=09090B" alt="GNU AGPL-3.0 License">
  <img src="https://img.shields.io/badge/binary-~13%20MB%20static-16161A?style=flat-square&labelColor=09090B" alt="Single ~13 MB static binary">
  <img src="https://img.shields.io/badge/stack-Go%20%2B%20React%20%2B%20SQLite-16161A?style=flat-square&labelColor=09090B" alt="Go + React + SQLite">
  <img src="https://img.shields.io/badge/cuda-sm__86%20%C2%B7%20sm__89%20%C2%B7%20sm__120%2B-16161A?style=flat-square&labelColor=09090B" alt="Supported CUDA architectures sm_86, sm_89, sm_120+">
</p>

<p align="center">
| <a href="#why-telaio"><b>Why telaio</b></a> | <a href="#interface"><b>Interface</b></a> | <a href="#architecture"><b>Architecture</b></a> | <a href="#cloud--colab"><b>Cloud &amp; Colab</b></a> | <a href="#quickstart"><b>Quickstart</b></a> | <a href="#cli--env"><b>CLI &amp; Env</b></a> | <a href="#security"><b>Security</b></a> | <a href="#license"><b>License</b></a> |
</p>

> [!IMPORTANT]
> **Hardware &amp; GPU Support (`sfumato-ai/tela` constraint):** `telaio` delegates CUDA inference to your installed `tela` binary, which supports **NVIDIA Ampere (`sm_86`, RTX 30xx), Ada Lovelace (`sm_89`, RTX 40xx / Google Colab L4 / L40S), and Blackwell (`sm_120` / `sm_121`, RTX 50xx / RTX PRO 6000 / DGX Spark)** on **CUDA driver &ge; 12.8**.
> Older datacenter/consumer GPUs (**Turing `sm_75` / Colab T4**, **A100 `sm_80`**, **Hopper H100 `sm_90`**) are **not supported** by `tela` and are flagged upfront in both `telaio` Doctor diagnostics and `scripts/cloud-up.sh`.

---

## Quickstart

### 1. Local Workstation (Prebuilt Binary — Linux &amp; Windows)

Download the latest static binary from [**GitHub Releases**](https://github.com/gabrieljcodes/telaio/releases/latest) (verified with `SHA256SUMS` and SLSA build provenance), ensure [`tela`](https://github.com/sfumato-ai/tela) is in `PATH` (or `$HOME/.local/bin/tela` / `--tela-bin`), and run:

```bash
# Linux x86_64 (use telaio-linux-arm64 for ARM64 / DGX Spark)
curl -fsSL https://github.com/gabrieljcodes/telaio/releases/latest/download/telaio-linux-amd64 -o telaio
chmod +x telaio
./telaio --listen 127.0.0.1:7860
```

```powershell
# Windows x86_64 (PowerShell)
irm https://github.com/gabrieljcodes/telaio/releases/latest/download/telaio-windows-amd64.exe -OutFile telaio.exe
.\telaio.exe --listen 127.0.0.1:7860
```

Open `http://127.0.0.1:7860` in your browser.

### 2. Instant Simulator Mode (No GPU or Weights Required)

Inspect the full workbench, compiler live CLI preview, chunked uploader, SSE telemetry, A/B Split comparator, RefMod baker, and hardware capability matrix on any CPU machine:

```bash
./telaio --mock --listen 127.0.0.1:7860
```

Switch live between simulated hardware profiles (`colab-l4`, `rtx4060`, `rtx5090`, `unsupported-a100`) from the top-right **Settings** drawer or pass `--mock-profile`.

### 3. One-Command Cloud Launch (Google Colab L4 / RunPod / Vast.ai)

`scripts/cloud-up.sh` performs zero-`sudo`, zero-`pip` bootstrap under `~/.local/bin`: validates GPU compute capability (`sm_86`/`89`/`120`/`121`) and CUDA `&ge; 12.8`, auto-binds persistent `/workspace` storage when writable, downloads `tela` + the latest `telaio` release binary + `cloudflared`, generates a random bearer secret (`TELAIO_TOKEN`), binds `telaio` strictly to `127.0.0.1`, and opens a Cloudflare Quick Tunnel:

```bash
curl -fsSL https://raw.githubusercontent.com/gabrieljcodes/telaio/main/scripts/cloud-up.sh | bash
```

```bash
# Or from a local checkout (with optional preflight dry-run)
bash scripts/cloud-up.sh --dry-run
```

---

## Why `telaio`

- **Zero-Python Single Binary (~13 MB):** Compiled with `CGO_ENABLED=0`, pure-Go SQLite (`modernc.org/sqlite`), and the React + TypeScript + Tailwind v4 frontend bundled via `//go:embed` with local `@fontsource/jetbrains-mono` and `@fontsource/inter` fonts (100% air-gap / offline capable). Drop `tela` + `telaio` on an instance and boot in milliseconds with no `venv` or `pip`.
- **Warm `EngineProfileHash` Supervision:** Keeps an isolated loopback `tela serve --allow-local-paths` daemon warm with Qwen3-VL KV caches and compatible model state resident across checkpoint, prompt, framing, and upscaler switches. Automatically triggers `POST /free` and controlled daemon restarts only when `HttpPolicy::deny` flags change (`--quant`, `--lora`, `--vram-budget`, `--ram-budget`, `--gpu-limit`, `--cuda-graph`, `--plato-key`, `--text-encoder`, or VAE paths).
- **Deterministic Go Compiler (Single Source of Truth):** No duplicated validation rules in TypeScript. Every inspector edit debounces (150 ms with `AbortController`) against `POST /api/v1/jobs/preview` in `internal/compiler`:
  - Always emits explicit `--checkpoint`, `--sampler`, `--cfg`, and `--lora <spec|none>` so `presets/default.txt` never leaks unintended LoRA stacks;
  - Enforces `:branch` (rejecting `:fold`) on 4-bit checkpoints (`*-int4`, `*-nvfp4`);
  - Snaps spatial geometry to `32px` multiples and temporal frame counts to `tela`'s `17k+5` grid (`22f`, `73f`, `124f`, `243f`);
  - Forces `--spark-reblock-reuse off` automatically when `--window-frames > 0` and `--steps <= 4`;
  - Normalizes dual `--shift` (`6.0` &rarr; `6/3`) and guarantees VAE / text-encoder flags precede `--quant`;
  - Enforces family rules for **Ideogram 4.6 dev** (`euler`, `cfg=1.0`, no `--prompt-neg`, `--snapback`, `dit=int8|bf16`) and **Viggle Remake** (`--remake on`, `--pins` default `none,0`).
- **Cloud &amp; Tunnel Native Transfers:** Files `&ge; 24 MiB` auto-chunk into idempotent `8 MiB` segments (`PATCH /api/v1/media/upload/{id}`) with resume and SHA-256 verification (single-shot cap `32 MiB`), staying well clear of Cloudflare Tunnel's `100 MiB` body limit. The built-in Hugging Face downloader runs 4–8 parallel byte-range `WriteAt` streams (default `6`), checks disk headroom (`512 MiB` safety reserve), persists chunk state in SQLite for restart resume, strips `Authorization` across cross-host S3/XetHub redirects, and handles gated repositories.

---

## Interface

Fixed `100vh` Swiss Brutalist workbench (`#09090B` obsidian base, `#050507` dot-grid stage, `1px solid #222228` borders, tabular monospace specs, monochrome inverted `RENDER` CTA, functional green/amber/red GPU telemetry).

<p align="center">
  <img src="docs/assets/telaio-workbench.png" alt="telaio 3-column studio workbench in VIDEO mode with live CLI preview and Filmstrip" width="100%">
</p>
<p align="center"><sub><b>Workbench (1440&times;900):</b> Adaptive MiniMax-H3 prompt bar with automatic reference tagging, Stage viewport, Filmstrip thumbnails, live compiled CLI preview, and collapsed technical inspector sections.</sub></p>

<p align="center">
  <img src="docs/assets/telaio-split-ab.png" alt="telaio synchronized Split A/B comparator and live SSE engine logs console" width="100%">
</p>
<p align="center"><sub><b>Split A/B &amp; Live Telemetry (1440&times;900):</b> Synchronized A/B comparator auto-bound to the input guide image on Ideogram 4.6 edits with live SSE <code>LOGS</code> streaming and density progress telemetry.</sub></p>

### Modes &amp; Studio Capabilities

| Surface | Scope &amp; Key Features |
| :--- | :--- |
| **`VIDEO`** | MiniMax-H3 `Ref2VA`, `FL2VA`, `FastH3` — `&lt;Picture 1&gt;` / `&lt;Video 1&gt;` / `&lt;Audio 1&gt;` tag pills, 6-section template helper, `--first-frame` / `--last-frame` / audio routing (`auto \| forced \| generate \| none`), inline `POST-UPSCALE` (`RelayVSR` / `SeedVR2`). |
| **`SWAP`** | Ref2VA character replacement &amp; `Viggle Remake` (`--remake on`) — `--pins` anchor keyframes, guide video length &amp; `:0.92mp` / `:prompt` reference modifiers. |
| **`IMAGE`** | `Ideogram 4.6 dev` (natural prose helpers, `--snapback` background preservation, `dit=int8\|bf16`, hides `--prompt-neg`) &amp; `MiniMax-H3-Image`. |
| **`UPSCALE`** | Standalone or chained `RelayVSR &times;2 / &times;4` and `SeedVR2 3B / 7B` super-resolution plus optional `--latent-upscaler` pass. |
| **Stage &amp; Comparator** | Auto-bound synchronized `SPLIT A/B` (`clip-path` divider + keyboard arrows), `FIT \| 1:1 \| 2:1` + `PIXELATED` loupe with pan, drift-corrected dual `&lt;video&gt;` playback (`&gt; 80 ms` sync correction), and exclusive `AUDIO A \| AUDIO B \| MUTE` switching. |
| **Filmstrip &amp; Console** | Lightweight `/api/v1/media/{id}/thumb` thumbnails, 1-click **`RELOAD`** parameters from stored SQLite `spec_json`, direct download, and collapsible **`CLI PREVIEW \| LOGS`** drawer (`1000`-line ring buffer, smart auto-scroll pause). |
| **Drawers** | **`QUEUE`** (active progress + cancel, filterable history, `409` delete guard), **`MODELS`** (GPU-aware Smart Bundles, install inventory, gated HF token config, parallel download progress), **`REFMODS`** (Pure-Go `.safetensors` header inspect, 1-click attach, 1-image Bake via `tela refmod`), **`SETTINGS`** (`tela doctor`, Binary Capabilities Matrix, `FREE VRAM`, `Sign Out`). |

---

## Architecture

```
Browser (React 19 + TS + Tailwind v4)
   │  REST JSON + 8 MiB Chunks + SSE (/api/v1/events) + 206 Byte-Range Media
   ▼
Cloudflare Tunnel / Reverse Proxy (optional, HTTPS + Bearer / HttpOnly Session Cookie)
   │
   ▼
telaio Single Binary (~13 MB, Go CGO_ENABLED=0 + //go:embed UI + modernc.org/sqlite)
   ├── internal/compiler    ──► Flags, 17k+5 & 32px snaps, LoRA :branch/:fold, EngineProfileHash
   ├── internal/media       ──► 8 MiB chunked assembler, magic-byte probe, ffmpeg thumbnails
   ├── internal/downloader  ──► 4–8 conn HF Hub byte-range client, .part resume, disk preflight
   └── internal/engine      ──► Process Group / Win32 Job Object supervisor
          │
          ├──► Warm Loopback Daemon: tela serve --allow-local-paths --api-key-file <0600>
          │      └── /v1/videos (SSE), /v1/images/generations, /v1/images/edits, /free, /readyz
          └──► CLI Fallback / Tools: tela render | refmod | quantize | doctor
```

### Hybrid Execution Routing (`internal/compiler` + `internal/engine`)

| Trigger / Parameter Change | Execution Path | Daemon Behavior |
| :--- | :--- | :--- |
| Prompt, seed, `--sampler`, `--cfg`, `--steps`, `--size`, `--frames`, `--snapback`, `--spark`, `--step-cache`, `--upscaler`, `--ref` / `--checkpoint` (same LoRAs &amp; family) | **Warm `tela serve` HTTP** | Reuses warm daemon + Qwen3-VL KV cache in memory (`EngineProfileHash` match) |
| `--quant`, `--lora` stack/strength, `--vram-budget`, `--ram-budget`, `--gpu-limit`, `--cuda-graph`, `--text-encoder`, `--plato-key`, VAEs, `--device`, checkpoint swap with active LoRAs | **`EngineProfileHash` Swap** | Sends `POST /free`, gracefully drains/terminates daemon, respawns with new profile flags |
| Multi-shot `--shots`, external `--audio path.wav:t0-t1`, legacy `tela` without `--allow-local-paths`, `tela refmod`, `tela quantize`, `tela doctor` | **Direct CLI Subprocess** | Parks warm daemon (`POST /free` / shutdown) before heavy GPU runs to prevent VRAM OOM |

> Full engineering internals: **[Architecture](docs/architecture.md)**

---

## Cloud &amp; Colab

### Deployment Matrix &amp; Recommended Smart Bundles

| Environment | GPU / Architecture | Storage Default | Recommended Starting Bundle |
| :--- | :--- | :--- | :--- |
| **Google Colab (L4)** | NVIDIA L4 (`sm_89`, 24 GB VRAM) | `~/.tela/models` (ephemeral local disk) | **`bundle_colab_low_disk`** (~22.6 GB · H3 Ref2VA INT4 + Qwen3-VL 2B + Plato Key) |
| **RunPod / Vast.ai (Volume)** | L4 / L40S / RTX 4090 / RTX 5090 | Auto-detected `/workspace/tela-models` &amp; `/workspace/telaio-data` | **`bundle_h3_int4_balanced`** (~46.8 GB) or **`bundle_blackwell_nvfp4`** (~60.8 GB on `sm_120+`) |
| **Local Linux / Windows** | RTX 30xx / 40xx / 50xx (`sm_86`/`89`/`120`) | `$TELA_MODELS` (`~/.tela/models`) | **`bundle_ideogram_46`** (~18.1 GB) + **`bundle_relayvsr_x2`** (~4.9 GB) / **`bundle_seedvr2_3b`** (~3.7 GB) |

### Available Smart Bundles (`GET /api/v1/models`)

- **`bundle_colab_low_disk`** (~22.6 GB) — MiniMax-H3 Ref2VA INT4 + Qwen3-VL 2B + Plato Key (`qwen3vl_2b`) + VAEs + 4-step AnyFlow2 LoRA. Sized for ephemeral `&lt; 40 GB` cloud disks.
- **`bundle_h3_int4_balanced`** (~46.8 GB) — Ref2VA INT4 + FL2VA INT4 + full Qwen3-VL 32B INT4 + 4-step/8-step distilled LoRAs.
- **`bundle_ideogram_46`** (~18.1 GB, **Gated HF Repo**) — Ideogram 4.6 dev INT8 + Qwen3-VL 8B INT8 + Flux.2 VAE.
- **`bundle_h3_int8_full`** (~64.6 GB) — Full INT8 ConvRot DiTs supporting `:fold` LoRAs &amp; ControlNet-Union v2.
- **`bundle_blackwell_nvfp4`** (~60.8 GB, **`sm_120+` only**) — Native NVFP4 Ref2VA, FL2VA, H3-Image &amp; Qwen3-VL NVFP4-AWQ.
- **`bundle_viggle_remake`** (~41.2 GB) — Viggle Remake Swap &amp; Edit INT4 checkpoints + Qwen3-VL 32B INT4.
- **`bundle_relayvsr_x2`** (~4.9 GB) / **`bundle_seedvr2_3b`** (~3.7 GB) — Fast 2x DiT and texture-restoration 2D/3D upscalers.

### Gated Hugging Face Repositories (Ideogram 4.6 dev)

1. Accept the model license on Hugging Face (`ideogram-ai/Ideogram-4.6-dev-Comfy`).
2. Paste your read token in **`MODELS` &rarr; Hugging Face Token** (`PUT /api/v1/settings/hf-token`) or export `HF_TOKEN` / `HUGGING_FACE_HUB_TOKEN`.
3. `GET /api/v1/models` exposes only `has_hf_token: true/false` — raw tokens are never returned over `GET` or emitted into logs/SSE events.

> Full setup matrix &amp; directory layout: **[Cloud, GPU &amp; Model Catalog Guide](docs/cloud-and-models.md)**

---

## CLI &amp; Env

Exact flags and environment variables parsed by `internal/config/config.go`:

| Flag | Environment Variable | Default | Description |
| :--- | :--- | :--- | :--- |
| `--listen` | `TELAIO_LISTEN` | `127.0.0.1:7860` | HTTP bind address (`host:port`) |
| `--token` | `TELAIO_TOKEN` | `""` | Enable remote Bearer / `HttpOnly` cookie auth gate |
| `--data-dir` | `TELAIO_DATA_DIR` | `~/.telaio` | Root for SQLite WAL DB, uploads, thumbs &amp; temp files |
| `--models-dir` | `TELA_MODELS` | `~/.tela/models` | Primary writable model directory &amp; download target |
| `--extra-models-dir` | `COMFYUI_MODELS` | `""` | Additional read-only model root (repeatable / path-list) |
| `--output-dir` | `TELAIO_OUTPUT_DIR` | `&lt;data-dir&gt;/outputs` | Output directory for finalized renders |
| `--tela-bin` | `TELA_BIN` | auto-discovered | Explicit path to `tela` (`PATH` / `~/.local/bin/tela` fallback) |
| `--cors-origin` | `TELAIO_CORS_ORIGIN` | `""` | Comma-separated allowed CORS origins |
| `--device` | `TELAIO_DEVICE` | `0` | CUDA GPU device index |
| `--mock` | `TELAIO_MOCK` | `false` | Run simulated engine without GPU weights |
| `--mock-profile` | `TELAIO_MOCK_PROFILE` | `colab-l4` | Initial mock profile: `colab-l4 \| rtx4060 \| rtx5090 \| unsupported-a100` |

---

<details>
<summary><b>Building from Source &amp; Automated Releases (GitHub Actions)</b></summary>

<br>

Requirements: **Go `&ge; 1.26`**, **Node `&ge; 22`**, and **`pnpm` v12**.

```bash
make web-install   # Install frontend packages cleanly
make dev           # Start Go --mock backend (127.0.0.1:7860) + Vite HMR (127.0.0.1:5173)
make test          # Run Go static tests + TS typecheck + Vitest integration suite
make test-race     # Run full Go race detector (`go test -race -count=1 ./...`)
make build         # Build embedded web UI + Linux static binary (dist/telaio)
make build-arm64   # Cross-compile Linux ARM64 binary (dist/telaio-linux-arm64)
make build-windows # Cross-compile Windows static binary (dist/telaio.exe)
make release       # Build Linux (amd64/arm64) + Windows binaries, archives & SHA256SUMS
```

**Automated Releases (`.github/workflows/release.yml`):** Pushing any SemVer tag (`v*.*.*`) — or triggering **Actions &rarr; Release &rarr; Run workflow** manually — runs the full Go (`CGO_ENABLED=0` + `-race`) and Vitest verification gate, builds reproducible `-trimpath` static binaries (`linux/amd64`, `linux/arm64`, `windows/amd64`) + `.tar.gz`/`.zip` archives + `SHA256SUMS`, runs an isolated binary smoke test, attaches GitHub SLSA provenance attestations, and publishes the GitHub Release automatically:

```bash
git tag -s v0.1.0 -m "telaio v0.1.0"
git push origin v0.1.0
```

Tags containing a hyphen (e.g. `v0.2.0-rc.1`) are automatically marked as pre-releases.

</details>

<a id="security"></a>

<details>
<summary><b>Security &amp; Process Isolation</b></summary>

<br>

- **Zero Arbitrary Client Filesystem Paths with `--allow-local-paths`:** Public REST endpoints never accept filesystem paths from browser payloads. Media inputs resolve strictly via SQLite `media_id` stored under `data_dir` (`uploads/` or `outputs/`), and checkpoints, LoRAs, RefMods, and Plato Keys resolve exclusively as bare filenames validated inside `$TELA_MODELS` and configured read-only roots (`internal/security.ValidateBareAssetName` &amp; `SafeJoinUnderRoot`, blocking traversal, colon modifiers, and symlink escapes).
- **Hardened Media Uploads &amp; Serving:** Uploads verify real magic bytes (`internal/media`) rather than trusting filenames, reject non-allowlisted types, and serve via `http.ServeContent` (`206 Partial Content`, `ETag`, `HEAD`) with `X-Content-Type-Options: nosniff` and `Content-Security-Policy: default-src 'none'; sandbox` on raw media endpoints.
- **Session &amp; Proxy Auth:** Constant-time token verification supports `Authorization: Bearer &lt;token&gt;`, `X-API-Key`, and HMAC-SHA256 signed `HttpOnly` `telaio_session` cookies (`SameSite=Lax`, `Secure` honored across `X-Forwarded-Proto: https`) so browser `&lt;video&gt;` byte-range requests and SSE streams work seamlessly without putting tokens in URLs.
- **Ephemeral Daemon Key &amp; Anti-Zombie Cleanup:** The supervised loopback `tela serve` daemon uses an ephemeral `0600` `--api-key-file` deleted on shutdown. Child processes run under Linux `PR_SET_PDEATHSIG` process groups (`-pgid` cleanup) or Windows Win32 Job Objects (`JOB_OBJECT_LIMIT_KILL_ON_JOB_CLOSE`), paired with graceful context drain + escalation on stalled synchronous endpoints so orphaned `tela serve` instances never strand VRAM.
- **HF Token Secrecy:** Hugging Face tokens reside in SQLite settings (`has_hf_token: true/false` on `GET /api/v1/models`), never echoed back in API responses or logs, and stripped on cross-host HTTP `302` redirects toward XetHub/S3 CDNs.

</details>

<details>
<summary><b>REST &amp; SSE API Overview</b></summary>

<br>

| Group | Endpoints |
| :--- | :--- |
| **Health &amp; Auth (Open)** | `GET /api/v1/healthz`, `GET /api/v1/auth/check`, `POST /api/v1/auth/session`, `DELETE /api/v1/auth/session` |
| **Telemetry &amp; Engine** | `GET /api/v1/events` (SSE stream + `: heartbeat`), `GET /api/v1/system/doctor`, `POST /api/v1/system/free`, `POST /api/v1/system/mock-profile` |
| **Jobs (Async `202 Accepted`)** | `POST /api/v1/jobs/preview`, `POST /api/v1/jobs`, `GET /api/v1/jobs`, `GET /api/v1/jobs/{id}`, `POST /api/v1/jobs/{id}/cancel`, `DELETE /api/v1/jobs/{id}` |
| **Media (8 MiB Chunked + `206` Range)** | `POST /api/v1/media/upload`, `POST /api/v1/media/upload/init`, `PATCH /api/v1/media/upload/{id}`, `POST /api/v1/media/upload/{id}/complete`, `DELETE /api/v1/media/upload/{id}`, `GET /api/v1/media`, `GET /api/v1/media/{id}`, `GET /api/v1/media/{id}/thumb` |
| **Models &amp; HF Downloader** | `GET /api/v1/models`, `PUT /api/v1/settings/hf-token`, `DELETE /api/v1/settings/hf-token`, `POST /api/v1/downloads`, `GET /api/v1/downloads`, `POST /api/v1/downloads/{id}/cancel` |
| **RefMods &amp; Presets** | `GET /api/v1/refmods`, `POST /api/v1/refmods`, `GET /api/v1/recipes`, `POST /api/v1/recipes`, `DELETE /api/v1/recipes/{id}` |

> Complete endpoint payloads &amp; SSE event reference: **[REST &amp; SSE API Reference](docs/api.md)**

</details>

---

## License

`telaio` is licensed under the **[GNU Affero General Public License v3.0 (AGPL-3.0)](LICENSE)**.

`telaio` is an independent studio UI and process orchestrator built to drive your locally installed `tela` executable. It does **not** package, embed, or redistribute upstream binaries or model weights.

- **Inference Engine Credits:** Powered by [**`sfumato-ai/tela`**](https://github.com/sfumato-ai/tela). Usage of `tela` remains governed by its upstream [**`BUSL-1.1`**](https://github.com/sfumato-ai/tela/blob/main/LICENSE) license and individual Hugging Face model repository terms.
- **Domain Reference Credits:** Model catalog structure, curated quantization presets, sigma-knot heuristics, and pipeline guardrails draw validated domain knowledge from [**`panxxpan/Tela-H3-Studio`**](https://github.com/panxxpan/Tela-H3-Studio).
