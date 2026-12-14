import type {
  AuthCheckResponse,
  CompileRequest,
  CompileResult,
  Download,
  EngineStateSnapshot,
  GPUTelemetry,
  Job,
  MediaAsset,
  ModelsResponse,
  RecipeView,
  RefModInfo,
  SystemDiagnosis,
  UploadSession,
} from './types';

declare global {
  interface Window {
    __TELAIO_API_BASE__?: string;
    __TELAIO_FETCH__?: typeof fetch;
  }
}

export const CHUNK_THRESHOLD_BYTES = 24 * 1024 * 1024; // <32 MiB single-shot ceiling in Go
export const CHUNK_SIZE_BYTES = 8 * 1024 * 1024; // 8 MiB Cloudflare Tunnel safe chunk

let unauthorizedHandler: (() => void) | null = null;

export function setUnauthorizedHandler(fn: (() => void) | null) {
  unauthorizedHandler = fn;
}

export function apiBase(): string {
  if (typeof globalThis !== 'undefined') {
    const base = (globalThis as { __TELAIO_API_BASE__?: string }).__TELAIO_API_BASE__;
    if (typeof base === 'string') {
      return base.replace(/\/$/, '');
    }
  }
  return '';
}

function getFetch(): typeof fetch {
  if (typeof globalThis !== 'undefined') {
    const custom = (globalThis as { __TELAIO_FETCH__?: typeof fetch }).__TELAIO_FETCH__;
    if (custom) {
      return custom;
    }
  }
  return fetch;
}

export class APIError extends Error {
  status: number;
  code: string;
  payload: unknown;

  constructor(status: number, code: string, message: string, payload?: unknown) {
    super(message);
    this.status = status;
    this.code = code;
    this.payload = payload;
  }
}

async function requestJSON<T>(
  path: string,
  init: RequestInit = {},
  opts: { ignoreUnauthorized?: boolean } = {},
): Promise<T> {
  const res = await getFetch()(apiBase() + path, {
    credentials: 'include',
    ...init,
  });

  const text = await res.text();
  let data: unknown = {};
  if (text.trim().length > 0) {
    try {
      data = JSON.parse(text);
    } catch {
      data = { raw: text };
    }
  }

  if (res.status === 401) {
    if (!opts.ignoreUnauthorized && unauthorizedHandler) {
      unauthorizedHandler();
    }
    const errObj = (data as { error?: { code?: string; message?: string } })?.error;
    throw new APIError(401, errObj?.code ?? 'unauthorized', errObj?.message ?? 'authentication required', data);
  }

  if (!res.ok) {
    const errObj = (data as { error?: { code?: string; message?: string } })?.error;
    throw new APIError(
      res.status,
      errObj?.code ?? `http_${res.status}`,
      errObj?.message ?? `HTTP ${res.status}`,
      data,
    );
  }

  return data as T;
}

// --- Auth & System ---

export async function checkAuth(): Promise<AuthCheckResponse> {
  try {
    const res = await getFetch()(apiBase() + '/api/v1/auth/check', { credentials: 'include' });
    if (res.status === 401) {
      return { auth_required: true, authenticated: false };
    }
    if (!res.ok) {
      throw new APIError(res.status, `http_${res.status}`, `auth check failed (${res.status})`);
    }
    return (await res.json()) as AuthCheckResponse;
  } catch (err) {
    if (err instanceof APIError && err.status === 401) {
      return { auth_required: true, authenticated: false };
    }
    throw err;
  }
}

export async function loginSession(token: string): Promise<void> {
  await requestJSON<{ ok: boolean }>(
    '/api/v1/auth/session',
    {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      body: JSON.stringify({ token }),
    },
    { ignoreUnauthorized: true },
  );
}

export async function logoutSession(): Promise<void> {
  await requestJSON<{ ok: boolean }>('/api/v1/auth/session', { method: 'DELETE' });
}

export async function getDoctor(refresh = false): Promise<SystemDiagnosis> {
  const qs = refresh ? '?refresh=1' : '';
  return requestJSON<SystemDiagnosis>(`/api/v1/system/doctor${qs}`);
}

export async function freeVRAM(): Promise<{ ok: boolean; telemetry: GPUTelemetry; engine: EngineStateSnapshot }> {
  return requestJSON('/api/v1/system/free', { method: 'POST' });
}

export async function setMockProfile(profile: string): Promise<SystemDiagnosis> {
  return requestJSON('/api/v1/system/mock-profile', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ profile }),
  });
}

// --- Jobs & Live Compiler ---

