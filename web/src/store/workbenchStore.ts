import { create } from 'zustand';
import {
  APIError,
  bakeRefMod,
  cancelDownload,
  cancelJob,
  checkAuth,
  clearHFToken,
  deleteJob,
  deleteRecipe,
  enqueueDownload,
  freeVRAM,
  getDoctor,
  getJob,
  getModels,
  listDownloads,
  listJobs,
  listMedia,
  listRecipes,
  listRefMods,
  loginSession,
  logoutSession,
  saveRecipe,
  setHFToken,
  setMockProfile,
  setUnauthorizedHandler,
  submitJob,
  uploadMediaFile,
} from '../api/client';
import type {
  AttachmentRole,
  CompileRequest,
  CompileResult,
  Download,
  EngineStateSnapshot,
  GPUTelemetry,
  Job,
  MediaAsset,
  MediaAttachment,
  ModelsResponse,
  RecipeView,
  RefModInfo,
  SystemDiagnosis,
  UploadTask,
  WorkbenchMode,
} from '../api/types';

export type AspectPreset = '9:16' | '16:9' | '1:1' | 'custom';
export type DrawerKind = 'queue' | 'models' | 'refmods' | 'settings' | null;

export interface ConsoleLogEntry {
  jobId: string;
  line: string;
  ts: number;
}

const DEFAULT_REQUEST: CompileRequest = {
  mode: 'video',
  checkpoint: 'minimax-h3-ref2va-int4.safetensors',
  prompt: '',
  width: 736,
  height: 1312,
  size: '736x1312',
  frames: 73,
  seed: 1489,
  sampler: 'euler',
  spark: 'on',
  dit_quant: 'auto',
  text_quant: 'auto',
  attn_quant: 'auto',
  vram_budget: 'auto',
  ram_budget: 'auto',
};

function detectFamilyHint(ckpt?: string, remake?: boolean): 'ideogram4' | 'viggle' | 'h3' {
  const low = (ckpt ?? '').toLowerCase();
  if (low.includes('ideogram')) return 'ideogram4';
  if (remake || low.includes('viggle')) return 'viggle';
  return 'h3';
}

function pickCheckpointForMode(mode: WorkbenchMode, diffusionModels: string[], archCaps?: { has_ideogram?: boolean }): string {
  const lower = (s: string) => s.toLowerCase();
  const nonUpscalers = diffusionModels.filter((n) => !lower(n).includes('relayvsr') && !lower(n).includes('seedvr2'));
  if (mode === 'upscale') return '';
  if (mode === 'image') {
    const ideo = nonUpscalers.find((n) => lower(n).includes('ideogram'));
    if (ideo && (archCaps?.has_ideogram ?? true)) return ideo;
    const h3Img = nonUpscalers.find((n) => lower(n).includes('h3_image') || lower(n).includes('h3-image'));
    if (h3Img) return h3Img;
    return nonUpscalers[0] ?? 'ideogram_4.6_int8_convrot.safetensors';
  }
  if (mode === 'swap') {
    const viggle = nonUpscalers.find((n) => lower(n).includes('viggle') && lower(n).includes('swap'));
    if (viggle) return viggle;
    const ref2va = nonUpscalers.find((n) => lower(n).includes('ref2va'));
    if (ref2va) return ref2va;
    return nonUpscalers[0] ?? 'minimax-h3-ref2va-int4.safetensors';
  }
  // video mode
  const ref2va = nonUpscalers.find((n) => lower(n).includes('ref2va') && !lower(n).includes('viggle'));
  if (ref2va) return ref2va;
  const fl2va = nonUpscalers.find((n) => lower(n).includes('fl2va'));
  if (fl2va) return fl2va;
  return nonUpscalers[0] ?? 'minimax-h3-ref2va-int4.safetensors';
}

