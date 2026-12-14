import { useState } from 'react';
import { useWorkbenchStore } from '../store/workbenchStore';
import { ConsoleDrawer } from './ConsoleDrawer';
import { Filmstrip } from './Filmstrip';
import { SplitComparator } from './SplitComparator';

function renderDensityBar(pct: number): string {
  const slots = 16;
  const clamped = Math.max(0, Math.min(100, pct));
  const filled = Math.round((clamped / 100) * slots);
  return '█'.repeat(filled) + '░'.repeat(slots - filled);
}

export function StageColumn() {
  const jobs = useWorkbenchStore((s) => s.jobs);
  const selectedJobId = useWorkbenchStore((s) => s.selectedJobId);
  const compareOverrideAId = useWorkbenchStore((s) => s.compareOverrideAId);
  const mediaById = useWorkbenchStore((s) => s.mediaById);
  const diagnosis = useWorkbenchStore((s) => s.diagnosis);
  const engineState = useWorkbenchStore((s) => s.engineState);
  const preview = useWorkbenchStore((s) => s.preview);

  const triggerFreeVRAM = useWorkbenchStore((s) => s.triggerFreeVRAM);
  const cancelActiveJob = useWorkbenchStore((s) => s.cancelActiveJob);
  const setCompareOverrideA = useWorkbenchStore((s) => s.setCompareOverrideA);
  const setDrawer = useWorkbenchStore((s) => s.setDrawer);

  const [freeing, setFreeing] = useState(false);

  const activeJob = jobs.find((j) => j.status === 'running' || j.status === 'queued') ?? null;
  const selectedJob =
    (selectedJobId ? jobs.find((j) => j.id === selectedJobId) : null) ??
    activeJob ??
    jobs.find((j) => j.status === 'completed') ??
    jobs[0] ??
    null;

  const outputAsset = selectedJob?.output_media_id ? mediaById[selectedJob.output_media_id] : undefined;
  const isVideoOutput =
    outputAsset?.media_type === 'video' ||
    (!outputAsset && (selectedJob?.mode === 'video' || selectedJob?.mode === 'swap'));

  // Resolve Side A: explicit Filmstrip override -> job.compare_media_id -> null
  const mediaAId = compareOverrideAId || selectedJob?.compare_media_id || null;
  const mediaA = mediaAId ? mediaById[mediaAId] : undefined;

  const stageMetaParts: string[] = [];
  if (outputAsset?.orig_name) {
    stageMetaParts.push(outputAsset.orig_name);
  } else if (selectedJob) {
    stageMetaParts.push(selectedJob.id);
  }
  if (outputAsset && outputAsset.width > 0 && outputAsset.height > 0) {
    stageMetaParts.push(`${outputAsset.width}×${outputAsset.height}`);
  } else if (preview?.width && preview?.height) {
    stageMetaParts.push(`${preview.width}×${preview.height}`);
  }
  if (outputAsset?.frames && outputAsset.frames > 1) {
    stageMetaParts.push(`${outputAsset.frames}f`);
  }

  const handleFreeVRAM = async () => {
    setFreeing(true);
    try {
      await triggerFreeVRAM();
    } finally {
      setFreeing(false);
    }
  };

  return (
    <section aria-label="Render stage" className="min-w-0 min-h-0 flex-1 flex flex-col bg-[#050507] h-full">
      {/* Stage Top Header */}
      <div className="h-[36px] shrink-0 px-3.5 bg-[#09090B] border-b border-[#222228] flex items-center justify-between gap-2">
        <div className="min-w-0 flex items-center gap-2 font-mono text-[11px] tabular-nums truncate">
          <span className="font-medium uppercase tracking-[0.08em] text-[#8A8A93]">STAGE</span>
          {stageMetaParts.length > 0 && (
            <span className="text-[#8A8A93] truncate">· {stageMetaParts.join(' · ')}</span>
          )}
        </div>

        <div className="flex items-center gap-2 shrink-0">
          <span className="font-mono text-[10px] uppercase tracking-[0.06em] px-1.5 py-0.5 border border-[#222228] bg-[#0F0F12] text-[#8A8A93] rounded-[2px]">
            {engineState?.state ? engineState.state.replace(/_/g, ' ') : diagnosis?.mock_mode ? 'MOCK' : 'IDLE'}
          </span>
          <button
            type="button"
            onClick={handleFreeVRAM}
            disabled={freeing}
            className="h-6 px-2 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] hover:border-[#45454F] text-[#D4D4D8] font-mono text-[10px] uppercase tracking-[0.06em] rounded-[2px] cursor-pointer disabled:opacity-40"
          >
            {freeing ? 'FREEING...' : 'FREE VRAM'}
          </button>
        </div>
      </div>

      {/* Main Dot-Grid Viewport */}
      <div className="flex-1 min-h-0 stage-dot-grid flex flex-col items-center justify-center p-4 overflow-hidden relative">
        {selectedJob && (selectedJob.status === 'running' || selectedJob.status === 'queued') ? (
          <div className="w-full max-w-[440px] bg-[#0F0F12] border border-[#222228] rounded-[3px] p-5 space-y-3">
            <div className="flex items-center justify-between font-mono text-[11px]">
              <span className="uppercase tracking-[0.08em] text-[#F2F2F2]">
                {selectedJob.status === 'queued' ? 'QUEUED' : `EXECUTING · ${selectedJob.stage.toUpperCase()}`}
              </span>
              <span className="tabular-nums text-[#4ADE80]">{selectedJob.progress}%</span>
            </div>

            <div className="font-mono text-[13px] tracking-[0.04em] text-[#F2F2F2] select-none overflow-hidden">
              {renderDensityBar(selectedJob.progress)}
            </div>

            <div className="flex items-center justify-between pt-1 font-mono text-[10.5px] text-[#8A8A93]">
              <span className="truncate">{selectedJob.id}</span>
              <button
                type="button"
                onClick={() => void cancelActiveJob(selectedJob.id)}
                className="px-2.5 py-1 border border-[#F87171]/50 bg-[#16161A] hover:bg-[#1E1E24] text-[#F87171] uppercase rounded-[2px] cursor-pointer"
              >
                CANCEL JOB
              </button>
            </div>
          </div>
        ) : selectedJob && selectedJob.status === 'failed' ? (
          <div className="w-full max-w-[480px] bg-[#0F0F12] border border-[#F87171]/50 rounded-[3px] p-5 space-y-2.5">
            <div className="font-mono text-[11px] uppercase tracking-[0.08em] text-[#F87171]">
              RENDER FAILED · {selectedJob.id}
            </div>
            <p className="font-mono text-[12px] text-[#D4D4D8] whitespace-pre-wrap break-words m-0">
              {selectedJob.error_msg || 'Unknown execution error'}
            </p>
          </div>
        ) : selectedJob && selectedJob.status === 'completed' && selectedJob.output_media_id ? (
          <SplitComparator
            jobId={selectedJob.id}
            mediaAId={mediaAId}
            mediaA={mediaA}
            mediaBId={selectedJob.output_media_id}
            mediaB={outputAsset}
            fallbackIsVideo={isVideoOutput}
            fallbackWidth={preview?.width}
            fallbackHeight={preview?.height}
            isOverrideActive={Boolean(compareOverrideAId)}
            onClearOverride={() => setCompareOverrideA(null)}
          />
        ) : (
          /* Technical Empty Stage & Doctor Readiness Summary */
          <div className="w-full max-w-[460px] bg-[#0F0F12] border border-[#222228] rounded-[3px] p-5 space-y-4">
            <div className="flex items-center justify-between border-b border-[#222228] pb-2.5">
              <span className="font-mono text-[11px] uppercase tracking-[0.08em] text-[#F2F2F2]">
                STAGE READY · DOCTOR SUMMARY
              </span>
              <span
                className={`font-mono text-[10px] uppercase px-1.5 py-0.5 border rounded-[2px] ${
                  diagnosis?.arch_supported
                    ? 'border-[#4ADE80]/40 text-[#4ADE80]'
                    : 'border-[#F87171]/50 text-[#F87171]'
                }`}
              >
                {diagnosis?.arch_supported ? 'SUPPORTED' : 'CHECK GPU'}
              </span>
            </div>

            {diagnosis && !diagnosis.arch_supported && diagnosis.arch_warning && (
              <div className="p-2.5 border border-[#F87171]/40 bg-[#16161A] text-[#F87171] font-mono text-[11px] rounded-[2px]">
                {diagnosis.arch_warning}
              </div>
            )}

            <dl className="grid grid-cols-2 gap-x-4 gap-y-2 font-mono text-[11px] m-0">
              <div>
                <dt className="text-[#55555E] text-[10px] uppercase">GPU / ARCH</dt>
                <dd className="text-[#F2F2F2] tabular-nums m-0 mt-0.5">
                  {diagnosis?.doctor?.gpu?.name || 'Detecting...'}{' '}
                  {diagnosis?.doctor?.gpu?.cc ? `(sm_${diagnosis.doctor.gpu.cc})` : ''}
                </dd>
              </div>
              <div>
                <dt className="text-[#55555E] text-[10px] uppercase">ENGINE BINARY</dt>
                <dd className="text-[#F2F2F2] tabular-nums m-0 mt-0.5">
                  {diagnosis?.tela_version || (diagnosis?.tela_found ? 'detected' : 'not found')}
                </dd>
              </div>
              <div>
                <dt className="text-[#55555E] text-[10px] uppercase">INSTALLED CHECKPOINTS</dt>
                <dd className="text-[#F2F2F2] tabular-nums m-0 mt-0.5">
                  {diagnosis?.inventory?.diffusion_models?.length ?? 0} diffusion models
                </dd>
              </div>
              <div>
                <dt className="text-[#55555E] text-[10px] uppercase">IDEOG / UPSCALER</dt>
                <dd className="text-[#D4D4D8] m-0 mt-0.5">
                  {diagnosis?.capabilities?.has_ideogram ? 'Ideogram' : 'No Ideog'} ·{' '}
                  {diagnosis?.capabilities?.has_upscaler ? 'RelayVSR' : 'No Upscale'}
                </dd>
              </div>
            </dl>

            <div className="flex items-center gap-2 pt-1">
              <button
                type="button"
                onClick={() => setDrawer('models')}
                className="h-7 px-3 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#F2F2F2] font-mono text-[10.5px] uppercase tracking-[0.06em] rounded-[2px] cursor-pointer"
              >
                MANAGE MODELS
              </button>
              <button
                type="button"
                onClick={() => setDrawer('settings')}
                className="h-7 px-3 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#8A8A93] hover:text-[#F2F2F2] font-mono text-[10.5px] uppercase tracking-[0.06em] rounded-[2px] cursor-pointer"
              >
                SYSTEM DETAILS
              </button>
            </div>
          </div>
        )}
      </div>

      {/* Horizontal Filmstrip of Recent Renders (thumbs only) */}
      <Filmstrip />

      {/* Collapsible Bottom Console Drawer (CLI PREVIEW | LOGS) */}
      <ConsoleDrawer />
    </section>
  );
}