export async function previewJob(req: CompileRequest, signal?: AbortSignal): Promise<CompileResult> {
  return requestJSON<CompileResult>('/api/v1/jobs/preview', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
    signal,
  });
}

export async function submitJob(req: CompileRequest): Promise<{ job: Job; compile: CompileResult }> {
  return requestJSON<{ job: Job; compile: CompileResult }>('/api/v1/jobs', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(req),
  });
}

export async function listJobs(params: { mode?: string; status?: string; limit?: number } = {}): Promise<Job[]> {
  const sp = new URLSearchParams();
  if (params.mode) sp.set('mode', params.mode);
  if (params.status) sp.set('status', params.status);
  if (params.limit) sp.set('limit', String(params.limit));
  const qs = sp.toString() ? `?${sp.toString()}` : '';
  const data = await requestJSON<{ jobs: Job[] }>(`/api/v1/jobs${qs}`);
  return data.jobs ?? [];
}

export async function getJob(id: string): Promise<Job> {
  return requestJSON<Job>(`/api/v1/jobs/${encodeURIComponent(id)}`);
}

export async function cancelJob(id: string): Promise<Job> {
  return requestJSON<Job>(`/api/v1/jobs/${encodeURIComponent(id)}/cancel`, { method: 'POST' });
}

export async function deleteJob(id: string): Promise<void> {
  await requestJSON(`/api/v1/jobs/${encodeURIComponent(id)}`, { method: 'DELETE' });
}

// --- Media Upload & Serving ---

export async function listMedia(kind = ''): Promise<MediaAsset[]> {
  const qs = kind ? `?kind=${encodeURIComponent(kind)}` : '';
  const data = await requestJSON<{ media: MediaAsset[] }>(`/api/v1/media${qs}`);
  return data.media ?? [];
}

export function mediaUrl(id: string): string {
  return `${apiBase()}/api/v1/media/${encodeURIComponent(id)}`;
}

export function mediaThumbUrl(id: string): string {
  return `${apiBase()}/api/v1/media/${encodeURIComponent(id)}/thumb`;
}

export async function uploadMediaFile(
  file: File,
  opts: {
    onProgress?: (uploaded: number, total: number) => void;
    signal?: AbortSignal;
    chunkThresholdBytes?: number;
    chunkSizeBytes?: number;
  } = {},
): Promise<MediaAsset> {
  const threshold = opts.chunkThresholdBytes ?? CHUNK_THRESHOLD_BYTES;
  const chunkSize = opts.chunkSizeBytes ?? CHUNK_SIZE_BYTES;
  const totalBytes = file.size;

  opts.onProgress?.(0, totalBytes);

  if (totalBytes <= threshold) {
    const body = await readBlobBytes(file);
    const asset = await requestJSON<MediaAsset>('/api/v1/media/upload', {
      method: 'POST',
      headers: {
        'Content-Type': file.type || 'application/octet-stream',
        'X-Filename': sanitizeHeaderFilename(file.name),
      },
      body: body as BodyInit,
      signal: opts.signal,
    });
    opts.onProgress?.(totalBytes, totalBytes);
    return asset;
  }

  // Chunked 8 MiB path with idempotent chunk retry.
  const sess = await requestJSON<UploadSession>('/api/v1/media/upload/init', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({
      orig_name: file.name,
      total_bytes: totalBytes,
      chunk_size: chunkSize,
    }),
    signal: opts.signal,
  });

  try {
    for (let idx = 0; idx < sess.total_chunks; idx++) {
      if (opts.signal?.aborted) {
        throw new DOMException('Aborted', 'AbortError');
      }
      const offset = idx * sess.chunk_size;
      const end = Math.min(offset + sess.chunk_size, totalBytes);
      const sliceBytes = await readBlobBytes(file.slice(offset, end));

      await retryChunkUpload(async () => {
        await requestJSON<UploadSession>(
          `/api/v1/media/upload/${encodeURIComponent(sess.id)}?chunk_index=${idx}&offset=${offset}`,
          {
            method: 'PATCH',
            headers: { 'Content-Type': 'application/octet-stream' },
            body: sliceBytes as BodyInit,
            signal: opts.signal,
          },
        );
      }, opts.signal);

      opts.onProgress?.(end, totalBytes);
    }

    return await requestJSON<MediaAsset>(`/api/v1/media/upload/${encodeURIComponent(sess.id)}/complete`, {
      method: 'POST',
      signal: opts.signal,
    });
  } catch (err) {
    // Best-effort cleanup of aborted chunk session.
    try {
      await getFetch()(apiBase() + `/api/v1/media/upload/${encodeURIComponent(sess.id)}`, {
        method: 'DELETE',
        credentials: 'include',
      });
    } catch {
      // ignore cleanup failures
    }
    throw err;
  }
}