function syncAttachmentsIntoRequest(attachments: MediaAttachment[], base: CompileRequest): CompileRequest {
  const next: CompileRequest = { ...base };
  const refs = attachments
    .filter((a) => a.role === 'ref')
    .map((a) => ({
      media_id: a.asset.id,
      ...(a.sizeSpec ? { size_spec: a.sizeSpec } : {}),
      ...(a.windowScope ? { window_scope: a.windowScope } : {}),
      ...(a.promptOnly ? { prompt_only: true } : {}),
    }));
  next.refs = refs.length > 0 ? refs : undefined;

  const firstFrame = attachments.find((a) => a.role === 'first_frame');
  const lastFrame = attachments.find((a) => a.role === 'last_frame');
  const inputAtt = attachments.find((a) => a.role === 'input');
  const audioAtt = attachments.find((a) => a.role === 'audio');
  const controlAtt = attachments.find((a) => a.role === 'control');

  next.first_frame_media_id = firstFrame ? firstFrame.asset.id : undefined;
  next.last_frame_media_id = lastFrame ? lastFrame.asset.id : undefined;
  next.audio_media_id = audioAtt ? audioAtt.asset.id : undefined;

  if (next.mode === 'upscale') {
    const chosenInput = inputAtt ?? attachments[0];
    next.input_media_id = chosenInput ? chosenInput.asset.id : undefined;
  } else {
    next.input_media_id = inputAtt ? inputAtt.asset.id : undefined;
  }

  if (next.controlnet) {
    next.controlnet = {
      ...next.controlnet,
      control_media_id: controlAtt ? controlAtt.asset.id : next.controlnet.control_media_id,
    };
  }
  return next;
}

export function dimensionsForAspect(
  preset: Exclude<AspectPreset, 'custom'>,
  family: 'ideogram4' | 'viggle' | 'h3',
): { width: number; height: number } {
  if (family === 'ideogram4') {
    switch (preset) {
      case '9:16':
        return { width: 832, height: 1472 };
      case '16:9':
        return { width: 1472, height: 832 };
      case '1:1':
        return { width: 1024, height: 1024 };
    }
  }
  switch (preset) {
    case '9:16':
      return { width: 736, height: 1312 };
    case '16:9':
      return { width: 1312, height: 736 };
    case '1:1':
      return { width: 1024, height: 1024 };
  }
}

export interface WorkbenchState {
  authStatus: 'checking' | 'login_required' | 'authenticated';
  authRequired: boolean;
  authError: string | null;

  diagnosis: SystemDiagnosis | null;
  telemetry: GPUTelemetry | null;
  engineState: EngineStateSnapshot | null;
  sseConnected: boolean;

  modelsData: ModelsResponse | null;
  recipes: RecipeView[];
  refmods: RefModInfo[];

  jobs: Job[];
  selectedJobId: string | null;
  compareOverrideAId: string | null;
  consoleLogs: ConsoleLogEntry[];
  downloadSpeedsBps: Record<string, number>;
  downloadTrackers: Record<string, { lastBytes: number; lastTs: number }>;

  mediaById: Record<string, MediaAsset>;
  attachments: MediaAttachment[];
  uploads: UploadTask[];

  mode: WorkbenchMode;
  aspectPreset: AspectPreset;
  request: CompileRequest;
  preview: CompileResult | null;
  previewLoading: boolean;
  hasAttemptedSubmit: boolean;
  submitting: boolean;
  submitError: string | null;

  activeDrawer: DrawerKind;

  // Actions
  bootstrap: () => Promise<void>;
  login: (token: string) => Promise<void>;
  logout: () => Promise<void>;
  refreshDoctor: (refresh?: boolean) => Promise<void>;
  refreshModels: (refresh?: boolean) => Promise<void>;
  refreshRecipes: () => Promise<void>;
  refreshRefMods: () => Promise<void>;
  refreshJobs: () => Promise<void>;
  refreshMedia: () => Promise<void>;
  setDrawer: (drawer: DrawerKind) => void;
  setMode: (mode: WorkbenchMode) => void;
  setAspectPreset: (preset: AspectPreset) => void;
  patchRequest: (patch: Partial<CompileRequest>) => void;
  replaceRequest: (next: CompileRequest) => void;
  applyRecipe: (recipe: RecipeView) => void;
  saveCurrentRecipe: (name: string) => Promise<void>;
  removeRecipe: (id: string) => Promise<void>;
  uploadFiles: (files: FileList | File[]) => Promise<void>;
  updateAttachment: (id: string, patch: Partial<Pick<MediaAttachment, 'role' | 'sizeSpec' | 'promptOnly' | 'windowScope'>>) => void;
  moveAttachment: (id: string, dir: -1 | 1) => void;
  removeAttachment: (id: string) => void;
  submitRender: () => Promise<Job | null>;
  cancelActiveJob: (id: string) => Promise<void>;
  removeJob: (id: string) => Promise<void>;
  selectJob: (id: string | null) => void;
  setCompareOverrideA: (mediaId: string | null) => void;
  reloadParamsFromJob: (job: Job) => Promise<void>;
  triggerFreeVRAM: () => Promise<void>;
  switchMockProfile: (profile: string) => Promise<void>;
  saveHFTokenValue: (token: string) => Promise<void>;
  removeHFTokenValue: () => Promise<void>;
  startDownload: (payload: { catalog_id?: string; bundle_id?: string }) => Promise<void>;
  abortDownload: (id: string, removePart?: boolean) => Promise<void>;
  triggerBakeRefMod: (payload: {
    media_id: string;
    output_name: string;
    label?: string;
    concept?: string;
    description?: string;
    retention?: string;
    dtype?: string;
    size_spec?: string;
  }) => Promise<Job | null>;
  attachRefMod: (name: string) => void;
  clearConsoleLogs: () => void;
  setPreviewResult: (preview: CompileResult | null, loading: boolean) => void;

