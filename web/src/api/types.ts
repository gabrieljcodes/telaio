export type WorkbenchMode = 'video' | 'swap' | 'image' | 'upscale';

export interface AuthCheckResponse {
  auth_required: boolean;
  authenticated: boolean;
}

export interface BinaryCapabilities {
  has_serve: boolean;
  has_serve_api_key_file: boolean;
  has_serve_allow_local_paths: boolean;
  has_serve_events_sse: boolean;
  has_ideogram: boolean;
  has_upscaler: boolean;
  has_latent_upscaler: boolean;
  has_plato_key: boolean;
  has_controlnet: boolean;
  has_dials: boolean;
  has_refmod: boolean;
  has_quantize: boolean;
}

export interface DoctorGPU {
  ok: boolean;
  device: number;
  name: string;
  cc: number;
  support: string;
  vram_free_mb: number;
  vram_total_mb: number;
  driver_version: number;
  runtime_version: number;
}

export interface DoctorHost {
  os?: string;
  ram_total_mb: number;
  ram_avail_mb: number;
}

export interface DoctorCheckpoint {
  name: string;
  family?: string;
  format?: string;
  bytes: number;
  upscaler?: boolean;
  capabilities?: {
    image: boolean;
    video: boolean;
    audio: boolean;
  };
}

export interface DoctorReport {
  ok: boolean;
  version?: string;
  abi_version: number;
  gpu: DoctorGPU;
  host: DoctorHost;
  media: {
    ffmpeg: boolean;
    ffprobe: boolean;
    codec_gazer: boolean;
    version?: string;
  };
  models: {
    dir: string;
    write_dir: string;
    checkpoints: DoctorCheckpoint[];
    free_bytes?: number;
  };
}

export interface ModelInventory {
  diffusion_models: string[];
  upscale_models: string[];
  text_encoders: string[];
  vaes: string[];
  loras: string[];
  refmods: string[];
  plato_keys: string[];
  model_patches: string[];
  latent_upscale_models: string[];
  dials: string[];
  free_bytes: number;
}

export interface SystemDiagnosis {
  telaio_version?: string;
  mock_mode: boolean;
  mock_profile?: string;
  tela_found: boolean;
  tela_bin?: string;
  tela_version?: string;
  abi_version: number;
  arch_supported: boolean;
  arch_warning?: string;
  capabilities: BinaryCapabilities;
  doctor?: DoctorReport;
  inventory: ModelInventory;
  checked_at: number;
}

export interface GPUTelemetry {
  gpu_name: string;
  cc: number;
  vram_used_mb: number;
  vram_free_mb: number;
  vram_total_mb: number;
  ram_avail_mb: number;
  ram_total_mb: number;
  util_pct: number;
  temp_c: number;
  source: string;
}

export interface EngineStateSnapshot {
  state: 'idle' | 'starting' | 'ready' | 'switching_profile' | 'parking_vram' | 'stopped' | 'error';
  profile_hash?: string;
  active_model?: string;
  mock_mode: boolean;
  mock_profile?: string;
  message?: string;
  updated_at: number;
}

export interface MediaAsset {
  id: string;
  kind: 'upload' | 'output' | 'thumb';
  media_type: 'image' | 'video' | 'audio';
  orig_name: string;
  rel_path: string;
  sha256: string;
  bytes: number;
  width: number;
  height: number;
  frames: number;
  fps: number;
  duration_s: number;
  has_audio: boolean;
  created_at: number;
}

export interface UploadSession {
  id: string;
  orig_name: string;
  total_bytes: number;
  chunk_size: number;
  total_chunks: number;
  received_chunks: number[];
  bytes_received: number;
  expires_at: number;
}

export interface RefInput {
  media_id: string;
  size_spec?: string;
  window_scope?: string;
  prompt_only?: boolean;
}

export interface RefModInput {
  name: string;
  strength?: number;
  copies?: number;
}

export interface LoRAInput {
  name: string;
  strength?: number;
  mode?: string;
}

export interface UpscalerInput {
  model: string;
  scale?: number;
  quant?: string;
  vae?: string;
  detail?: number;
  interval?: number;
  color_fix?: string;
  batch?: number;
  overlap?: number;
  tile?: number;
  tile_overlap?: number;
  noise?: number;
  seed?: number;
}

export interface LatentUpscalerInput {
  model: string;
  split_steps?: string;
  size?: string;
  scale?: number;
  denoise?: number;
}

export interface ControlNetInput {
  model: string;
  control_media_id: string;
  strength?: number;
  start?: number;
  end?: number;
}

export interface InpaintInput {
  canvas_media_id: string;
  mask_media_id?: string;
  mask_invert?: boolean;
  mask_grow_px?: number;
  mask_feather_px?: number;
  denoise?: number;
  diff_diffusion?: string;
  facefix?: boolean;
}

export interface CompileRequest {
  mode: string;
  checkpoint?: string;
  prompt?: string;
  prompt_neg?: string;

  refs?: RefInput[];
  refmods?: RefModInput[];
  input_media_id?: string;
  first_frame_media_id?: string;
  last_frame_media_id?: string;
  dub_media_id?: string;

  loras?: LoRAInput[];
  dwd_adapter?: string;
  dials?: string[];
  text_encoder?: string;
  plato_key?: string;

  video_vae?: string;
  image_vae?: string;
  audio_vae?: string;
  vae?: string;