async function readBlobBytes(blob: Blob): Promise<Uint8Array> {
  if (typeof blob.arrayBuffer === 'function') {
    return new Uint8Array(await blob.arrayBuffer());
  }
  return new Promise<Uint8Array>((resolve, reject) => {
    const reader = new FileReader();
    reader.onload = () => resolve(new Uint8Array(reader.result as ArrayBuffer));
    reader.onerror = () => reject(reader.error ?? new Error('failed to read file bytes'));
    reader.readAsArrayBuffer(blob);
  });
}

async function retryChunkUpload(fn: () => Promise<void>, signal?: AbortSignal): Promise<void> {
  const maxAttempts = 3;
  let lastErr: unknown;
  for (let attempt = 0; attempt < maxAttempts; attempt++) {
    if (signal?.aborted) {
      throw new DOMException('Aborted', 'AbortError');
    }
    try {
      await fn();
      return;
    } catch (err) {
      lastErr = err;
      if (err instanceof APIError && err.status >= 400 && err.status < 500 && err.status !== 408 && err.status !== 429) {
        throw err;
      }
      if (attempt < maxAttempts - 1) {
        await new Promise((r) => setTimeout(r, 250 * Math.pow(2, attempt)));
      }
    }
  }
  throw lastErr;
}

function sanitizeHeaderFilename(name: string): string {
  return name.replace(/[\r\n\x00]/g, '_').replace(/[^\x20-\x7E]/g, '_') || 'upload.bin';
}

// --- Models, Downloads, RefMods & Recipes ---

export async function getModels(refresh = false): Promise<ModelsResponse> {
  const qs = refresh ? '?refresh=1' : '';
  return requestJSON<ModelsResponse>(`/api/v1/models${qs}`);
}

export async function setHFToken(token: string): Promise<{ ok: boolean; has_hf_token: boolean }> {
  return requestJSON('/api/v1/settings/hf-token', {
    method: 'PUT',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ token }),
  });
}

export async function clearHFToken(): Promise<{ ok: boolean; has_hf_token: boolean }> {
  return requestJSON('/api/v1/settings/hf-token', { method: 'DELETE' });
}

export async function enqueueDownload(payload: {
  catalog_id?: string;
  bundle_id?: string;
  hf_repo?: string;
  hf_path?: string;
  repo_type?: string;
  category?: string;
  filename?: string;
}): Promise<Download[]> {
  const data = await requestJSON<{ downloads: Download[] }>('/api/v1/downloads', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
  return data.downloads ?? [];
}

export async function listDownloads(): Promise<Download[]> {
  const data = await requestJSON<{ downloads: Download[] }>('/api/v1/downloads');
  return data.downloads ?? [];
}

export async function cancelDownload(id: string, removePart = false): Promise<Download> {
  return requestJSON<Download>(`/api/v1/downloads/${encodeURIComponent(id)}/cancel`, {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify({ remove_part: removePart }),
  });
}

export async function listRefMods(): Promise<RefModInfo[]> {
  const data = await requestJSON<{ refmods: RefModInfo[] }>('/api/v1/refmods');
  return data.refmods ?? [];
}

export async function bakeRefMod(payload: {
  media_id: string;
  output_name: string;
  label?: string;
  concept?: string;
  description?: string;
  retention?: string;
  dtype?: string;
}): Promise<{ job: Job; compile: CompileResult }> {
  return requestJSON('/api/v1/refmods', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

export async function listRecipes(mode = ''): Promise<RecipeView[]> {
  const qs = mode ? `?mode=${encodeURIComponent(mode)}` : '';
  const data = await requestJSON<{ recipes: RecipeView[] }>(`/api/v1/recipes${qs}`);
  return data.recipes ?? [];
}

export async function saveRecipe(payload: {
  id?: string;
  name: string;
  mode: string;
  params: Partial<CompileRequest>;
  pinned?: boolean;
}): Promise<RecipeView> {
  return requestJSON<RecipeView>('/api/v1/recipes', {
    method: 'POST',
    headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(payload),
  });
}

export async function deleteRecipe(id: string): Promise<void> {
  await requestJSON(`/api/v1/recipes/${encodeURIComponent(id)}`, { method: 'DELETE' });
}
