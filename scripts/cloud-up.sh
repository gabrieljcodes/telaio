#!/usr/bin/env bash
set -euo pipefail

# Zero-sudo, zero-pip 1-command launcher for cloud GPUs (Colab L4, RunPod, Vast.ai).
# Installs/resolves `tela`, `telaio`, and `cloudflared` under ~/.local/bin, detects
# persistent /workspace storage, enforces CUDA >= 12.8 + supported sm_86/89/120/121 GPUs,
# binds telaio strictly to 127.0.0.1 with a random bearer token, and opens a tunnel.

PORT="${TELAIO_PORT:-7860}"
BIN_DIR="${TELAIO_BIN_DIR:-$HOME/.local/bin}"
TOKEN="${TELAIO_TOKEN:-}"
MODELS_DIR="${TELA_MODELS:-}"
DATA_DIR="${TELAIO_DATA_DIR:-}"
TELAIO_BIN="${TELAIO_BIN:-}"
if [[ -z "${TELAIO_URL:-}" ]]; then
  case "$(uname -m)" in
    aarch64|arm64) TELAIO_URL="https://github.com/gabrieljcodes/telaio/releases/latest/download/telaio-linux-arm64" ;;
    *)             TELAIO_URL="https://github.com/gabrieljcodes/telaio/releases/latest/download/telaio-linux-amd64" ;;
  esac
fi
TELA_INSTALL_URL="${TELA_INSTALL_URL:-https://raw.githubusercontent.com/sfumato-ai/tela/main/install.sh}"
DRY_RUN=0
MOCK_MODE=0

TELAIO_PID=""
CLOUDFLARED_PID=""
CF_LOG=""

log()  { printf '[cloud-up] %s\n' "$*"; }
fail() { printf '[cloud-up] ERROR: %s\n' "$*" >&2; exit 1; }

usage() {
  cat <<'EOF'
Usage: scripts/cloud-up.sh [options]

Options:
  --port <port>         Local loopback port for telaio (default: 7860)
  --token <secret>      Explicit auth token (default: auto-generated 40-char hex)
  --models-dir <dir>    Override $TELA_MODELS (auto-uses /workspace/tela-models if writable)
  --data-dir <dir>      Override $TELAIO_DATA_DIR (auto-uses /workspace/telaio-data if writable)
  --bin-dir <dir>       Install binaries under <dir> without sudo (default: ~/.local/bin)
  --mock                Run telaio in --mock simulator mode (skips GPU arch gate)
  --dry-run             Run preflight checks & print resolved launch plan without starting daemons
  -h, --help            Show this help message
EOF
}

