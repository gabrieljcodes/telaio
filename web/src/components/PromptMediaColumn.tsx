import { useRef, useState, type DragEvent } from 'react';
import { mediaThumbUrl } from '../api/client';
import type { AttachmentRole, MediaAttachment } from '../api/types';
import { useWorkbenchStore } from '../store/workbenchStore';

const H3_SIX_SECTION_TEMPLATE = `subject_definitions: <Picture 1> is the primary character. Preserve exact facial identity, hair, and proportions from <Picture 1>.
scene_and_setting: Match the spatial framing, depth, and motion of <Video 1>.
appearance_and_wardrobe: Natural fabric texture matching the environment.
action_and_camera: Smooth handheld documentary motion, realistic kinematics.
lighting_and_cinematography: Natural dynamic lighting, crisp grain, coherent shadow falloff.
audio_and_dialogue: Clear environmental acoustics with natural room tone.`;

function computeAutoRefTags(attachments: MediaAttachment[]): Record<string, string> {
  let pic = 0;
  let vid = 0;
  let aud = 0;
  const out: Record<string, string> = {};
  for (const att of attachments) {
    if (att.role === 'first_frame') {
      out[att.id] = '--first-frame';
      continue;
    }
    if (att.role === 'last_frame') {
      out[att.id] = '--last-frame';
      continue;
    }
    if (att.role === 'input') {
      out[att.id] = 'INPUT';
      continue;
    }
    if (att.role === 'audio') {
      out[att.id] = '--audio';
      continue;
    }
    if (att.role === 'control') {
      out[att.id] = '--control';
      continue;
    }
    if (att.asset.media_type === 'image') {
      pic++;
      out[att.id] = `<Picture ${pic}>`;
    } else if (att.asset.media_type === 'video') {
      vid++;
      out[att.id] = `<Video ${vid}>`;
    } else {
      aud++;
      out[att.id] = `<Audio ${aud}>`;
    }
  }
  return out;
}

function formatAssetSpecs(att: MediaAttachment): string {
  const { asset } = att;
  if (asset.media_type === 'image') {
    if (asset.width > 0 && asset.height > 0) {
      return `${asset.width}×${asset.height}`;
    }
    return 'IMAGE';
  }
  if (asset.media_type === 'video') {
    const parts: string[] = [];
    if (asset.frames > 0) parts.push(`${asset.frames}f`);
    if (asset.duration_s > 0) parts.push(`${asset.duration_s.toFixed(2)}s`);
    if (asset.fps > 0) parts.push(`${Math.round(asset.fps)}fps`);
    return parts.length > 0 ? parts.join(' · ') : 'VIDEO';
  }
  return asset.duration_s > 0 ? `${asset.duration_s.toFixed(2)}s · AUDIO` : 'AUDIO';
}

