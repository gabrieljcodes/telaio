import { useWorkbenchStore, type DrawerKind } from '../store/workbenchStore';
import type { WorkbenchMode } from '../api/types';
import { HalftoneLogo } from './HalftoneLogo';

const MODES: WorkbenchMode[] = ['video', 'swap', 'image', 'upscale'];

function formatGPUShortName(name?: string): string {
  if (!name) return 'GPU';
  return name.replace(/^NVIDIA\s+/i, '').replace(/\s+SXM\d.*$/i, '');
}

function formatGBFromMB(mb: number): string {
  return (mb / 1024).toFixed(1);
}

export function TopBar() {
  const mode = useWorkbenchStore((s) => s.mode);
  const setMode = useWorkbenchStore((s) => s.setMode);
  const diagnosis = useWorkbenchStore((s) => s.diagnosis);
  const telemetry = useWorkbenchStore((s) => s.telemetry);
  const preview = useWorkbenchStore((s) => s.preview);
  const jobs = useWorkbenchStore((s) => s.jobs);
  const activeDrawer = useWorkbenchStore((s) => s.activeDrawer);
  const setDrawer = useWorkbenchStore((s) => s.setDrawer);

  const activeQueueCount = jobs.filter((j) => j.status === 'queued' || j.status === 'running').length;

  const totalMB = telemetry?.vram_total_mb ?? diagnosis?.doctor?.gpu?.vram_total_mb ?? 0;
  const usedMB =
    telemetry?.vram_used_mb ??
    (diagnosis?.doctor?.gpu ? Math.max(0, totalMB - diagnosis.doctor.gpu.vram_free_mb) : 0);
  const pct = totalMB > 0 ? Math.round((usedMB / totalMB) * 100) : 0;

  const archBad = diagnosis ? !diagnosis.arch_supported : false;
  const streamingWarn = !archBad && (pct >= 85 || Boolean(preview?.vram_estimate?.will_stream));

  const dotColor = archBad ? 'bg-[#F87171]' : streamingWarn ? 'bg-[#FBBF24]' : 'bg-[#4ADE80]';
  const gpuLabel = telemetry?.gpu_name ?? diagnosis?.doctor?.gpu?.name;

  const toggleDrawer = (kind: Exclude<DrawerKind, null>) => {
    setDrawer(activeDrawer === kind ? null : kind);
  };

  return (
    <header className="h-[42px] shrink-0 bg-[#09090B] border-b border-[#222228] px-3 flex items-center justify-between gap-2 overflow-x-auto">
      {/* Brand */}
      <div className="flex items-center gap-2 shrink-0">
        <HalftoneLogo size={18} />
        <h1 className="font-mono text-[13.5px] font-semibold tracking-tight text-[#F2F2F2] m-0">
          telaio
        </h1>
        <span className="font-mono text-[10px] tabular-nums px-1.5 py-0.5 border border-[#222228] bg-[#0F0F12] text-[#8A8A93] rounded-[2px]">
          {diagnosis?.telaio_version || 'v0.1.0'}
        </span>
        {diagnosis?.mock_mode && (
          <span className="font-mono text-[10px] uppercase tracking-[0.06em] px-1.5 py-0.5 border border-[#FBBF24]/40 bg-[#16161A] text-[#FBBF24] rounded-[2px]">
            MOCK
          </span>
        )}
      </div>

      {/* Mode Switcher */}
      <nav aria-label="Workbench mode" className="flex items-center border border-[#222228] rounded-[2px] bg-[#0F0F12] shrink-0">
        {MODES.map((m) => {
          const active = mode === m;
          return (
            <button
              key={m}
              type="button"
              onClick={() => setMode(m)}
              aria-pressed={active}
              className={`h-[28px] px-3 font-mono text-[11px] uppercase tracking-[0.06em] transition-colors cursor-pointer select-none ${
                active
                  ? 'bg-[#F2F2F2] text-[#09090B] font-semibold'
                  : 'text-[#8A8A93] hover:bg-[#1E1E24] hover:text-[#F2F2F2]'
              }`}
            >
              {m}
            </button>
          );
        })}
      </nav>

      {/* Right Telemetry & Drawer Actions */}
      <div className="flex items-center gap-2 shrink-0">
        <button
          type="button"
          onClick={() => toggleDrawer('settings')}
          className={`hidden md:flex items-center gap-2 h-[28px] px-2.5 border rounded-[3px] font-mono text-[11px] tabular-nums cursor-pointer ${
            archBad
              ? 'border-[#F87171]/60 bg-[#16161A] text-[#F87171]'
              : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:bg-[#1E1E24] hover:text-[#F2F2F2]'
          }`}
        >
          <span className={`w-2 h-2 rounded-full ${dotColor}`} aria-hidden="true" />
          {archBad ? (
            <span>UNSUPPORTED GPU · sm_{diagnosis?.doctor?.gpu?.cc ?? 0}</span>
          ) : (
            <span>
              {formatGPUShortName(gpuLabel)} · {formatGBFromMB(usedMB)}/{formatGBFromMB(totalMB)}G · {pct}% VRAM
            </span>
          )}
        </button>

        <button
          type="button"
          onClick={() => toggleDrawer('queue')}
          aria-pressed={activeDrawer === 'queue'}
          className={`h-[28px] px-2.5 border rounded-[3px] font-mono text-[11px] uppercase tracking-[0.05em] tabular-nums cursor-pointer select-none ${
            activeDrawer === 'queue'
              ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
              : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:bg-[#1E1E24] hover:text-[#F2F2F2]'
          }`}
        >
          QUEUE ({activeQueueCount})
        </button>

        <button
          type="button"
          onClick={() => toggleDrawer('models')}
          aria-pressed={activeDrawer === 'models'}
          className={`h-[28px] px-2.5 border rounded-[3px] font-mono text-[11px] uppercase tracking-[0.05em] cursor-pointer select-none ${
            activeDrawer === 'models'
              ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
              : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:bg-[#1E1E24] hover:text-[#F2F2F2]'
          }`}
        >
          MODELS
        </button>

        <button
          type="button"
          onClick={() => toggleDrawer('refmods')}
          aria-pressed={activeDrawer === 'refmods'}
          className={`hidden sm:inline-flex items-center h-[28px] px-2.5 border rounded-[3px] font-mono text-[11px] uppercase tracking-[0.05em] cursor-pointer select-none ${
            activeDrawer === 'refmods'
              ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
              : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:bg-[#1E1E24] hover:text-[#F2F2F2]'
          }`}
        >
          REFMODS
        </button>

        <button
          type="button"
          onClick={() => toggleDrawer('settings')}
          aria-label="Settings"
          aria-pressed={activeDrawer === 'settings'}
          className={`h-[28px] w-[28px] flex items-center justify-center border rounded-[3px] cursor-pointer ${
            activeDrawer === 'settings'
              ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
              : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:bg-[#1E1E24] hover:text-[#F2F2F2]'
          }`}
        >
          <svg width="14" height="14" viewBox="0 0 24 24" fill="none" stroke="currentColor" strokeWidth="1.8" aria-hidden="true">
            <circle cx="12" cy="12" r="3.2" />
            <path d="M19.4 15a1.65 1.65 0 0 0 .33 1.82l.06.06a2 2 0 1 1-2.83 2.83l-.06-.06a1.65 1.65 0 0 0-1.82-.33 1.65 1.65 0 0 0-1 1.51V21a2 2 0 0 1-4 0v-.09a1.65 1.65 0 0 0-1-1.51 1.65 1.65 0 0 0-1.82.33l-.06.06a2 2 0 1 1-2.83-2.83l.06-.06a1.65 1.65 0 0 0 .33-1.82 1.65 1.65 0 0 0-1.51-1H3a2 2 0 0 1 0-4h.09a1.65 1.65 0 0 0 1.51-1 1.65 1.65 0 0 0-.33-1.82l-.06-.06a2 2 0 1 1 2.83-2.83l.06.06a1.65 1.65 0 0 0 1.82.33h.08a1.65 1.65 0 0 0 1-1.51V3a2 2 0 0 1 4 0v.09a1.65 1.65 0 0 0 1 1.51 1.65 1.65 0 0 0 1.82-.33l.06-.06a2 2 0 1 1 2.83 2.83l-.06.06a1.65 1.65 0 0 0-.33 1.82v.08a1.65 1.65 0 0 0 1.51 1H21a2 2 0 0 1 0 4h-.09a1.65 1.65 0 0 0-1.51 1z" />
          </svg>
        </button>
      </div>
    </header>
  );
}