while [[ $# -gt 0 ]]; do
  case "$1" in
    --port)
      [[ $# -ge 2 ]] || fail "missing value for --port"
      PORT="$2"
      shift 2
      ;;
    --token)
      [[ $# -ge 2 ]] || fail "missing value for --token"
      TOKEN="$2"
      shift 2
      ;;
    --models-dir)
      [[ $# -ge 2 ]] || fail "missing value for --models-dir"
      MODELS_DIR="$2"
      shift 2
      ;;
    --data-dir)
      [[ $# -ge 2 ]] || fail "missing value for --data-dir"
      DATA_DIR="$2"
      shift 2
      ;;
    --bin-dir)
      [[ $# -ge 2 ]] || fail "missing value for --bin-dir"
      BIN_DIR="$2"
      shift 2
      ;;
    --mock)
      MOCK_MODE=1
      shift
      ;;
    --dry-run)
      DRY_RUN=1
      shift
      ;;
    -h|--help)
      usage
      exit 0
      ;;
    *)
      fail "unknown option: $1 (try --help)"
      ;;
  esac
done

cleanup() {
  local rc=$?
  if [[ -n "$CLOUDFLARED_PID" ]] && kill -0 "$CLOUDFLARED_PID" 2>/dev/null; then
    kill -TERM "$CLOUDFLARED_PID" 2>/dev/null || true
    wait "$CLOUDFLARED_PID" 2>/dev/null || true
  fi
  if [[ -n "$TELAIO_PID" ]] && kill -0 "$TELAIO_PID" 2>/dev/null; then
    kill -TERM "$TELAIO_PID" 2>/dev/null || true
    for _ in {1..10}; do
      kill -0 "$TELAIO_PID" 2>/dev/null || break
      sleep 0.2
    done
    if kill -0 "$TELAIO_PID" 2>/dev/null; then
      kill -KILL "$TELAIO_PID" 2>/dev/null || true
    fi
    wait "$TELAIO_PID" 2>/dev/null || true
  fi
  if [[ -n "$CF_LOG" && -f "$CF_LOG" ]]; then
    rm -f "$CF_LOG"
  fi
  exit "$rc"
}
trap cleanup INT TERM EXIT

check_gpu_preflight() {
  if [[ "$MOCK_MODE" -eq 1 ]]; then
    log "Preflight: --mock mode active (skipping CUDA compute gate)."
    return 0
  fi

  command -v nvidia-smi >/dev/null 2>&1 || \
    fail "nvidia-smi not found. Select a GPU runtime (Colab L4, RunPod/Vast L4, L40S, RTX 4090/5090, or RTX PRO 6000) or pass --mock."

  local smi_header cuda_ver cuda_num gpu_line gpu_name cc_raw cc_int
  smi_header="$(nvidia-smi 2>/dev/null || true)"
  [[ -n "$smi_header" ]] || fail "nvidia-smi failed to query GPU driver."

  cuda_ver="$(printf '%s\n' "$smi_header" | sed -n 's/.*CUDA Version:[[:space:]]*\([0-9][0-9]*\.[0-9][0-9]*\).*/\1/p' | head -n 1)"
  if [[ -n "$cuda_ver" ]]; then
    local c_maj="${cuda_ver%%.*}"
    local c_min="${cuda_ver#*.}"
    cuda_num=$((10#$c_maj * 10 + 10#${c_min%%.*}))
    if (( cuda_num < 128 )); then
      fail "NVIDIA driver CUDA Version $cuda_ver is too old; tela requires CUDA >= 12.8."
    fi
  else
    fail "Could not parse CUDA driver version from nvidia-smi."
  fi

  gpu_line="$(nvidia-smi --query-gpu=name,compute_cap --format=csv,noheader 2>/dev/null | head -n 1 || true)"
  [[ -n "$gpu_line" ]] || fail "nvidia-smi returned no GPU devices."

  gpu_name="${gpu_line%%,*}"
  cc_raw="${gpu_line#*,}"
  gpu_name="$(printf '%s' "$gpu_name" | xargs)"
  cc_raw="$(printf '%s' "$cc_raw" | xargs)"
  cc_int="${cc_raw//./}"

  case "$cc_int" in
    86|89|120|121)
      log "GPU preflight OK: $gpu_name (sm_$cc_int, CUDA $cuda_ver)"
      ;;
    75)
      fail "Unsupported GPU $gpu_name (sm_75 / Turing T4). On Google Colab, switch Runtime -> Change runtime type -> L4 (sm_89)."
      ;;
    80)
      fail "Unsupported GPU $gpu_name (sm_80 / A100). Select L4, L40S, RTX 4090/5090, or RTX PRO 6000."
      ;;
    90)
      fail "Unsupported GPU $gpu_name (sm_90 / Hopper H100). Select L4, L40S, RTX 4090/5090, or RTX PRO 6000."
      ;;
    *)
      fail "Unsupported GPU $gpu_name (sm_${cc_int:-unknown}). tela supports NVIDIA sm_86, sm_89, sm_120, and sm_121 only."
      ;;
  esac
}

resolve_storage_dirs() {
  if [[ -z "$MODELS_DIR" ]]; then
    if [[ -d "/workspace" && -w "/workspace" ]]; then
      MODELS_DIR="/workspace/tela-models"
      log "Detected writable /workspace volume -> TELA_MODELS=$MODELS_DIR"
    else
      MODELS_DIR="$HOME/.tela/models"
    fi
  fi
  if [[ -z "$DATA_DIR" ]]; then
    if [[ -d "/workspace" && -w "/workspace" ]]; then
      DATA_DIR="/workspace/telaio-data"
    else
      DATA_DIR="$HOME/.local/share/telaio"
    fi
  fi

  if [[ "$DRY_RUN" -eq 0 ]]; then
    mkdir -p "$MODELS_DIR" "$DATA_DIR" "$BIN_DIR"
  fi
  export PATH="$BIN_DIR:$PATH"

  local probe_dir="$MODELS_DIR"
  while [[ ! -d "$probe_dir" && "$probe_dir" != "/" ]]; do
    probe_dir="$(dirname "$probe_dir")"
  done
  if command -v df >/dev/null 2>&1; then
    local free_avail
    free_avail="$(df -hP "$probe_dir" | awk 'NR==2 {print $4}')"
    log "Storage: models=$MODELS_DIR (free=$free_avail) data=$DATA_DIR"
  fi
}