export function PromptMediaColumn() {
  const mode = useWorkbenchStore((s) => s.mode);
  const request = useWorkbenchStore((s) => s.request);
  const preview = useWorkbenchStore((s) => s.preview);
  const attachments = useWorkbenchStore((s) => s.attachments);
  const uploads = useWorkbenchStore((s) => s.uploads);
  const hasAttemptedSubmit = useWorkbenchStore((s) => s.hasAttemptedSubmit);
  const submitting = useWorkbenchStore((s) => s.submitting);
  const submitError = useWorkbenchStore((s) => s.submitError);
  const diagnosis = useWorkbenchStore((s) => s.diagnosis);

  const patchRequest = useWorkbenchStore((s) => s.patchRequest);
  const uploadFiles = useWorkbenchStore((s) => s.uploadFiles);
  const updateAttachment = useWorkbenchStore((s) => s.updateAttachment);
  const moveAttachment = useWorkbenchStore((s) => s.moveAttachment);
  const removeAttachment = useWorkbenchStore((s) => s.removeAttachment);
  const submitRender = useWorkbenchStore((s) => s.submitRender);

  const textareaRef = useRef<HTMLTextAreaElement>(null);
  const fileInputRef = useRef<HTMLInputElement>(null);
  const [dragging, setDragging] = useState(false);

  const family =
    preview?.family ||
    ((request.checkpoint ?? '').toLowerCase().includes('ideogram')
      ? 'ideogram4'
      : request.remake || (request.checkpoint ?? '').toLowerCase().includes('viggle')
        ? 'viggle'
        : 'h3');

  const promptHeader =
    family === 'ideogram4'
      ? 'PROMPT · IDEOGRAM 4.6'
      : family === 'viggle'
        ? 'PROMPT · VIGGLE REMAKE'
        : 'PROMPT · MINIMAX-H3';

  const autoTags = computeAutoRefTags(attachments);
  const picCount = attachments.filter((a) => a.role === 'ref' && a.asset.media_type === 'image').length;
  const vidCount = attachments.filter((a) => a.role === 'ref' && a.asset.media_type === 'video').length;
  const audCount = attachments.filter((a) => a.role === 'ref' && a.asset.media_type === 'audio').length;

  const refTagChips: string[] = [];
  for (let i = 1; i <= Math.max(1, picCount); i++) refTagChips.push(`<Picture ${i}>`);
  for (let i = 1; i <= Math.max(1, vidCount); i++) refTagChips.push(`<Video ${i}>`);
  for (let i = 1; i <= Math.max(1, audCount); i++) refTagChips.push(`<Audio ${i}>`);

  const insertAtCursor = (snippet: string) => {
    const el = textareaRef.current;
    const cur = request.prompt ?? '';
    if (!el) {
      patchRequest({ prompt: cur ? `${cur} ${snippet}` : snippet });
      return;
    }
    const start = el.selectionStart ?? cur.length;
    const end = el.selectionEnd ?? cur.length;
    const before = cur.slice(0, start);
    const after = cur.slice(end);
    const sepBefore = before.length > 0 && !/\s$/.test(before) ? ' ' : '';
    const sepAfter = after.length > 0 && !/^\s/.test(after) ? ' ' : '';
    const nextText = `${before}${sepBefore}${snippet}${sepAfter}${after}`;
    patchRequest({ prompt: nextText });
    const caretPos = (before + sepBefore + snippet).length;
    requestAnimationFrame(() => {
      el.focus();
      el.setSelectionRange(caretPos, caretPos);
    });
  };

  const applyTemplate = () => {
    const cur = (request.prompt ?? '').trim();
    patchRequest({
      prompt: cur ? `${cur}\n\n${H3_SIX_SECTION_TEMPLATE}` : H3_SIX_SECTION_TEMPLATE,
    });
  };

  const handleDrop = (e: DragEvent<HTMLDivElement>) => {
    e.preventDefault();
    e.stopPropagation();
    setDragging(false);
    if (e.dataTransfer.files && e.dataTransfer.files.length > 0) {
      void uploadFiles(e.dataTransfer.files);
    }
  };

  const handleRenderClick = async () => {
    const res = await submitRender();
    if (!res && preview?.errors.some((er) => er.code === 'prompt_required')) {
      textareaRef.current?.focus();
    }
  };

  const visibleErrors = (preview?.errors ?? []).filter(
    (err) => err.code !== 'prompt_required' || hasAttemptedSubmit,
  );
  const visibleWarnings = preview?.warnings ?? [];
  const onlyMissingPrompt =
    (preview?.errors?.length ?? 0) === 1 &&
    preview?.errors[0].code === 'prompt_required' &&
    !hasAttemptedSubmit;

  const blockedHard =
    submitting ||
    (diagnosis !== null && !diagnosis.arch_supported) ||
    (preview !== null && !preview.valid && !onlyMissingPrompt);

  const approxTokens = Math.max(0, Math.round((request.prompt ?? '').length / 3.8));
  const estPeak = preview?.vram_estimate?.estimated_peak_gb ?? 0;
  const isStreaming = Boolean(preview?.vram_estimate?.will_stream || preview?.vram_estimate?.will_auto_window);
  const ctaLabel = mode === 'upscale' ? 'RUN UPSCALE' : `RENDER ${mode.toUpperCase()}`;

  return (
    <aside className="w-full lg:w-[330px] bg-[#0F0F12] lg:border-r border-[#222228] flex flex-col min-h-0 h-full">
      {/* Column Header */}
      <div className="h-[36px] shrink-0 px-3.5 border-b border-[#222228] flex items-center justify-between">
        <span className="font-mono text-[11px] font-medium uppercase tracking-[0.08em] text-[#8A8A93]">
          01 · PROMPT &amp; MEDIA
        </span>
      </div>

      {/* Independent Scrollable Body */}
      <div className="flex-1 min-h-0 overflow-y-auto panel-scroller p-3.5 space-y-4">
        {mode !== 'upscale' ? (
          <section aria-label="Prompt editor" className="space-y-2">
            <div className="flex items-center justify-between gap-2">
              <label
                htmlFor="prompt-input"
                className="font-mono text-[10px] font-medium uppercase tracking-[0.08em] text-[#8A8A93]"
              >
                {promptHeader}
              </label>

              {family === 'ideogram4' ? (
                <button
                  type="button"
                  onClick={() => patchRequest({ snapback: !(request.snapback ?? true) })}
                  className={`font-mono text-[10px] px-2 py-0.5 border rounded-[2px] cursor-pointer tabular-nums ${
                    (request.snapback ?? true)
                      ? 'border-[#45454F] bg-[#1E1E24] text-[#F2F2F2]'
                      : 'border-[#222228] bg-[#16161A] text-[#8A8A93]'
                  }`}
                >
                  SNAPBACK {(request.snapback ?? true) ? 'ON' : 'OFF'}
                </button>
              ) : (
                <button
                  type="button"
                  onClick={applyTemplate}
                  className="font-mono text-[10px] px-1.5 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#8A8A93] hover:text-[#F2F2F2] rounded-[2px] cursor-pointer"
                >
                  6-SEC TEMPLATE
                </button>
              )}
            </div>

            {/* Family-Adaptive Tag / Phrase Insert Pills */}
            {family === 'ideogram4' ? (
              <div className="flex flex-wrap gap-1.5">
                <button
                  type="button"
                  onClick={() => insertAtCursor('the exact subject from the first image')}
                  className="font-mono text-[10.5px] px-2 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
                >
                  + first image ref
                </button>
                <button
                  type="button"
                  onClick={() => insertAtCursor('headline reading "TITLE"')}
                  className="font-mono text-[10.5px] px-2 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
                >
                  + typography
                </button>
              </div>
            ) : (
              <div className="flex flex-wrap gap-1.5">
                {refTagChips.map((tag) => (
                  <button
                    key={tag}
                    type="button"
                    onClick={() => insertAtCursor(tag)}
                    className="font-mono text-[10.5px] px-2 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] hover:border-[#45454F] text-[#D4D4D8] rounded-[2px] cursor-pointer"
                  >
                    {tag}
                  </button>
                ))}
              </div>
            )}

            {/* Prompt Box + Inside Corner Metadata */}
            <div className="relative">
              <textarea
                id="prompt-input"
                ref={textareaRef}
                value={request.prompt ?? ''}
                onChange={(e) => patchRequest({ prompt: e.target.value })}
                placeholder={
                  family === 'ideogram4'
                    ? 'Describe the composition, typography in quotes, or natural edit instructions...'
                    : 'Describe scene, motion, lighting, and sound. Use <Picture 1>, <Video 1>, <Audio 1> to bind attached references...'
                }
                rows={7}
                className="w-full min-h-[168px] p-3 pb-7 font-mono text-[12px] leading-[1.55] tela-textarea placeholder:text-[#55555E]"
              />
              <div className="pointer-events-none absolute right-2.5 bottom-2 font-mono text-[10px] tabular-nums text-[#55555E]">
                {approxTokens} tok · {family}
              </div>
            </div>
          </section>
        ) : (
          <section aria-label="Upscale source summary" className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-1">
            <div className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
              NATIVE 2D/3D UPSCALER
            </div>
            <p className="text-[12px] text-[#8A8A93] leading-relaxed m-0">
              Attach a video or still image below. Output resolution scales directly from source dimensions without text prompting.
            </p>
          </section>
        )}

        {/* References Dropzone & Cards */}
        <section aria-label="Media references" className="space-y-2">
          <div className="flex items-center justify-between">
            <span className="font-mono text-[10px] font-medium uppercase tracking-[0.08em] text-[#8A8A93] tabular-nums">
              REFERENCES ({attachments.length})
            </span>
            <button
              type="button"
              onClick={() => fileInputRef.current?.click()}
              className="font-mono text-[10px] uppercase tracking-[0.06em] px-2 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
            >
              + ADD MEDIA
            </button>
          </div>

          <input
            ref={fileInputRef}
            type="file"
            multiple
            accept="image/*,video/*,audio/*"
            aria-label="Upload reference media"
            className="hidden"
            onChange={(e) => {
              if (e.target.files && e.target.files.length > 0) {
                void uploadFiles(e.target.files);
                e.target.value = '';
              }
            }}
          />

          <div
            onDragOver={(e) => {
              e.preventDefault();
              setDragging(true);
            }}
            onDragLeave={() => setDragging(false)}
            onDrop={handleDrop}
            className={`space-y-2 rounded-[3px] transition-colors ${
              dragging ? 'outline-1 outline-[#F4F4F5] bg-[#1E1E24]/50 p-1.5' : ''
            }`}
          >
            {/* Active Upload Progress Tasks */}
            {uploads.map((u) => {
              const pct = u.totalBytes > 0 ? Math.min(100, Math.round((u.uploadedBytes / u.totalBytes) * 100)) : 0;
              return (
                <div
                  key={u.tempId}
                  className="p-2.5 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-1.5"
                >
                  <div className="flex items-center justify-between font-mono text-[11px]">
                    <span className="truncate text-[#F2F2F2]">{u.fileName}</span>
                    <span className={`tabular-nums ${u.status === 'error' ? 'text-[#F87171]' : 'text-[#8A8A93]'}`}>
                      {u.status === 'error' ? 'ERROR' : `${pct}%`}
                    </span>
                  </div>
                  {u.status === 'error' ? (
                    <div className="font-mono text-[10px] text-[#F87171]">{u.error}</div>
                  ) : (
                    <div className="w-full h-1 bg-[#222228] overflow-hidden">
                      <div className="h-full bg-[#F2F2F2]" style={{ width: `${pct}%` }} />
                    </div>
                  )}
                </div>
              );
            })}

            {attachments.length === 0 && uploads.length === 0 && (
              <button
                type="button"
                onClick={() => fileInputRef.current?.click()}
                className="w-full py-5 px-3 border border-dashed border-[#222228] hover:border-[#45454F] bg-[#121216] hover:bg-[#16161A] rounded-[3px] text-center cursor-pointer space-y-1"
              >
                <div className="font-mono text-[11px] uppercase tracking-[0.06em] text-[#8A8A93]">
                  DROP IMAGE · VIDEO · AUDIO
                </div>
                <div className="font-mono text-[10px] text-[#55555E]">
                  Auto-tagged in order · 8 MiB chunked above 24 MiB
                </div>
              </button>
            )}

            {attachments.map((att, idx) => (
              <div
                key={att.id}
                className="p-2 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-2"
              >
                <div className="flex items-start gap-2.5">
                  <img
                    src={mediaThumbUrl(att.asset.id)}
                    alt={att.asset.orig_name}
                    width={68}
                    height={44}
                    className="w-[68px] h-[44px] object-cover bg-[#050507] border border-[#222228] rounded-[2px] shrink-0"
                  />
                  <div className="min-w-0 flex-1 space-y-0.5">
                    <div className="flex items-center justify-between gap-1">
                      <span className="font-mono text-[10px] px-1.5 py-0.5 bg-[#0F0F12] border border-[#222228] text-[#D4D4D8] rounded-[2px]">
                        {autoTags[att.id]}
                      </span>
                      <div className="flex items-center gap-1 font-mono text-[10px]">
                        <button
                          type="button"
                          onClick={() => moveAttachment(att.id, -1)}
                          disabled={idx === 0}
                          aria-label={`Move ${att.asset.orig_name} up`}
                          className="px-1 text-[#8A8A93] hover:text-[#F2F2F2] disabled:opacity-30 cursor-pointer"
                        >
                          ↑
                        </button>
                        <button
                          type="button"
                          onClick={() => moveAttachment(att.id, 1)}
                          disabled={idx === attachments.length - 1}
                          aria-label={`Move ${att.asset.orig_name} down`}
                          className="px-1 text-[#8A8A93] hover:text-[#F2F2F2] disabled:opacity-30 cursor-pointer"
                        >
                          ↓
                        </button>
                        <button
                          type="button"
                          onClick={() => removeAttachment(att.id)}
                          aria-label={`Remove ${att.asset.orig_name}`}
                          className="px-1 text-[#8A8A93] hover:text-[#F87171] cursor-pointer"
                        >
                          ×
                        </button>
                      </div>
                    </div>
                    <div className="font-mono text-[11px] text-[#F2F2F2] truncate" title={att.asset.orig_name}>
                      {att.asset.orig_name}
                    </div>
                    <div className="font-mono text-[10px] text-[#8A8A93] tabular-nums">
                      {formatAssetSpecs(att)}
                    </div>
                  </div>
                </div>

                {/* Inline Attachment Modifiers */}
                <div className="flex flex-wrap items-center gap-1.5 pt-1 border-t border-[#222228]/70">
                  <select
                    aria-label={`Role for ${att.asset.orig_name}`}
                    value={att.role}
                    onChange={(e) => updateAttachment(att.id, { role: e.target.value as AttachmentRole })}
                    className="h-6 px-1.5 font-mono text-[10px] tela-select"
                  >
                    <option value="ref">ref</option>
                    {mode === 'upscale' && <option value="input">input</option>}
                    {att.asset.media_type === 'image' && mode !== 'image' && mode !== 'upscale' && (
                      <>
                        <option value="first_frame">first-frame</option>
                        <option value="last_frame">last-frame</option>
                      </>
                    )}
                    {att.asset.media_type === 'audio' && <option value="audio">audio-track</option>}
                    {(att.asset.media_type === 'image' || att.asset.media_type === 'video') && mode === 'video' && (
                      <option value="control">control-guide</option>
                    )}
                  </select>

                  {att.role === 'ref' && (att.asset.media_type === 'image' || att.asset.media_type === 'video') && (
                    <select
                      aria-label={`Size modifier for ${att.asset.orig_name}`}
                      value={att.sizeSpec}
                      onChange={(e) => updateAttachment(att.id, { sizeSpec: e.target.value })}
                      className="h-6 px-1.5 font-mono text-[10px] tela-select"
                    >
                      <option value="">auto size</option>
                      <option value="0.23mp">0.23mp</option>
                      <option value="0.28mp">0.28mp</option>
                      <option value="0.92mp">0.92mp</option>
                      {att.asset.media_type === 'image' && (
                        <>
                          <option value="match">:match</option>
                          <option value="max">:max</option>
                        </>
                      )}
                    </select>
                  )}

                  {att.role === 'ref' && family === 'h3' && att.asset.media_type !== 'audio' && (
                    <button
                      type="button"
                      onClick={() => updateAttachment(att.id, { promptOnly: !att.promptOnly })}
                      aria-pressed={att.promptOnly}
                      className={`h-6 px-1.5 font-mono text-[10px] border rounded-[2px] cursor-pointer ${
                        att.promptOnly
                          ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
                          : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93]'
                      }`}
                    >
                      :prompt
                    </button>
                  )}
                </div>
              </div>
            ))}
          </div>

          {/* Video Audio Condition Mode */}
          {(mode === 'video' || mode === 'swap') && (
            <div className="pt-1 flex items-center justify-between gap-2">
              <span className="font-mono text-[10px] uppercase tracking-[0.06em] text-[#8A8A93]">AUDIO</span>
              <div className="flex border border-[#222228] rounded-[2px] bg-[#16161A]">
                {(['auto', 'forced', 'generate', 'none'] as const).map((aMode) => {
                  const active = (request.audio ?? 'auto') === aMode;
                  return (
                    <button
                      key={aMode}
                      type="button"
                      onClick={() => patchRequest({ audio: aMode })}
                      className={`px-2 py-0.5 font-mono text-[10px] uppercase cursor-pointer ${
                        active ? 'bg-[#F2F2F2] text-[#09090B] font-semibold' : 'text-[#8A8A93] hover:text-[#F2F2F2]'
                      }`}
                    >
                      {aMode}
                    </button>
                  );
                })}
              </div>
            </div>
          )}
        </section>
      </div>

      {/* Sticky Footer with Live Estimate, Errors & Inverted Primary CTA */}
      <footer className="shrink-0 border-t border-[#222228] bg-[#0B0B0E] p-3.5 space-y-2.5">
        <div className="flex items-center justify-between font-mono text-[11px] tabular-nums">
          <span className="text-[#8A8A93]">
            EST ·{' '}
            <strong className={isStreaming ? 'text-[#FBBF24]' : 'text-[#F2F2F2]'}>
              {estPeak > 0 ? `${estPeak.toFixed(1)} GB` : '—'}
            </strong>
          </span>
          <span className={isStreaming ? 'text-[#FBBF24]' : 'text-[#8A8A93]'}>
            {preview?.vram_estimate?.will_auto_window
              ? 'Auto-Windowing'
              : isStreaming
                ? 'Block Stream'
                : request.spark === 'on'
                  ? 'Spark'
                  : 'Resident'}
          </span>
        </div>

        {(visibleErrors.length > 0 || visibleWarnings.length > 0 || submitError) && (
          <div className="space-y-1 max-h-24 overflow-y-auto panel-scroller pr-1">
            {submitError && (
              <div className="font-mono text-[10.5px] text-[#F87171] leading-snug">{submitError}</div>
            )}
            {visibleErrors.map((err, i) => (
              <div key={`${err.code}-${i}`} className="font-mono text-[10.5px] text-[#F87171] leading-snug">
                [ERR] {err.message}
              </div>
            ))}
            {visibleWarnings.map((w, i) => (
              <div key={`${w.code}-${i}`} className="font-mono text-[10.5px] text-[#FBBF24] leading-snug">
                [WARN] {w.message}
              </div>
            ))}
          </div>
        )}

        <button
          type="button"
          onClick={handleRenderClick}
          disabled={blockedHard}
          className="w-full h-10 bg-[#F2F2F2] text-[#09090B] hover:bg-white disabled:opacity-40 disabled:cursor-not-allowed font-mono text-[12px] font-semibold uppercase tracking-[0.08em] rounded-[3px] cursor-pointer"
        >
          {submitting ? 'SUBMITTING...' : ctaLabel}
        </button>
      </footer>
    </aside>
  );
}
