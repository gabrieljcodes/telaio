# Cloud Deployment, GPU Sizing & Model Catalog Guide

Operational guide for running `tela` + `telaio` on local GPUs and ephemeral cloud environments (Google Colab L4, RunPod, Vast.ai), plus storage layout and pipeline guardrails.

---

## 1. Hardware Compatibility Gate

`sfumato-ai/tela` ships portable CUDA fatbins targeting **specific NVIDIA architectures on CUDA driver &ge; 12.8**:

| GPU Family | Architecture | Status | Notes |
| :--- | :--- | :--- | :--- |
| **RTX 30xx** (3060–3090, A4000–A6000 Ampere) | `sm_86` | **Supported** | W4A8 (`*-int4`), `INT8 ConvRot`, `BF16`. Use `--vram-budget` on &le; 12 GB cards. |
| **RTX 40xx / L4 / L40S** (Ada Lovelace) | `sm_89` | **Supported** | Recommended cloud baseline: **Google Colab L4 (24 GB VRAM)**. |
| **RTX 50xx / RTX PRO 6000 / DGX Spark** (Blackwell) | `sm_120` / `sm_121` | **Supported** | Unlocks native **NVFP4 / NVFP4A8** checkpoints (`bundle_blackwell_nvfp4`). |
| **T4 (`sm_75`), A100 (`sm_80`), H100 (`sm_90`)** | `sm_75/80/90` | **Unsupported** | Rejected upfront by `scripts/cloud-up.sh` and flagged in Doctor (`arch_supported: false`). |

---

## 2. Cloud Bootstrap (`scripts/cloud-up.sh`)

Designed for zero-`sudo`, zero-`pip` container environments:

```bash
bash scripts/cloud-up.sh
```

What the script automates:
1. **Strict GPU Preflight:** Queries `nvidia-smi` for CUDA `&ge; 12.8` and compute capability (`86`, `89`, `120`, `121`), failing fast with actionable messages if attached to `T4`, `A100`, or `H100`.
2. **Smart Storage Binding:** If `TELA_MODELS` is unset and `/workspace` is writable (RunPod / Vast.ai volumes), automatically routes `--models-dir /workspace/tela-models` and `--data-dir /workspace/telaio-data`. Otherwise falls back to `$HOME/.tela/models` and `$HOME/.local/share/telaio`.
3. **Self-Contained Tooling (`~/.local/bin`):** Installs `tela` via upstream `install.sh` (if absent), resolves or downloads static `telaio` (`TELAIO_BIN` / `TELAIO_URL`), and installs static `cloudflared`.
4. **Hardened Loopback Tunnel:** Generates a random 40-char hex `TELAIO_TOKEN` (unless `--token` is passed), binds `telaio` strictly to `127.0.0.1:7860`, opens `cloudflared tunnel --url http://127.0.0.1:7860`, prints the `https://*.trycloudflare.com` URL + Access Key, and tears down both processes cleanly via `INT`/`TERM`/`EXIT` traps.

### Script Flags

| Flag | Env Override | Default | Description |
| :--- | :--- | :--- | :--- |
| `--port <port>` | `TELAIO_PORT` | `7860` | Loopback port for `telaio` |
| `--token <secret>` | `TELAIO_TOKEN` | random 40-char hex | Access token required by WebUI & API |
| `--models-dir <dir>` | `TELA_MODELS` | `/workspace/tela-models` or `~/.tela/models` | Primary `$TELA_MODELS` path |
| `--data-dir <dir>` | `TELAIO_DATA_DIR` | `/workspace/telaio-data` or `~/.local/share/telaio` | Database, uploads, and outputs path |
| `--bin-dir <dir>` | `TELAIO_BIN_DIR` | `~/.local/bin` | User-local bin install path |
| `--mock` | — | off | Launch `--mock` mode (bypasses GPU preflight) |
| `--dry-run` | — | off | Verify GPU + resolved paths without starting daemons |

---

## 3. Smart Bundles & Disk Budgets (`internal/catalog`)

Select bundles directly in the **MODELS** drawer. Disk preflight requires size + `512 MiB` safety headroom before downloading:

| Bundle ID | Size | Contents & Best Use Case |
| :--- | :--- | :--- |
| `bundle_colab_low_disk` | **~22.6 GB** | `minimax-h3-ref2va-int4` + `Qwen3-VL 2B` + **Plato Key 2B Ridge** + Video/Audio/2D VAEs + AnyFlow2 4-step LoRA. Built for Colab L4 ephemeral `&lt; 40 GB` free disks. |
| `bundle_ideogram_46` | **~18.1 GB** | `Ideogram 4.6 dev INT8` + `Qwen3-VL 8B INT8` + `Flux.2 VAE`. **Requires HF token with license accepted.** |
| `bundle_h3_int4_balanced` | **~46.8 GB** | Ref2VA INT4 + FL2VA INT4 + full `Qwen3-VL 32B INT4` + 4-step Ref2VA &amp; 8-step FL2VA LoRAs. |
| `bundle_h3_int8_full` | **~64.6 GB** | Full `INT8 ConvRot` Ref2VA + FL2VA DiTs (supports `:fold` LoRAs &amp; ControlNet-Union v2) + `Qwen3-VL 32B INT4`. |
| `bundle_blackwell_nvfp4` | **~60.8 GB** | **`sm_120+` only.** Native NVFP4 Ref2VA, FL2VA, H3-Image &amp; `Qwen3-VL NVFP4-AWQ`. |
| `bundle_viggle_remake` | **~41.2 GB** | Viggle Remake Swap &amp; Edit INT4 checkpoints + `Qwen3-VL 32B INT4` + Video/Audio VAEs. |
| `bundle_relayvsr_x2` | **~4.9 GB** | RelayVSR &times;2 INT8 DiT + Flash VAE (~3 s 2x temporal upscale). |
| `bundle_seedvr2_3b` | **~3.7 GB** | SeedVR2 3B INT8 DiT + EMA VAE (2D/3D detail restoration). |

---

## 4. Storage Directory Layout (`$TELA_MODELS`)

`telaio`'s Hugging Face downloader automatically remaps upstream repository paths (e.g., `dit/`, root-level VAEs, `plato-keys/`) into `tela`'s canonical subdirectories under `--models-dir` (`$TELA_MODELS`):

```
$TELA_MODELS/
├── diffusion_models/       # H3 Ref2VA/FL2VA/Image, Ideogram 4.6, Viggle Remake, RelayVSR, SeedVR2 DiTs
├── text_encoders/          # Qwen3-VL 32B INT4/NVFP4, 8B INT8, 2B/4B Instruct encoders
├── vae/                    # H3 Video VAE (INT8), BigVGAN 32kHz Audio VAE, Ostris 2D VAE, Flux.2 VAE, Upscaler VAEs
├── loras/                  # AnyFlow2 (4-step), Pika Flex (6-step), FL2V Turbo (8-step), etc.
├── plato_keys/             # Qwen3-VL 2B/4B -> H3 32B closed-form Ridge projections
├── model_patches/          # MiniMax-H3 ControlNet Union 2.0 patches
├── latent_upscale_models/  # H3 3D latent upscalers
└── refmods/                # Baked RefMod .safetensors tokens (inspected & created via tela refmod)
```

Read-only shared libraries (such as an existing ComfyUI `models/` tree) can be attached without copying via `--extra-models-dir` / `COMFYUI_MODELS`.

---

## 5. Domain Guardrails Enforced Automatically

Derived from validated `sfumato-ai/tela` &amp; `Tela-H3-Studio` production rules:

- **4-bit LoRAs (`*-int4`, `*-nvfp4`):** Always attach distilled/style LoRAs with `:branch` (`lora.safetensors:1.0:branch`). `telaio` blocks `:fold` on 4-bit DiTs automatically.
- **Zero-LoRA Hygiene:** When no LoRAs are selected on MiniMax-H3 / Viggle jobs, `--lora none` is explicitly emitted so `presets/default.txt` never accidentally stacks two distilled LoRAs.
- **2B / 4B / 8B Encoders:** Using compact `Qwen3-VL` encoders on MiniMax-H3 automatically checks for a paired `--plato-key`.
- **Ideogram 4.6 Gated Weights:** Accept upstream terms at [`ideogram-ai/Ideogram-4.6-dev-Comfy`](https://huggingface.co/ideogram-ai/Ideogram-4.6-dev-Comfy), configure your read token in the **MODELS** drawer (`PUT /api/v1/settings/hf-token`) or `HF_TOKEN`, and run `--quant dit=int8` (or `bf16`) with `--snapback on` for unmasked region lock.
