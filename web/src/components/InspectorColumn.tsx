import { useState, type FormEvent } from 'react';
import type { LoRAInput } from '../api/types';
import { useWorkbenchStore, type AspectPreset } from '../store/workbenchStore';

const FRAME_PRESETS = [
  { frames: 22, label: '22f (0.92s)' },
  { frames: 73, label: '73f (3.04s)' },
  { frames: 124, label: '124f (5.17s)' },
  { frames: 243, label: '243f (10.12s)' },
];

const BUDGET_TIERS = ['auto', '3gb', '6gb', '8gb', '12gb', '16gb', '24gb'];

function alignTo32(v: number): number {
  if (!Number.isFinite(v) || v <= 0) return 32;
  const snapped = Math.round(v / 32) * 32;
  return Math.max(256, Math.min(4096, snapped));
}

function randomPositiveSeed(): number {
  return Math.floor(1 + Math.random() * 2147483640);
}

export function InspectorColumn() {
  const mode = useWorkbenchStore((s) => s.mode);
  const aspectPreset = useWorkbenchStore((s) => s.aspectPreset);
  const request = useWorkbenchStore((s) => s.request);
  const preview = useWorkbenchStore((s) => s.preview);
  const diagnosis = useWorkbenchStore((s) => s.diagnosis);
  const modelsData = useWorkbenchStore((s) => s.modelsData);
  const recipes = useWorkbenchStore((s) => s.recipes);
  const attachments = useWorkbenchStore((s) => s.attachments);
  const refmods = useWorkbenchStore((s) => s.refmods);

  const setAspectPreset = useWorkbenchStore((s) => s.setAspectPreset);
  const patchRequest = useWorkbenchStore((s) => s.patchRequest);
  const applyRecipe = useWorkbenchStore((s) => s.applyRecipe);
  const saveCurrentRecipe = useWorkbenchStore((s) => s.saveCurrentRecipe);

  const [selectedRecipeId, setSelectedRecipeId] = useState('');
  const [savingRecipe, setSavingRecipe] = useState(false);
  const [recipeName, setRecipeName] = useState('');

  const caps = diagnosis?.capabilities;
  const inv = modelsData?.inventory ?? diagnosis?.inventory;
  const diffusionModels = inv?.diffusion_models ?? [];

  const nonUpscalers = diffusionModels.filter((n) => !n.toLowerCase().includes('relayvsr') && !n.toLowerCase().includes('seedvr2'));
  let filteredCheckpoints = nonUpscalers.filter((name) => {
    const low = name.toLowerCase();
    if (mode === 'image') return low.includes('ideogram') || low.includes('image') || low.includes('fl2va');
    if (mode === 'swap') return !low.includes('ideogram') && !low.includes('h3_image') && !low.includes('h3-image');
    return !low.includes('ideogram') && !low.includes('h3_image') && !low.includes('h3-image');
  });
  if (filteredCheckpoints.length === 0) {
    filteredCheckpoints = nonUpscalers;
  }

  const checkpointOptions =
    request.checkpoint && !filteredCheckpoints.includes(request.checkpoint)
      ? [request.checkpoint, ...filteredCheckpoints]
      : filteredCheckpoints;

  const family =
    preview?.family ||
    ((request.checkpoint ?? '').toLowerCase().includes('ideogram')
      ? 'ideogram4'
      : request.remake || (request.checkpoint ?? '').toLowerCase().includes('viggle')
        ? 'viggle'
        : 'h3');

  const isIdeogram = family === 'ideogram4';
  const isViggle = family === 'viggle';
  const isVideoMode = mode === 'video' || mode === 'swap';

  const modeRecipes = recipes.filter((r) => r.mode === mode);

  const handleSaveRecipe = async (e: FormEvent) => {
    e.preventDefault();
    if (!recipeName.trim()) return;
    await saveCurrentRecipe(recipeName.trim());
    setRecipeName('');
    setSavingRecipe(false);
  };

  const loras = request.loras ?? [];
  const updateLoRA = (idx: number, patch: Partial<LoRAInput>) => {
    const next = loras.map((l, i) => (i === idx ? { ...l, ...patch } : l));
    patchRequest({ loras: next.length > 0 ? next : undefined });
  };
  const addLoRA = () => {
    const first = inv?.loras?.[0] ?? '';
    patchRequest({
      loras: [...loras, { name: first, strength: 1.0, mode: 'auto' }],
    });
  };
  const removeLoRA = (idx: number) => {
    const next = loras.filter((_, i) => i !== idx);
    patchRequest({ loras: next.length > 0 ? next : undefined });
  };

  const upscaleModel = request.post_upscale?.model ?? '';
  const setUpscaleModel = (val: string) => {
    if (!val) {
      patchRequest({ post_upscale: undefined });
      return;
    }
    const scale = val.includes('x4') ? 4 : val.includes('seedvr2') ? request.post_upscale?.scale || 2 : 2;
    patchRequest({
      post_upscale: {
        ...(request.post_upscale ?? {}),
        model: val,
        scale,
        quant: request.post_upscale?.quant || 'int8',
      },
    });
  };

  const width = request.width ?? 0;
  const height = request.height ?? 0;
  const mpLabel = width > 0 && height > 0 ? `${((width * height) / 1_000_000).toFixed(2)} MP · 32px` : 'Auto (match ref)';
  const effectiveFrames = preview?.frames && preview.frames > 0 ? preview.frames : request.frames ?? 73;

  return (
    <aside className="w-full lg:w-[320px] bg-[#0F0F12] lg:border-l border-[#222228] flex flex-col min-h-0 h-full">
      <div className="h-[36px] shrink-0 px-3.5 border-b border-[#222228] flex items-center justify-between">
        <span className="font-mono text-[11px] font-medium uppercase tracking-[0.08em] text-[#8A8A93]">
          03 · INSPECTOR
        </span>
      </div>

      <div className="flex-1 min-h-0 overflow-y-auto panel-scroller divide-y divide-[#222228]">
        {/* PRESET */}
        <section className="p-3.5 space-y-2">
          <div className="flex items-center justify-between">
            <label htmlFor="preset-select" className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
              PRESET
            </label>
            <button
              type="button"
              onClick={() => setSavingRecipe((v) => !v)}
              className="font-mono text-[10px] text-[#8A8A93] hover:text-[#F2F2F2] cursor-pointer"
            >
              {savingRecipe ? 'CANCEL' : '+ SAVE'}
            </button>
          </div>

          <select
            id="preset-select"
            value={selectedRecipeId}
            onChange={(e) => {
              const id = e.target.value;
              setSelectedRecipeId(id);
              const found = recipes.find((r) => r.id === id);
              if (found) applyRecipe(found);
            }}
            className="w-full h-8 px-2.5 font-mono text-[11.5px] tela-select"
          >
            <option value="">Custom parameters</option>
            {modeRecipes.map((r) => (
              <option key={r.id} value={r.id}>
                {r.name}
                {r.builtin ? ' · built-in' : ''}
              </option>
            ))}
          </select>

          {savingRecipe && (
            <form onSubmit={handleSaveRecipe} className="flex gap-1.5">
              <input
                type="text"
                placeholder="Recipe name..."
                value={recipeName}
                onChange={(e) => setRecipeName(e.target.value)}
                className="flex-1 h-7 px-2 font-mono text-[11px] tela-input"
              />
              <button
                type="submit"
                className="h-7 px-2.5 bg-[#F2F2F2] text-[#09090B] font-mono text-[10px] font-semibold uppercase rounded-[2px] cursor-pointer"
              >
                SAVE
              </button>
            </form>
          )}
        </section>

        {/* PIPELINE */}
        <section className="p-3.5 space-y-3">
          <div className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
            PIPELINE
          </div>

          {mode !== 'upscale' && (
            <>
              <div className="space-y-1">
                <label htmlFor="ckpt-select" className="block font-mono text-[10.5px] text-[#8A8A93]">
                  Checkpoint
                </label>
                <select
                  id="ckpt-select"
                  value={request.checkpoint ?? ''}
                  onChange={(e) => patchRequest({ checkpoint: e.target.value })}
                  className="w-full h-8 px-2 font-mono text-[11px] tela-select"
                >
                  {checkpointOptions.map((c) => (
                    <option key={c} value={c}>
                      {c}
                    </option>
                  ))}
                </select>
              </div>

              {/* Quantization */}
              <div className="grid grid-cols-3 gap-1.5">
                <div>
                  <label htmlFor="dit-quant" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    DiT
                  </label>
                  <select
                    id="dit-quant"
                    value={request.dit_quant ?? 'auto'}
                    onChange={(e) => patchRequest({ dit_quant: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="auto">auto</option>
                    <option value="int8">int8</option>
                    <option value="bf16">bf16</option>
                    {!isIdeogram && (
                      <>
                        <option value="w4a8">w4a8</option>
                        <option value="nvfp4">nvfp4</option>
                        <option value="nvfp4a8">nvfp4a8</option>
                      </>
                    )}
                  </select>
                </div>

                <div>
                  <label htmlFor="text-quant" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Text
                  </label>
                  <select
                    id="text-quant"
                    value={request.text_quant ?? 'auto'}
                    onChange={(e) => patchRequest({ text_quant: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="auto">auto</option>
                    <option value="int8">int8</option>
                    <option value="w4a8">w4a8</option>
                    <option value="nvfp4a8">nvfp4a8</option>
                    <option value="bf16">bf16</option>
                  </select>
                </div>

                <div>
                  <label htmlFor="attn-quant" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Attn
                  </label>
                  <select
                    id="attn-quant"
                    disabled={isIdeogram}
                    value={request.attn_quant ?? 'auto'}
                    onChange={(e) => patchRequest({ attn_quant: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="auto">auto</option>
                    <option value="int8">int8</option>
                    <option value="fp8">fp8</option>
                    <option value="fp4">fp4</option>
                  </select>
                </div>
              </div>

              {/* LoRA Stacking */}
              {!isIdeogram && !isViggle && (
                <div className="space-y-1.5">
                  <div className="flex items-center justify-between">
                    <span className="font-mono text-[10.5px] text-[#8A8A93]">LoRA &amp; Strength</span>
                    <button
                      type="button"
                      onClick={addLoRA}
                      className="font-mono text-[10px] text-[#8A8A93] hover:text-[#F2F2F2] cursor-pointer"
                    >
                      + ADD LORA
                    </button>
                  </div>

                  {loras.length === 0 ? (
                    <div className="px-2 py-1.5 bg-[#16161A] border border-[#222228] rounded-[2px] font-mono text-[10.5px] text-[#55555E]">
                      none (base trajectory)
                    </div>
                  ) : (
                    loras.map((lr, idx) => (
                      <div key={idx} className="p-2 bg-[#16161A] border border-[#222228] rounded-[2px] space-y-1.5">
                        <div className="flex items-center gap-1">
                          <select
                            aria-label={`LoRA ${idx + 1} model`}
                            value={lr.name}
                            onChange={(e) => updateLoRA(idx, { name: e.target.value })}
                            className="min-w-0 flex-1 h-7 px-1.5 font-mono text-[10.5px] tela-select"
                          >
                            <option value="">Select LoRA...</option>
                            {(inv?.loras ?? []).map((name) => (
                              <option key={name} value={name}>
                                {name}
                              </option>
                            ))}
                          </select>
                          <button
                            type="button"
                            onClick={() => removeLoRA(idx)}
                            aria-label="Remove LoRA"
                            className="h-7 px-1.5 text-[#8A8A93] hover:text-[#F87171] font-mono text-[11px] cursor-pointer"
                          >
                            ×
                          </button>
                        </div>

                        <div className="flex items-center gap-1.5">
                          <input
                            type="number"
                            step="0.05"
                            min="0"
                            max="2"
                            aria-label={`LoRA ${idx + 1} strength`}
                            value={lr.strength ?? 1.0}
                            onChange={(e) => updateLoRA(idx, { strength: parseFloat(e.target.value) || 0 })}
                            className="w-20 h-6 px-1.5 font-mono text-[10.5px] tabular-nums tela-input"
                          />
                          <select
                            aria-label={`LoRA ${idx + 1} mode`}
                            value={lr.mode ?? 'auto'}
                            onChange={(e) => updateLoRA(idx, { mode: e.target.value })}
                            className="flex-1 h-6 px-1.5 font-mono text-[10.5px] tela-select"
                          >
                            <option value="auto">auto</option>
                            <option value="branch">:branch</option>
                            <option value="fold">:fold</option>
                            <option value="ref">:ref</option>
                          </select>
                        </div>
                      </div>
                    ))
                  )}
                </div>
              )}

              {/* Text Encoder & Plato Key */}
              {!isIdeogram && (
                <div className="grid grid-cols-2 gap-1.5">
                  <div>
                    <label htmlFor="te-select" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                      Text Encoder
                    </label>
                    <select
                      id="te-select"
                      value={request.text_encoder ?? ''}
                      onChange={(e) => patchRequest({ text_encoder: e.target.value || undefined })}
                      className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                    >
                      <option value="">auto</option>
                      {(inv?.text_encoders ?? []).map((te) => (
                        <option key={te} value={te}>
                          {te}
                        </option>
                      ))}
                    </select>
                  </div>

                  <div>
                    <label htmlFor="pk-select" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                      Plato Key
                    </label>
                    <select
                      id="pk-select"
                      disabled={caps ? !caps.has_plato_key : false}
                      value={request.plato_key ?? ''}
                      onChange={(e) => patchRequest({ plato_key: e.target.value || undefined })}
                      className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                    >
                      <option value="">{caps && !caps.has_plato_key ? 'requires 0.5.20+' : 'none'}</option>
                      {(inv?.plato_keys ?? []).map((pk) => (
                        <option key={pk} value={pk}>
                          {pk}
                        </option>
                      ))}
                    </select>
                  </div>
                </div>
              )}
            </>
          )}

          {/* Post-Upscale (Inline Chain or Primary Upscale Selector) */}
          <div className="space-y-1.5">
            <div className="flex items-center justify-between">
              <label htmlFor="upscaler-select" className="font-mono text-[10.5px] text-[#8A8A93]">
                {mode === 'upscale' ? 'Upscaler Model' : 'Post-Upscale'}
              </label>
              {caps && !caps.has_upscaler && (
                <span className="font-mono text-[9.5px] text-[#FBBF24]">REQUIRES 0.5.20+</span>
              )}
            </div>
            <div className="grid grid-cols-[1fr_auto] gap-1.5">
              <select
                id="upscaler-select"
                disabled={caps ? !caps.has_upscaler : false}
                value={upscaleModel}
                onChange={(e) => setUpscaleModel(e.target.value)}
                className="h-7 px-2 font-mono text-[10.5px] tela-select"
              >
                {mode !== 'upscale' && <option value="">Off</option>}
                <option value="relayvsr-x2">RelayVSR ×2</option>
                <option value="relayvsr-x4">RelayVSR ×4</option>
                <option value="seedvr2">SeedVR2 3B</option>
                <option value="seedvr2-7b">SeedVR2 7B Sharp</option>
              </select>

              {upscaleModel && (
                <select
                  aria-label="Upscaler quantization"
                  value={request.post_upscale?.quant ?? 'int8'}
                  onChange={(e) =>
                    patchRequest({
                      post_upscale: {
                        ...(request.post_upscale ?? { model: upscaleModel }),
                        quant: e.target.value,
                      },
                    })
                  }
                  className="h-7 px-2 font-mono text-[10px] uppercase tela-select"
                >
                  <option value="int8">INT8</option>
                  <option value="bf16">BF16</option>
                </select>
              )}
            </div>
          </div>
        </section>

        {/* CANVAS & DURATION */}
        <section className="p-3.5 space-y-3">
          <div className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
            CANVAS &amp; DURATION
          </div>

          {mode !== 'upscale' && (
            <>
              <div className="grid grid-cols-4 border border-[#222228] rounded-[2px] bg-[#16161A]">
                {(['9:16', '16:9', '1:1', 'custom'] as AspectPreset[]).map((p) => {
                  const active = aspectPreset === p;
                  return (
                    <button
                      key={p}
                      type="button"
                      onClick={() => setAspectPreset(p)}
                      aria-pressed={active}
                      className={`h-7 font-mono text-[10.5px] cursor-pointer ${
                        active
                          ? 'bg-[#F2F2F2] text-[#09090B] font-semibold'
                          : 'text-[#8A8A93] hover:bg-[#1E1E24] hover:text-[#F2F2F2]'
                      }`}
                    >
                      {p === 'custom' ? 'Custom' : p}
                    </button>
                  );
                })}
              </div>

              <div className="space-y-1">
                <div className="flex items-center justify-between font-mono text-[10.5px]">
                  <span className="text-[#8A8A93]">Resolution</span>
                  <span className="text-[#D4D4D8] tabular-nums">{mpLabel}</span>
                </div>

                <div className="flex items-center gap-1.5">
                  <input
                    type="number"
                    step={32}
                    min={256}
                    max={4096}
                    aria-label="Width pixels"
                    value={width || ''}
                    placeholder="auto"
                    onChange={(e) => {
                      const n = parseInt(e.target.value, 10);
                      setAspectPreset('custom');
                      patchRequest({ width: Number.isNaN(n) ? 0 : n });
                    }}
                    onBlur={(e) => {
                      const n = parseInt(e.target.value, 10);
                      if (!Number.isNaN(n) && n > 0) patchRequest({ width: alignTo32(n) });
                    }}
                    className="w-full h-7 px-2 font-mono text-[11px] tabular-nums tela-input"
                  />
                  <span className="font-mono text-[11px] text-[#55555E]">×</span>
                  <input
                    type="number"
                    step={32}
                    min={256}
                    max={4096}
                    aria-label="Height pixels"
                    value={height || ''}
                    placeholder="auto"
                    onChange={(e) => {
                      const n = parseInt(e.target.value, 10);
                      setAspectPreset('custom');
                      patchRequest({ height: Number.isNaN(n) ? 0 : n });
                    }}
                    onBlur={(e) => {
                      const n = parseInt(e.target.value, 10);
                      if (!Number.isNaN(n) && n > 0) patchRequest({ height: alignTo32(n) });
                    }}
                    className="w-full h-7 px-2 font-mono text-[11px] tabular-nums tela-input"
                  />
                </div>
              </div>
            </>
          )}

          {isVideoMode && (
            <div className="space-y-1.5">
              <div className="flex items-center justify-between font-mono text-[10.5px]">
                <label htmlFor="frames-input" className="text-[#8A8A93]">
                  Duration
                </label>
                <span className="text-[#D4D4D8] tabular-nums">
                  {effectiveFrames}f ({(effectiveFrames / 24).toFixed(2)}s · 17k+5)
                </span>
              </div>
              <div className="grid grid-cols-4 gap-1">
                {FRAME_PRESETS.map((fp) => {
                  const active = effectiveFrames === fp.frames;
                  return (
                    <button
                      key={fp.frames}
                      type="button"
                      onClick={() => patchRequest({ frames: fp.frames })}
                      className={`h-6 font-mono text-[10px] tabular-nums border rounded-[2px] cursor-pointer ${
                        active
                          ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
                          : 'border-[#222228] bg-[#16161A] text-[#8A8A93] hover:text-[#F2F2F2]'
                      }`}
                    >
                      {fp.frames}f
                    </button>
                  );
                })}
              </div>
              <input
                id="frames-input"
                type="number"
                min={5}
                max={719}
                value={request.frames ?? 73}
                onChange={(e) => {
                  const v = parseInt(e.target.value, 10);
                  patchRequest({ frames: Number.isNaN(v) ? 73 : v });
                }}
                className="w-full h-7 px-2 font-mono text-[11px] tabular-nums tela-input"
              />
            </div>
          )}

          {/* Seed */}
          <div className="space-y-1">
            <div className="flex items-center justify-between">
              <label htmlFor="seed-input" className="font-mono text-[10.5px] text-[#8A8A93]">
                Seed
              </label>
              <button
                type="button"
                onClick={() => patchRequest({ seed: randomPositiveSeed() })}
                className="h-5 px-2 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] font-mono text-[10px] text-[#D4D4D8] rounded-[2px] cursor-pointer"
              >
                randomize
              </button>
            </div>
            <input
              id="seed-input"
              type="number"
              value={request.seed}
              onChange={(e) => {
                const v = parseInt(e.target.value, 10);
                patchRequest({ seed: Number.isNaN(v) ? -1 : v });
              }}
              className="w-full h-7 px-2 font-mono text-[11px] tabular-nums tela-input"
            />
          </div>

          {/* VRAM & RAM Budgets */}
          <div className="grid grid-cols-2 gap-1.5">
            <div>
              <label htmlFor="vram-budget" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                VRAM Budget
              </label>
              <select
                id="vram-budget"
                value={request.vram_budget ?? 'auto'}
                onChange={(e) => patchRequest({ vram_budget: e.target.value })}
                className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
              >
                {BUDGET_TIERS.map((b) => (
                  <option key={b} value={b}>
                    {b}
                  </option>
                ))}
              </select>
            </div>
            <div>
              <label htmlFor="ram-budget" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                RAM Budget
              </label>
              <select
                id="ram-budget"
                value={request.ram_budget ?? 'auto'}
                onChange={(e) => patchRequest({ ram_budget: e.target.value })}
                className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
              >
                {['auto', '8gb', '12gb', '16gb', '24gb', '32gb'].map((b) => (
                  <option key={b} value={b}>
                    {b}
                  </option>
                ))}
              </select>
            </div>
          </div>
        </section>

        {/* 5 COLLAPSED TECHNICAL ACCORDIONS (Native <details>/<summary>) */}
        <section aria-label="Advanced technical parameters" className="divide-y divide-[#222228]">
          {/* 1. SAMPLING & KNOTS */}
          <details className="inspector-disclosure">
            <summary className="px-3.5 py-2.5 flex items-center justify-between font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#8A8A93] hover:text-[#F2F2F2] hover:bg-[#16161A]">
              <span className="flex items-center gap-2">
                <span className="disclosure-chevron" aria-hidden="true">
                  ▸
                </span>
                <span>SAMPLING &amp; KNOTS</span>
              </span>
            </summary>
            <div className="px-3.5 pb-3.5 pt-1 space-y-2.5">
              <div className="grid grid-cols-2 gap-1.5">
                <div>
                  <label htmlFor="sampler-sel" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Sampler
                  </label>
                  <select
                    id="sampler-sel"
                    disabled={isIdeogram}
                    value={request.sampler ?? 'euler'}
                    onChange={(e) => patchRequest({ sampler: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="euler">euler</option>
                    <option value="lcm">lcm</option>
                    <option value="piflow">piflow</option>
                    <option value="res_2s">res_2s</option>
                    <option value="dpmpp_2m">dpmpp_2m</option>
                  </select>
                </div>
                <div>
                  <label htmlFor="steps-inp" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Steps
                  </label>
                  <input
                    id="steps-inp"
                    type="number"
                    min={1}
                    max={100}
                    value={request.steps ?? (isIdeogram ? 12 : 4)}
                    onChange={(e) => patchRequest({ steps: parseInt(e.target.value, 10) || undefined })}
                    className="w-full h-7 px-2 font-mono text-[10.5px] tabular-nums tela-input"
                  />
                </div>
              </div>

              <div className="grid grid-cols-2 gap-1.5">
                <div>
                  <label htmlFor="cfg-inp" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    CFG
                  </label>
                  <input
                    id="cfg-inp"
                    type="number"
                    step="0.5"
                    min={0}
                    disabled={isIdeogram || isViggle}
                    value={request.cfg ?? 1.0}
                    onChange={(e) => patchRequest({ cfg: parseFloat(e.target.value) })}
                    className="w-full h-7 px-2 font-mono text-[10.5px] tabular-nums tela-input"
                  />
                </div>
                <div>
                  <label htmlFor="shift-inp" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Shift (dual)
                  </label>
                  <input
                    id="shift-inp"
                    type="text"
                    placeholder="e.g. 6/3 or 12/3"
                    disabled={isIdeogram}
                    value={request.shift ?? ''}
                    onChange={(e) => patchRequest({ shift: e.target.value || undefined })}
                    className="w-full h-7 px-2 font-mono text-[10.5px] tabular-nums tela-input"
                  />
                </div>
              </div>

              {!isIdeogram && (
                <div>
                  <label htmlFor="neg-prompt" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Negative Prompt
                  </label>
                  <input
                    id="neg-prompt"
                    type="text"
                    value={request.prompt_neg ?? ''}
                    onChange={(e) => patchRequest({ prompt_neg: e.target.value || undefined })}
                    placeholder="blurry, distorted..."
                    className="w-full h-7 px-2 font-mono text-[10.5px] tela-input"
                  />
                </div>
              )}

              {isViggle && (
                <div className="grid grid-cols-2 gap-1.5">
                  <div>
                    <label htmlFor="remake-var" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                      Remake Variant
                    </label>
                    <select
                      id="remake-var"
                      value={request.remake_variant ?? 'swap'}
                      onChange={(e) => patchRequest({ remake_variant: e.target.value })}
                      className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                    >
                      <option value="swap">swap</option>
                      <option value="edit">edit</option>
                    </select>
                  </div>
                  <div>
                    <label htmlFor="pins-inp" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                      Pins
                    </label>
                    <input
                      id="pins-inp"
                      type="text"
                      value={request.pins ?? 'none,0'}
                      onChange={(e) => patchRequest({ pins: e.target.value || undefined })}
                      className="w-full h-7 px-2 font-mono text-[10.5px] tela-input"
                    />
                  </div>
                </div>
              )}
            </div>
          </details>

          {/* 2. SPARK & TEACACHE */}
          <details className="inspector-disclosure">
            <summary className="px-3.5 py-2.5 flex items-center justify-between font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#8A8A93] hover:text-[#F2F2F2] hover:bg-[#16161A]">
              <span className="flex items-center gap-2">
                <span className="disclosure-chevron" aria-hidden="true">
                  ▸
                </span>
                <span>SPARK &amp; TEACACHE</span>
              </span>
            </summary>
            <div className="px-3.5 pb-3.5 pt-1 space-y-2.5">
              <div className="grid grid-cols-2 gap-1.5">
                <div>
                  <label htmlFor="spark-sel" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Spark Sparse Attn
                  </label>
                  <select
                    id="spark-sel"
                    value={request.spark ?? 'auto'}
                    onChange={(e) => patchRequest({ spark: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="auto">auto</option>
                    <option value="on">on</option>
                    <option value="off">off</option>
                  </select>
                </div>
                <div>
                  <label htmlFor="step-cache-sel" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Step Cache
                  </label>
                  <select
                    id="step-cache-sel"
                    value={request.step_cache ?? 'off'}
                    onChange={(e) => patchRequest({ step_cache: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="off">off</option>
                    <option value="tea">tea</option>
                    <option value="taylor">taylor</option>
                    <option value="reuse">reuse</option>
                  </select>
                </div>
              </div>
              <div>
                <label htmlFor="cuda-graph-sel" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                  CUDA Graph
                </label>
                <select
                  id="cuda-graph-sel"
                  value={request.cuda_graph ?? 'auto'}
                  onChange={(e) => patchRequest({ cuda_graph: e.target.value })}
                  className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                >
                  <option value="auto">auto</option>
                  <option value="on">on</option>
                  <option value="off">off</option>
                </select>
              </div>
            </div>
          </details>

          {/* 3. WINDOWING */}
          <details className="inspector-disclosure">
            <summary className="px-3.5 py-2.5 flex items-center justify-between font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#8A8A93] hover:text-[#F2F2F2] hover:bg-[#16161A]">
              <span className="flex items-center gap-2">
                <span className="disclosure-chevron" aria-hidden="true">
                  ▸
                </span>
                <span>WINDOWING</span>
              </span>
            </summary>
            <div className="px-3.5 pb-3.5 pt-1 space-y-2.5">
              <div className="grid grid-cols-2 gap-1.5">
                <div>
                  <label htmlFor="win-frames" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Window Frames
                  </label>
                  <input
                    id="win-frames"
                    type="number"
                    min={0}
                    value={request.window_frames ?? 0}
                    onChange={(e) => patchRequest({ window_frames: parseInt(e.target.value, 10) || 0 })}
                    className="w-full h-7 px-2 font-mono text-[10.5px] tabular-nums tela-input"
                  />
                </div>
                <div>
                  <label htmlFor="win-blend" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Window Blend
                  </label>
                  <select
                    id="win-blend"
                    value={request.window_blend ?? 'auto'}
                    onChange={(e) => patchRequest({ window_blend: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="auto">auto</option>
                    <option value="pin">pin</option>
                    <option value="average">average</option>
                  </select>
                </div>
              </div>
            </div>
          </details>

          {/* 4. CONTROLNET */}
          <details className="inspector-disclosure">
            <summary className="px-3.5 py-2.5 flex items-center justify-between font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#8A8A93] hover:text-[#F2F2F2] hover:bg-[#16161A]">
              <span className="flex items-center gap-2">
                <span className="disclosure-chevron" aria-hidden="true">
                  ▸
                </span>
                <span>CONTROLNET</span>
              </span>
              {caps && !caps.has_controlnet && (
                <span className="font-mono text-[9.5px] text-[#FBBF24]">0.5.20+</span>
              )}
            </summary>
            <div className="px-3.5 pb-3.5 pt-1 space-y-2">
              {caps && !caps.has_controlnet ? (
                <div className="font-mono text-[10.5px] text-[#FBBF24]">
                  ControlNet requires tela v0.5.20+. Detected {diagnosis?.tela_version || 'older binary'}.
                </div>
              ) : (
                <>
                  <select
                    aria-label="ControlNet model patch"
                    value={request.controlnet?.model ?? ''}
                    onChange={(e) => {
                      const model = e.target.value;
                      if (!model) {
                        patchRequest({ controlnet: undefined });
                      } else {
                        const guide = attachments.find((a) => a.role === 'control')?.asset.id ?? '';
                        patchRequest({
                          controlnet: { model, control_media_id: guide, strength: 1.0, start: 0.0, end: 1.0 },
                        });
                      }
                    }}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="">Off</option>
                    {(inv?.model_patches ?? []).map((mp) => (
                      <option key={mp} value={mp}>
                        {mp}
                      </option>
                    ))}
                  </select>
                  {request.controlnet && (
                    <div className="font-mono text-[10px] text-[#8A8A93]">
                      Assign role "control-guide" on a reference card in Column 01.
                    </div>
                  )}
                </>
              )}
            </div>
          </details>

          {/* 5. ADVANCED SETTINGS */}
          <details className="inspector-disclosure">
            <summary className="px-3.5 py-2.5 flex items-center justify-between font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#8A8A93] hover:text-[#F2F2F2] hover:bg-[#16161A]">
              <span className="flex items-center gap-2">
                <span className="disclosure-chevron" aria-hidden="true">
                  ▸
                </span>
                <span>ADVANCED SETTINGS</span>
              </span>
            </summary>
            <div className="px-3.5 pb-3.5 pt-1 space-y-2.5">
              <div className="grid grid-cols-2 gap-1.5">
                <div>
                  <label htmlFor="gpu-limit-inp" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    GPU Duty Limit
                  </label>
                  <input
                    id="gpu-limit-inp"
                    type="text"
                    placeholder="auto | 75%"
                    value={request.gpu_limit ?? ''}
                    onChange={(e) => patchRequest({ gpu_limit: e.target.value || undefined })}
                    className="w-full h-7 px-2 font-mono text-[10.5px] tela-input"
                  />
                </div>
                <div>
                  <label htmlFor="pixfmt-sel" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
                    Pix Format
                  </label>
                  <select
                    id="pixfmt-sel"
                    value={request.pix_fmt ?? 'yuv420p'}
                    onChange={(e) => patchRequest({ pix_fmt: e.target.value })}
                    className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
                  >
                    <option value="yuv420p">yuv420p</option>
                    <option value="yuv444p">yuv444p</option>
                  </select>
                </div>
              </div>

              {(request.refmods?.length ?? 0) > 0 && (
                <div className="space-y-1">
                  <div className="font-mono text-[10px] text-[#8A8A93]">Attached RefMods</div>
                  {request.refmods?.map((rm) => (
                    <div
                      key={rm.name}
                      className="flex items-center justify-between px-2 py-1 bg-[#16161A] border border-[#222228] rounded-[2px] font-mono text-[10.5px]"
                    >
                      <span className="truncate text-[#D4D4D8]">{rm.name}</span>
                      <button
                        type="button"
                        onClick={() => {
                          const next = (request.refmods ?? []).filter((r) => r.name !== rm.name);
                          patchRequest({ refmods: next.length > 0 ? next : undefined });
                        }}
                        className="text-[#8A8A93] hover:text-[#F87171] cursor-pointer"
                      >
                        ×
                      </button>
                    </div>
                  ))}
                </div>
              )}

              {refmods.length > 0 && (
                <div className="font-mono text-[10px] text-[#55555E]">
                  {refmods.length} RefMod(s) available in REFMODS drawer.
                </div>
              )}
            </div>
          </details>
        </section>
      </div>
    </aside>
  );
}