generate_token() {
  if [[ -n "$TOKEN" ]]; then
    return 0
  fi
  if command -v openssl >/dev/null 2>&1; then
    TOKEN="$(openssl rand -hex 20)"
  else
    TOKEN="$(od -An -tx1 -N20 /dev/urandom | tr -d ' \n')"
  fi
}

install_dependencies() {
  local install_prefix
  install_prefix="$(dirname "$BIN_DIR")"

  # 1. Resolve or install `tela`
  if command -v tela >/dev/null 2>&1; then
    log "Found tela: $(command -v tela)"
  elif [[ -x "$BIN_DIR/tela" ]]; then
    log "Found tela: $BIN_DIR/tela"
  elif [[ "$DRY_RUN" -eq 1 ]]; then
    log "[dry-run] Would install tela via $TELA_INSTALL_URL -> $BIN_DIR/tela"
  elif [[ "$MOCK_MODE" -eq 0 ]]; then
    command -v curl >/dev/null 2>&1 || fail "curl is required to install tela."
    log "Installing sfumato-ai/tela into $BIN_DIR (zero-sudo)..."
    curl -fsSL "$TELA_INSTALL_URL" | TELA_INSTALL_DIR="$install_prefix" sh
  fi

  # 2. Resolve or download `telaio`
  if [[ -n "$TELAIO_BIN" ]]; then
    [[ -x "$TELAIO_BIN" ]] || fail "TELAIO_BIN=$TELAIO_BIN is not executable."
  elif [[ -x "$BIN_DIR/telaio" ]]; then
    TELAIO_BIN="$BIN_DIR/telaio"
  elif command -v telaio >/dev/null 2>&1; then
    TELAIO_BIN="$(command -v telaio)"
  elif [[ -x "./dist/telaio" ]]; then
    TELAIO_BIN="$(cd "$(dirname "./dist/telaio")" && pwd)/telaio"
  elif [[ "$DRY_RUN" -eq 1 ]]; then
    TELAIO_BIN="$BIN_DIR/telaio"
    log "[dry-run] Would download telaio from $TELAIO_URL -> $TELAIO_BIN"
  else
    command -v curl >/dev/null 2>&1 || fail "curl is required to download telaio."
    log "Downloading static telaio binary -> $BIN_DIR/telaio ..."
    curl -fsSL "$TELAIO_URL" -o "$BIN_DIR/telaio.tmp" || \
      fail "Failed to download $TELAIO_URL. Build locally with 'make build' or set TELAIO_BIN=/path/to/telaio."
    chmod +x "$BIN_DIR/telaio.tmp"
    mv "$BIN_DIR/telaio.tmp" "$BIN_DIR/telaio"
    TELAIO_BIN="$BIN_DIR/telaio"
  fi
  log "Found telaio: $TELAIO_BIN"

  # 3. Resolve or download `cloudflared`
  if command -v cloudflared >/dev/null 2>&1; then
    CLOUDFLARED_BIN="$(command -v cloudflared)"
  elif [[ -x "$BIN_DIR/cloudflared" ]]; then
    CLOUDFLARED_BIN="$BIN_DIR/cloudflared"
  else
    local arch cf_arch
    arch="$(uname -m)"
    case "$arch" in
      x86_64|amd64) cf_arch="amd64" ;;
      aarch64|arm64) cf_arch="arm64" ;;
      *) fail "Unsupported architecture for cloudflared: $arch" ;;
    esac
    CLOUDFLARED_BIN="$BIN_DIR/cloudflared"
    if [[ "$DRY_RUN" -eq 1 ]]; then
      log "[dry-run] Would download cloudflared-linux-$cf_arch -> $CLOUDFLARED_BIN"
    else
      command -v curl >/dev/null 2>&1 || fail "curl is required to download cloudflared."
      log "Downloading static cloudflared ($cf_arch) -> $CLOUDFLARED_BIN ..."
      curl -fsSL "https://github.com/cloudflare/cloudflared/releases/latest/download/cloudflared-linux-${cf_arch}" -o "$CLOUDFLARED_BIN.tmp"
      chmod +x "$CLOUDFLARED_BIN.tmp"
      mv "$CLOUDFLARED_BIN.tmp" "$CLOUDFLARED_BIN"
    fi
  fi
  log "Found cloudflared: $CLOUDFLARED_BIN"
}