  dit_quant?: string;
  text_quant?: string;
  attn_quant?: string;
  vae_enc_quant?: string;
  vae_dec_quant?: string;

  size?: string;
  width?: number;
  height?: number;
  frames?: number;
  seconds?: number;
  seed: number;

  sampler?: string;
  steps?: number;
  knots?: string;
  cfg?: number;
  shift?: string;
  guidance?: string;
  slg?: string;

  audio?: string;
  audio_media_id?: string;
  audio_window?: string;

  snapback?: boolean;
  remake?: boolean;
  remake_variant?: string;
  pins?: string;
  keyframe_until?: number;

  spark?: string;
  spark_topk?: number;
  spark_warmup?: number;
  spark_min_rows?: number;
  spark_tau?: number;
  spark_reblock_reuse?: string;

  step_cache?: string;
  step_cache_thresh?: number;
  ref_cache?: string;
  ref_tokens?: string;
  ref_vlm_drop?: string;
  cuda_graph?: string;
  swiglu_quant?: string;

  window_frames?: number;
  window_overlap?: number;
  window_blend?: string;
  window_rope?: string;

  vram_budget?: string;
  ram_budget?: string;
  gpu_limit?: string;

  crf?: number;
  pix_fmt?: string;

  post_upscale?: UpscalerInput;
  latent_upscale?: LatentUpscalerInput;
  controlnet?: ControlNetInput;
  inpaint?: InpaintInput;
  shots_json?: string;
}

export interface CompileIssue {
  code: string;
  field?: string;
  message: string;
}

export interface VRAMEstimate {
  resident_weights_gb: number;
  activations_gb: number;
  estimated_peak_gb: number;
  effective_budget_gb?: number;
  will_stream: boolean;
  will_auto_window: boolean;
  summary: string;
}

export interface CompileResult {
  valid: boolean;
  mode: string;
  family: string;
  execution_strategy: string;
  serve_endpoint?: string;
  engine_profile_hash?: string;
  startup_args?: string[];
  serve_payload?: Record<string, unknown>;
  cli_args: string[];
  cli_command: string;
  output_ext: string;
  width?: number;
  height?: number;
  frames?: number;
  snapped_from_frames?: number;
  window_count?: number;
  resolved_seed: number;
  compare_media_id?: string;
  vram_estimate: VRAMEstimate;
  warnings: CompileIssue[];
  errors: CompileIssue[];
}

export interface Job {
  id: string;
  mode: string;
  status: 'queued' | 'running' | 'completed' | 'failed' | 'cancelled';
  progress: number;
  stage: string;
  profile_hash: string;
  execution_path: string;
  spec_json: string;
  cli_command: string;
  output_media_id?: string;
  compare_media_id?: string;
  metrics_json: string;
  error_msg?: string;
  created_at: number;
  started_at?: number;
  completed_at?: number;
}

export interface CatalogItemView {
  id: string;
  name: string;
  category: string;
  filename: string;
  size_bytes: number;
  group: string;
  family: string;
  role?: string;
  precision?: string;
  gated: boolean;
  hf_repo: string;
  hf_path: string;
  min_cc?: number;
  badge?: string;
  description: string;
  installed: boolean;
  compatible: boolean;
  incompatible_reason?: string;
  recommended: boolean;
}

export interface SmartBundleView {
  id: string;
  name: string;
  family: string;
  tagline: string;
  description: string;
  item_ids: string[];
  gated: boolean;
  installed: boolean;
  compatible: boolean;
  incompatible_reason?: string;
  recommended: boolean;
  total_bytes: number;
  missing_bytes: number;
  missing_item_ids: string[];
  fits_disk: boolean;
}

export interface CatalogView {
  items: CatalogItemView[];
  bundles: SmartBundleView[];
  free_bytes: number;
  gpu_name?: string;
  gpu_cc?: number;
  vram_total_mb?: number;
}

export interface Download {
  id: string;
  catalog_id: string;
  hf_repo: string;
  hf_path: string;
  target_path: string;
  part_path: string;
  status: 'queued' | 'downloading' | 'completed' | 'failed' | 'cancelled';
  bytes_total: number;
  bytes_downloaded: number;
  etag: string;
  accept_ranges: boolean;
  error_msg?: string;
  created_at: number;
  updated_at: number;
}

export interface ModelsResponse {
  has_hf_token: boolean;
  models_dir: string;
  extra_models_dirs: string[];
  inventory: ModelInventory;
  catalog: CatalogView;
  downloads: Download[];
}

export interface RefModInfo {
  name: string;
  label?: string;
  kind?: string;
  concept?: string;
  description?: string;
  size_bytes: number;
  members?: number;
  source: 'disk' | 'mock';
}

export interface RecipeView {
  id: string;
  name: string;
  mode: string;
  params: Partial<CompileRequest>;
  pinned: boolean;
  builtin: boolean;
  created_at: number;
}

export type AttachmentRole = 'ref' | 'first_frame' | 'last_frame' | 'input' | 'audio' | 'control';

export interface MediaAttachment {
  id: string;
  asset: MediaAsset;
  role: AttachmentRole;
  sizeSpec: string;
  promptOnly: boolean;
  windowScope: string;
}

export interface UploadTask {
  tempId: string;
  fileName: string;
  totalBytes: number;
  uploadedBytes: number;
  status: 'uploading' | 'error';
  error?: string;
}