  // SSE event mutators
  setSSEConnected: (connected: boolean) => void;
  handleSystemHello: (data: { engine?: EngineStateSnapshot; telemetry?: GPUTelemetry }) => void;
  setEngineState: (snap: EngineStateSnapshot) => void;
  setTelemetry: (tel: GPUTelemetry) => void;
  upsertJob: (job: Job) => void;
  updateJobProgress: (jobId: string, status: Job['status'], stage: string, progress: number) => void;
  failJob: (jobId: string, error: string) => void;
  appendConsoleLog: (jobId: string, line: string) => void;
  upsertDownload: (dl: Download) => void;
}

export const useWorkbenchStore = create<WorkbenchState>((set, get) => {
  setUnauthorizedHandler(() => {
    set({ authStatus: 'login_required', authRequired: true });
  });

  const loadAllData = async () => {
    const [diagRes, modelsRes, recipesRes, refmodsRes, jobsRes, mediaRes] = await Promise.allSettled([
      getDoctor(false),
      getModels(false),
      listRecipes(),
      listRefMods(),
      listJobs({ limit: 30 }),
      listMedia(),
    ]);

    const diag = diagRes.status === 'fulfilled' ? diagRes.value : null;
    const modelsData = modelsRes.status === 'fulfilled' ? modelsRes.value : null;
    const recipes = recipesRes.status === 'fulfilled' ? recipesRes.value : [];
    const refmods = refmodsRes.status === 'fulfilled' ? refmodsRes.value : [];
    const jobs = jobsRes.status === 'fulfilled' ? jobsRes.value : [];
    const mediaList = mediaRes.status === 'fulfilled' ? mediaRes.value : [];

    const mediaById: Record<string, MediaAsset> = {};
    for (const m of mediaList) {
      mediaById[m.id] = m;
    }

    let telemetry: GPUTelemetry | null = get().telemetry;
    if (diag?.doctor?.gpu?.ok) {
      const g = diag.doctor.gpu;
      const used = g.vram_total_mb >= g.vram_free_mb ? g.vram_total_mb - g.vram_free_mb : 0;
      telemetry = {
        gpu_name: g.name,
        cc: g.cc,
        vram_used_mb: used,
        vram_free_mb: g.vram_free_mb,
        vram_total_mb: g.vram_total_mb,
        ram_avail_mb: diag.doctor.host.ram_avail_mb,
        ram_total_mb: diag.doctor.host.ram_total_mb,
        util_pct: 0,
        temp_c: 0,
        source: 'doctor',
      };
    }

    set((state) => {
      const nextReq = { ...state.request };
      const installed = modelsData?.inventory?.diffusion_models ?? diag?.inventory?.diffusion_models ?? [];
      if (installed.length > 0 && (!nextReq.checkpoint || !installed.includes(nextReq.checkpoint))) {
        const picked = pickCheckpointForMode(state.mode, installed, diag?.capabilities);
        if (picked) {
          nextReq.checkpoint = picked;
        }
      }
      const completed = jobs.find((j) => j.status === 'completed' || j.status === 'running' || j.status === 'queued');
      return {
        diagnosis: diag ?? state.diagnosis,
        telemetry: telemetry ?? state.telemetry,
        modelsData: modelsData ?? state.modelsData,
        recipes,
        refmods,
        jobs,
        selectedJobId: state.selectedJobId ?? completed?.id ?? null,
        mediaById,
        request: nextReq,
      };
    });
  };

  return {
    authStatus: 'checking',
    authRequired: false,
    authError: null,

    diagnosis: null,
    telemetry: null,
    engineState: null,
    sseConnected: false,

    modelsData: null,
    recipes: [],
    refmods: [],

    jobs: [],
    selectedJobId: null,
    compareOverrideAId: null,
    consoleLogs: [],
    downloadSpeedsBps: {},
    downloadTrackers: {},

    mediaById: {},
    attachments: [],
    uploads: [],

    mode: 'video',
    aspectPreset: '9:16',
    request: { ...DEFAULT_REQUEST },
    preview: null,
    previewLoading: false,
    hasAttemptedSubmit: false,
    submitting: false,
    submitError: null,

    activeDrawer: null,

    bootstrap: async () => {
      set({ authStatus: 'checking', authError: null });
      try {
        const auth = await checkAuth();
        if (auth.auth_required && !auth.authenticated) {
          set({ authStatus: 'login_required', authRequired: true });
          return;
        }
        set({ authStatus: 'authenticated', authRequired: auth.auth_required });
        await loadAllData();
      } catch (err) {
        if (err instanceof APIError && err.status === 401) {
          set({ authStatus: 'login_required', authRequired: true });
          return;
        }
        // Fallback: stay authenticated so connection status can be inspected in UI.
        set({
          authStatus: 'authenticated',
          submitError: err instanceof Error ? err.message : 'failed to contact telaio server',
        });
      }
    },

    login: async (token: string) => {
      set({ authError: null });
      try {
        await loginSession(token);
        set({ authStatus: 'authenticated', authRequired: true, authError: null });
        await loadAllData();
      } catch (err) {
        set({ authError: err instanceof Error ? err.message : 'authentication failed' });
      }
    },

    logout: async () => {
      try {
        await logoutSession();
      } finally {
        set({ authStatus: 'login_required', activeDrawer: null });
      }
    },

    refreshDoctor: async (refresh = true) => {
      const diag = await getDoctor(refresh);
      set({ diagnosis: diag });
    },

    refreshModels: async (refresh = true) => {
      const modelsData = await getModels(refresh);
      set({ modelsData });
    },

    refreshRecipes: async () => {
      const recipes = await listRecipes();
      set({ recipes });
    },

    refreshRefMods: async () => {
      const refmods = await listRefMods();
      set({ refmods });
    },

    refreshJobs: async () => {
      const jobs = await listJobs({ limit: 30 });
      set({ jobs });
    },

    refreshMedia: async () => {
      const list = await listMedia();
      const mediaById: Record<string, MediaAsset> = {};
      for (const m of list) mediaById[m.id] = m;
      set({ mediaById });
    },

    setDrawer: (drawer) => set({ activeDrawer: drawer }),

    setMode: (mode) => {
      const state = get();
      const installed = state.modelsData?.inventory?.diffusion_models ?? state.diagnosis?.inventory?.diffusion_models ?? [];
      const ckpt = pickCheckpointForMode(mode, installed, state.diagnosis?.capabilities);
      const family = detectFamilyHint(ckpt, mode === 'swap' && ckpt.toLowerCase().includes('viggle'));

      let nextReq: CompileRequest = {
        ...state.request,
        mode,
        checkpoint: ckpt || undefined,
        prompt_neg: family === 'ideogram4' ? undefined : state.request.prompt_neg,
        remake: mode === 'swap' && ckpt.toLowerCase().includes('viggle') ? true : undefined,
        remake_variant: mode === 'swap' && ckpt.toLowerCase().includes('viggle') ? 'swap' : undefined,
        pins: mode === 'swap' && ckpt.toLowerCase().includes('viggle') ? (state.request.pins ?? 'none,0') : undefined,
      };

      if (mode === 'upscale') {
        nextReq = {
          ...nextReq,
          checkpoint: undefined,
          loras: undefined,
          frames: 0,
          width: 0,
          height: 0,
          size: undefined,
          audio: undefined,
          snapback: undefined,
          post_upscale: nextReq.post_upscale ?? { model: 'relayvsr-x2', scale: 2, quant: 'int8' },
        };
      } else if (mode === 'image') {
        const aspect = state.aspectPreset === 'custom' ? '1:1' : state.aspectPreset;
        const dims = dimensionsForAspect(aspect, family);
        const hasRefs = state.attachments.some((a) => a.role === 'ref');
        nextReq = {
          ...nextReq,
          frames: 1,
          width: family === 'ideogram4' && hasRefs ? 0 : dims.width,
          height: family === 'ideogram4' && hasRefs ? 0 : dims.height,
          size: family === 'ideogram4' && hasRefs ? '' : `${dims.width}x${dims.height}`,
          sampler: 'euler',
          steps: family === 'ideogram4' ? 12 : 6,
          cfg: 1.0,
          loras: family === 'ideogram4' ? undefined : nextReq.loras,
          snapback: family === 'ideogram4' ? (nextReq.snapback ?? true) : undefined,
          dit_quant: family === 'ideogram4' ? 'int8' : 'auto',
          text_quant: family === 'ideogram4' ? 'int8' : 'auto',
          attn_quant: family === 'ideogram4' ? undefined : nextReq.attn_quant,
          audio: undefined,
          post_upscale: undefined,
        };
      } else {
        const preset = state.aspectPreset === 'custom' ? '9:16' : state.aspectPreset;
        const dims = dimensionsForAspect(preset, family);
        nextReq = {
          ...nextReq,
          width: nextReq.width && nextReq.width > 0 ? nextReq.width : dims.width,
          height: nextReq.height && nextReq.height > 0 ? nextReq.height : dims.height,
          size: `${nextReq.width && nextReq.width > 0 ? nextReq.width : dims.width}x${nextReq.height && nextReq.height > 0 ? nextReq.height : dims.height}`,
          frames: nextReq.frames && nextReq.frames >= 5 ? nextReq.frames : 73,
          sampler: 'euler',
          spark: 'on',
          snapback: undefined,
          audio: mode === 'swap' ? (nextReq.audio ?? 'forced') : (nextReq.audio ?? 'auto'),
          post_upscale: state.mode === 'upscale' ? undefined : nextReq.post_upscale,
        };
      }

      // Remove empty/invalid video LoRAs automatically when targeting image or swap Viggle checkpoints.
      const finalReq = syncAttachmentsIntoRequest(state.attachments, nextReq);
      set({
        mode,
        aspectPreset: mode === 'image' && state.aspectPreset === '9:16' ? '1:1' : state.aspectPreset,
        request: finalReq,
        hasAttemptedSubmit: false,
        submitError: null,
      });
    },

    setAspectPreset: (preset) => {
      if (preset === 'custom') {
        set({ aspectPreset: 'custom' });
        return;
      }
      const state = get();
      const family = detectFamilyHint(state.request.checkpoint, state.request.remake);
      const { width, height } = dimensionsForAspect(preset, family);
      set({
        aspectPreset: preset,
        request: {
          ...state.request,
          width,
          height,
          size: `${width}x${height}`,
        },
      });
    },

    patchRequest: (patch) =>
      set((state) => {
        const merged: CompileRequest = { ...state.request, ...patch };
        if (merged.width !== undefined && merged.height !== undefined) {
          if (merged.width > 0 && merged.height > 0) {
            merged.size = `${merged.width}x${merged.height}`;
          } else if (patch.width === 0 || patch.height === 0) {
            merged.size = '';
          }
        }
        return { request: merged, submitError: null };
      }),

    replaceRequest: (next) => set({ request: next, submitError: null }),

    applyRecipe: (recipe) => {
      const state = get();
      const nextMode = (['video', 'swap', 'image', 'upscale'].includes(recipe.mode)
        ? recipe.mode
        : state.mode) as WorkbenchMode;
      const merged: CompileRequest = {
        ...state.request,
        ...recipe.params,
        mode: nextMode,
      };
      if (merged.width && merged.height) {
        merged.size = `${merged.width}x${merged.height}`;
      }
      const finalReq = syncAttachmentsIntoRequest(state.attachments, merged);
      set({ mode: nextMode, request: finalReq, submitError: null });
    },

    saveCurrentRecipe: async (name: string) => {
      const state = get();
      const { prompt: _p, refs: _r, input_media_id: _i, first_frame_media_id: _ff, last_frame_media_id: _lf, ...params } = state.request;
      const saved = await saveRecipe({
        name,
        mode: state.mode,
        params,
        pinned: true,
      });
      set((s) => ({ recipes: [saved, ...s.recipes.filter((r) => r.id !== saved.id)] }));
    },

    removeRecipe: async (id: string) => {
      await deleteRecipe(id);
      set((s) => ({ recipes: s.recipes.filter((r) => r.id !== id) }));
    },

    uploadFiles: async (files) => {
      const list = Array.from(files);
      for (const file of list) {
        const tempId = `up_${Date.now()}_${Math.random().toString(36).slice(2, 7)}`;
        set((s) => ({
          uploads: [
            ...s.uploads,
            { tempId, fileName: file.name, totalBytes: file.size, uploadedBytes: 0, status: 'uploading' },
          ],
        }));

        try {
          const asset = await uploadMediaFile(file, {
            onProgress: (uploadedBytes, totalBytes) => {
              set((s) => ({
                uploads: s.uploads.map((u) =>
                  u.tempId === tempId ? { ...u, uploadedBytes, totalBytes } : u,
                ),
              }));
            },
          });

          set((s) => {
            const family = detectFamilyHint(s.request.checkpoint, s.request.remake);
            let defaultRole: AttachmentRole = 'ref';
            if (s.mode === 'upscale') {
              defaultRole = 'input';
            } else if (asset.media_type === 'audio' && s.request.audio_media_id === undefined && s.mode !== 'image') {
              defaultRole = 'ref';
            }

            const newAtt: MediaAttachment = {
              id: `att_${asset.id}`,
              asset,
              role: defaultRole,
              sizeSpec: asset.media_type === 'image' && family !== 'ideogram4' ? '0.92mp' : '',
              promptOnly: false,
              windowScope: '',
            };
            const attachments = [...s.attachments, newAtt];
            let nextReq = syncAttachmentsIntoRequest(attachments, s.request);
            // If Ideogram image edit adds its first ref and user hasn't forced Custom dimensions, enable auto ref size so --snapback aligns 1:1.
            if (family === 'ideogram4' && s.attachments.length === 0 && s.aspectPreset !== 'custom') {
              nextReq = { ...nextReq, width: 0, height: 0, size: '', snapback: nextReq.snapback ?? true };
            }
            return {
              uploads: s.uploads.filter((u) => u.tempId !== tempId),
              mediaById: { ...s.mediaById, [asset.id]: asset },
              attachments,
              request: nextReq,
            };
          });
        } catch (err) {
          const msg = err instanceof Error ? err.message : 'upload failed';
          set((s) => ({
            uploads: s.uploads.map((u) =>
              u.tempId === tempId ? { ...u, status: 'error', error: msg } : u,
            ),
          }));
        }
      }
    },

    updateAttachment: (id, patch) =>
      set((s) => {
        const attachments = s.attachments.map((a) => (a.id === id ? { ...a, ...patch } : a));
        return {
          attachments,
          request: syncAttachmentsIntoRequest(attachments, s.request),
        };
      }),

    moveAttachment: (id, dir) =>
      set((s) => {
        const idx = s.attachments.findIndex((a) => a.id === id);
        if (idx < 0) return {};
        const target = idx + dir;
        if (target < 0 || target >= s.attachments.length) return {};
        const next = [...s.attachments];
        const [item] = next.splice(idx, 1);
        next.splice(target, 0, item);
        return {
          attachments: next,
          request: syncAttachmentsIntoRequest(next, s.request),
        };
      }),

    removeAttachment: (id) =>
      set((s) => {
        const attachments = s.attachments.filter((a) => a.id !== id);
        return {
          attachments,
          request: syncAttachmentsIntoRequest(attachments, s.request),
        };
      }),

    submitRender: async () => {
      set({ hasAttemptedSubmit: true, submitting: true, submitError: null });
      try {
        const { job, compile } = await submitJob(get().request);
        set((s) => ({
          submitting: false,
          preview: compile,
          selectedJobId: job.id,
          jobs: [job, ...s.jobs.filter((j) => j.id !== job.id)],
        }));

        // Fallback short poll when SSE is unavailable (e.g., headless tests or strict proxy buffering).
        if (!get().sseConnected) {
          void (async () => {
            for (let i = 0; i < 120; i++) {
              await new Promise((r) => setTimeout(r, 60));
              try {
                const updated = await getJob(job.id);
                get().upsertJob(updated);
                if (updated.status === 'completed' || updated.status === 'failed' || updated.status === 'cancelled') {
                  if (updated.output_media_id) {
                    await get().refreshMedia();
                  }
                  break;
                }
              } catch {
                break;
              }
            }
          })();
        }
        return job;
      } catch (err) {
        if (err instanceof APIError && err.status === 422) {
          const payload = err.payload as { compile?: CompileResult; error?: { message?: string } };
          set({
            submitting: false,
            preview: payload?.compile ?? get().preview,
            submitError: payload?.error?.message ?? err.message,
          });
          return null;
        }
        set({
          submitting: false,
          submitError: err instanceof Error ? err.message : 'failed to submit render',
        });
        return null;
      }
    },

    cancelActiveJob: async (id) => {
      const updated = await cancelJob(id);
      get().upsertJob(updated);
    },

    removeJob: async (id) => {
      await deleteJob(id);
      set((s) => ({
        jobs: s.jobs.filter((j) => j.id !== id),
        selectedJobId: s.selectedJobId === id ? null : s.selectedJobId,
      }));
    },

    selectJob: (id) => set({ selectedJobId: id, compareOverrideAId: null }),

    setCompareOverrideA: (mediaId) => set({ compareOverrideAId: mediaId }),

    reloadParamsFromJob: async (job) => {
      let parsed: Partial<CompileRequest> = {};
      try {
        parsed = JSON.parse(job.spec_json || '{}') as Partial<CompileRequest>;
      } catch {
        return;
      }

      if (Object.keys(get().mediaById).length === 0) {
        await get().refreshMedia();
      }
      const mediaById = get().mediaById;
      const nextMode = (['video', 'swap', 'image', 'upscale'].includes(String(parsed.mode ?? job.mode))
        ? String(parsed.mode ?? job.mode)
        : get().mode) as WorkbenchMode;

      const rebuilt: MediaAttachment[] = [];
      const seenRoleAsset = new Set<string>();
      const pushAsset = (mediaID: string | undefined, role: AttachmentRole, opts: { sizeSpec?: string; promptOnly?: boolean; windowScope?: string } = {}) => {
        if (!mediaID) return;
        const asset = mediaById[mediaID];
        if (!asset) return;
        const key = `${role}:${mediaID}`;
        if (seenRoleAsset.has(key)) return;
        seenRoleAsset.add(key);
        rebuilt.push({
          id: `att_${mediaID}_${rebuilt.length}`,
          asset,
          role,
          sizeSpec: opts.sizeSpec ?? '',
          promptOnly: Boolean(opts.promptOnly),
          windowScope: opts.windowScope ?? '',
        });
      };

      for (const rf of parsed.refs ?? []) {
        pushAsset(rf.media_id, 'ref', {
          sizeSpec: rf.size_spec,
          promptOnly: rf.prompt_only,
          windowScope: rf.window_scope,
        });
      }
      pushAsset(parsed.first_frame_media_id, 'first_frame');
      pushAsset(parsed.last_frame_media_id, 'last_frame');
      pushAsset(parsed.input_media_id, 'input');
      pushAsset(parsed.audio_media_id, 'audio');
      if (parsed.controlnet?.control_media_id) {
        pushAsset(parsed.controlnet.control_media_id, 'control');
      }

      const nextReq: CompileRequest = syncAttachmentsIntoRequest(rebuilt, {
        ...DEFAULT_REQUEST,
        ...parsed,
        mode: nextMode,
        seed: typeof parsed.seed === 'number' ? parsed.seed : DEFAULT_REQUEST.seed,
      });

      let aspect: AspectPreset = 'custom';
      const w = nextReq.width ?? 0;
      const h = nextReq.height ?? 0;
      if (w > 0 && h > 0) {
        const fam = detectFamilyHint(nextReq.checkpoint, nextReq.remake);
        for (const p of ['9:16', '16:9', '1:1'] as const) {
          const d = dimensionsForAspect(p, fam);
          if (d.width === w && d.height === h) {
            aspect = p;
            break;
          }
        }
      }

      set({
        mode: nextMode,
        aspectPreset: aspect,
        attachments: rebuilt,
        request: nextReq,
        selectedJobId: job.id,
        submitError: null,
        hasAttemptedSubmit: false,
      });
    },

    triggerBakeRefMod: async (payload) => {
      const res = await bakeRefMod(payload);
      set((s) => ({
        jobs: [res.job, ...s.jobs.filter((j) => j.id !== res.job.id)],
      }));
      if (!get().sseConnected) {
        void (async () => {
          for (let i = 0; i < 120; i++) {
            await new Promise((r) => setTimeout(r, 60));
            try {
              const updated = await getJob(res.job.id);
              get().upsertJob(updated);
              if (updated.status === 'completed' || updated.status === 'failed' || updated.status === 'cancelled') {
                if (updated.status === 'completed') {
                  await get().refreshRefMods();
                }
                break;
              }
            } catch {
              break;
            }
          }
        })();
      }
      return res.job;
    },

    triggerFreeVRAM: async () => {
      const res = await freeVRAM();
      set({ telemetry: res.telemetry, engineState: res.engine });
    },

    switchMockProfile: async (profile) => {
      const diag = await setMockProfile(profile);
      const modelsData = await getModels(true);
      set((s) => {
        const installed = modelsData?.inventory?.diffusion_models ?? diag.inventory.diffusion_models;
        const picked = pickCheckpointForMode(s.mode, installed, diag.capabilities);
        return {
          diagnosis: diag,
          modelsData,
          request: picked ? { ...s.request, checkpoint: picked } : s.request,
        };
      });
    },

    saveHFTokenValue: async (token) => {
      const res = await setHFToken(token);
      set((s) => ({
        modelsData: s.modelsData ? { ...s.modelsData, has_hf_token: res.has_hf_token } : s.modelsData,
      }));
    },

    removeHFTokenValue: async () => {
      const res = await clearHFToken();
      set((s) => ({
        modelsData: s.modelsData ? { ...s.modelsData, has_hf_token: res.has_hf_token } : s.modelsData,
      }));
    },

    startDownload: async (payload) => {
      const added = await enqueueDownload(payload);
      set((s) => {
        if (!s.modelsData) return {};
        const map = new Map<string, Download>();
        for (const d of added) map.set(d.id, d);
        for (const d of s.modelsData.downloads) {
          if (!map.has(d.id)) map.set(d.id, d);
        }
        return {
          modelsData: {
            ...s.modelsData,
            downloads: Array.from(map.values()).sort((a, b) => b.created_at - a.created_at),
          },
        };
      });

      // Fallback poller when SSE is unavailable (e.g. headless JSDOM integration tests).
      if (!get().sseConnected && added.length > 0) {
        const pendingIds = new Set(added.map((d) => d.id));
        void (async () => {
          for (let i = 0; i < 120 && pendingIds.size > 0; i++) {
            await new Promise((r) => setTimeout(r, 40));
            try {
              const latest = await listDownloads();
              for (const d of latest) {
                if (pendingIds.has(d.id)) {
                  get().upsertDownload(d);
                  if (d.status === 'completed' || d.status === 'failed' || d.status === 'cancelled') {
                    pendingIds.delete(d.id);
                  }
                }
              }
            } catch {
              break;
            }
          }
          await get().refreshModels(true);
        })();
      }
    },

    abortDownload: async (id, removePart = false) => {
      const updated = await cancelDownload(id, removePart);
      get().upsertDownload(updated);
    },

    attachRefMod: (name) =>
      set((s) => {
        const existing = s.request.refmods ?? [];
        if (existing.some((r) => r.name === name)) return {};
        return {
          request: {
            ...s.request,
            refmods: [...existing, { name, strength: 1.0, copies: 1 }],
          },
        };
      }),

    setPreviewResult: (preview, loading) => set({ preview, previewLoading: loading }),

    setSSEConnected: (connected) => set({ sseConnected: connected }),

    handleSystemHello: (data) =>
      set((s) => ({
        engineState: data.engine ?? s.engineState,
        telemetry: data.telemetry ?? s.telemetry,
      })),

    setEngineState: (snap) => set({ engineState: snap }),
    setTelemetry: (tel) => set({ telemetry: tel }),

    upsertJob: (job) =>
      set((s) => {
        const exists = s.jobs.some((j) => j.id === job.id);
        const jobs = exists ? s.jobs.map((j) => (j.id === job.id ? job : j)) : [job, ...s.jobs];
        return { jobs };
      }),

    updateJobProgress: (jobId, status, stage, progress) =>
      set((s) => ({
        jobs: s.jobs.map((j) => (j.id === jobId ? { ...j, status, stage, progress } : j)),
      })),

    failJob: (jobId, error) =>
      set((s) => ({
        jobs: s.jobs.map((j) => (j.id === jobId ? { ...j, status: 'failed', stage: 'failed', error_msg: error } : j)),
      })),

    appendConsoleLog: (jobId, line) =>
      set((s) => ({
        consoleLogs: [...s.consoleLogs.slice(-799), { jobId, line, ts: Date.now() }],
      })),

    clearConsoleLogs: () => set({ consoleLogs: [] }),

    upsertDownload: (dl) =>
      set((s) => {
        if (!s.modelsData) return {};
        const now = Date.now();
        const prevTracker = s.downloadTrackers[dl.id];
        let speedBps = s.downloadSpeedsBps[dl.id] ?? 0;
        if (dl.status === 'downloading' && prevTracker && now > prevTracker.lastTs && dl.bytes_downloaded >= prevTracker.lastBytes) {
          const dtSec = (now - prevTracker.lastTs) / 1000;
          const dBytes = dl.bytes_downloaded - prevTracker.lastBytes;
          if (dtSec >= 0.05 && dBytes > 0) {
            const inst = dBytes / dtSec;
            speedBps = speedBps > 0 ? speedBps * 0.6 + inst * 0.4 : inst;
          }
        } else if (dl.status !== 'downloading') {
          speedBps = 0;
        }
        const exists = s.modelsData.downloads.some((d) => d.id === dl.id);
        const downloads = exists
          ? s.modelsData.downloads.map((d) => (d.id === dl.id ? dl : d))
          : [dl, ...s.modelsData.downloads];
        return {
          modelsData: { ...s.modelsData, downloads },
          downloadTrackers: { ...s.downloadTrackers, [dl.id]: { lastBytes: dl.bytes_downloaded, lastTs: now } },
          downloadSpeedsBps: { ...s.downloadSpeedsBps, [dl.id]: speedBps },
        };
      }),
  };
});

export function refreshDownloadsPoll() {
  return listDownloads();
}