check_gpu_preflight
resolve_storage_dirs
generate_token
install_dependencies

EXTRA_FLAGS=()
if [[ "$MOCK_MODE" -eq 1 ]]; then
  EXTRA_FLAGS+=(--mock)
fi

if [[ "$DRY_RUN" -eq 1 ]]; then
  log "[dry-run] Plan ready:"
  log "  Server : $TELAIO_BIN --listen 127.0.0.1:$PORT --models-dir $MODELS_DIR --data-dir $DATA_DIR --token <redacted> ${EXTRA_FLAGS[*]}"
  log "  Tunnel : $CLOUDFLARED_BIN tunnel --no-autoupdate --url http://127.0.0.1:$PORT"
  exit 0
fi

# Start telaio bound strictly to loopback with mandatory bearer/cookie token
"$TELAIO_BIN" \
  --listen "127.0.0.1:$PORT" \
  --token "$TOKEN" \
  --models-dir "$MODELS_DIR" \
  --data-dir "$DATA_DIR" \
  "${EXTRA_FLAGS[@]}" &
TELAIO_PID=$!

# Wait for HTTP readiness
ready=0
for _ in {1..75}; do
  if ! kill -0 "$TELAIO_PID" 2>/dev/null; then
    fail "telaio exited unexpectedly before becoming healthy."
  fi
  if curl -fsS "http://127.0.0.1:$PORT/api/v1/healthz" >/dev/null 2>&1; then
    ready=1
    break
  fi
  sleep 0.2
done
[[ "$ready" -eq 1 ]] || fail "Timed out waiting for telaio healthz on 127.0.0.1:$PORT."

# Start Cloudflare Quick Tunnel and capture https://*.trycloudflare.com URL
CF_LOG="$(mktemp /tmp/telaio-cloudflared-XXXXXX.log)"
"$CLOUDFLARED_BIN" tunnel --no-autoupdate --url "http://127.0.0.1:$PORT" >"$CF_LOG" 2>&1 &
CLOUDFLARED_PID=$!

TUNNEL_URL=""
for _ in {1..150}; do
  if ! kill -0 "$CLOUDFLARED_PID" 2>/dev/null; then
    cat "$CF_LOG" >&2 || true
    fail "cloudflared exited unexpectedly."
  fi
  TUNNEL_URL="$(grep -Eo 'https://[a-zA-Z0-9-]+\.trycloudflare\.com' "$CF_LOG" | head -n 1 || true)"
  if [[ -n "$TUNNEL_URL" ]]; then
    break
  fi
  sleep 0.2
done
[[ -n "$TUNNEL_URL" ]] || fail "Timed out waiting for trycloudflare.com URL (check $CF_LOG)."

printf '\n'
printf '====================================================================\n'
printf '  ░▒▓█ telaio · REMOTE CLOUD STUDIO ONLINE\n'
printf '====================================================================\n'
printf '  PUBLIC URL : %s\n' "$TUNNEL_URL"
printf '  ACCESS KEY : %s\n' "$TOKEN"
printf '  LOCAL BIND : http://127.0.0.1:%s\n' "$PORT"
printf '  MODELS DIR : %s\n' "$MODELS_DIR"
printf '  DATA DIR   : %s\n' "$DATA_DIR"
printf '====================================================================\n'
printf '  Press Ctrl+C to shut down cloudflared and telaio cleanly.\n\n'

wait -n "$TELAIO_PID" "$CLOUDFLARED_PID"
