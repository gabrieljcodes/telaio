import { useEffect, useId, useRef, useState, type KeyboardEvent } from 'react';
import { useWorkbenchStore } from '../store/workbenchStore';

type ConsoleTab = 'cli' | 'logs';

function renderDensityBar(pct: number): string {
  const slots = 10;
  const clamped = Math.max(0, Math.min(100, pct));
  const filled = Math.round((clamped / 100) * slots);
  return '█'.repeat(filled) + '░'.repeat(slots - filled);
}

export function ConsoleDrawer() {
  const jobs = useWorkbenchStore((s) => s.jobs);
  const selectedJobId = useWorkbenchStore((s) => s.selectedJobId);
  const preview = useWorkbenchStore((s) => s.preview);
  const diagnosis = useWorkbenchStore((s) => s.diagnosis);
  const consoleLogs = useWorkbenchStore((s) => s.consoleLogs);
  const clearConsoleLogs = useWorkbenchStore((s) => s.clearConsoleLogs);

  const [open, setOpen] = useState(true);
  const [activeTab, setActiveTab] = useState<ConsoleTab>('cli');
  const [copied, setCopied] = useState(false);
  const [autoScrollPaused, setAutoScrollPaused] = useState(false);

  const logsBoxRef = useRef<HTMLDivElement>(null);
  const cliTabId = useId();
  const logsTabId = useId();

  const activeJob = jobs.find((j) => j.status === 'running' || j.status === 'queued') ?? null;
  const targetJob =
    activeJob ??
    (selectedJobId ? jobs.find((j) => j.id === selectedJobId) : null) ??
    jobs[0] ??
    null;

  const jobLogs = targetJob
    ? consoleLogs.filter((l) => l.jobId === targetJob.id)
    : consoleLogs;

  // Parse step telemetry from latest log lines for always-visible header status.
  const stepLine = [...jobLogs].reverse().find((l) => /step\s+\d+\/\d+/i.test(l.line))?.line ?? '';
  const stepMatch = stepLine.match(/step\s+\d+\/\d+/i);

  let metricsSummary = '';
  if (targetJob?.metrics_json && targetJob.metrics_json !== '{}') {
    try {
      const m = JSON.parse(targetJob.metrics_json) as { dit_ms?: number; decode_ms?: number; wall_ms?: number };
      const parts: string[] = [];
      if (typeof m.dit_ms === 'number' && m.dit_ms > 0) parts.push(`DiT: ${(m.dit_ms / 1000).toFixed(1)}s`);
      if (typeof m.decode_ms === 'number' && m.decode_ms > 0) parts.push(`VAE: ${Math.round(m.decode_ms)}ms`);
      metricsSummary = parts.join(' · ');
    } catch {
      // ignore invalid metrics
    }
  }

  useEffect(() => {
    if (!open || activeTab !== 'logs' || autoScrollPaused) return;
    const el = logsBoxRef.current;
    if (el) {
      el.scrollTop = el.scrollHeight;
    }
  }, [jobLogs.length, open, activeTab, autoScrollPaused]);

  const handleLogsScroll = () => {
    const el = logsBoxRef.current;
    if (!el) return;
    const distanceFromBottom = el.scrollHeight - el.scrollTop - el.clientHeight;
    setAutoScrollPaused(distanceFromBottom > 24);
  };

  const jumpToBottom = () => {
    setAutoScrollPaused(false);
    if (logsBoxRef.current) {
      logsBoxRef.current.scrollTop = logsBoxRef.current.scrollHeight;
    }
  };

  const handleCopyCLI = async () => {
    if (!preview?.cli_command) return;
    try {
      await navigator.clipboard.writeText(preview.cli_command);
      setCopied(true);
      setTimeout(() => setCopied(false), 1400);
    } catch {
      // Ignore headless clipboard unavailability.
    }
  };

  const onTabKeyDown = (e: KeyboardEvent<HTMLButtonElement>) => {
    if (e.key === 'ArrowLeft' || e.key === 'ArrowRight') {
      e.preventDefault();
      const next: ConsoleTab = activeTab === 'cli' ? 'logs' : 'cli';
      setActiveTab(next);
      if (!open) setOpen(true);
    }
  };

  return (
    <div className="shrink-0 border-t border-[#222228] bg-[#0A0A0D]">
      {/* Always-Visible Console Bar + Progress Halftone Meter */}
      <div className="h-[34px] px-3.5 border-b border-[#222228]/80 flex items-center justify-between gap-3">
        <div className="flex items-center gap-3 min-w-0">
          <button
            type="button"
            onClick={() => setOpen((v) => !v)}
            aria-expanded={open}
            aria-label="Toggle console drawer"
            className="flex items-center gap-1.5 font-mono text-[10.5px] uppercase tracking-[0.08em] text-[#8A8A93] hover:text-[#F2F2F2] cursor-pointer shrink-0"
          >
            <span aria-hidden="true">{open ? '▾' : '▸'}</span>
            <span>CONSOLE</span>
          </button>

          {/* Accessible Single-Row Tablist */}
          <div role="tablist" aria-label="Console views" className="flex items-center gap-1 shrink-0">
            <button
              id={cliTabId}
              type="button"
              role="tab"
              aria-selected={activeTab === 'cli'}
              onClick={() => {
                setActiveTab('cli');
                if (!open) setOpen(true);
              }}
              onKeyDown={onTabKeyDown}
              className={`tela-tab h-[32px] px-2 font-mono text-[10.5px] uppercase tracking-[0.06em] cursor-pointer ${
                activeTab === 'cli' ? 'text-[#F2F2F2]' : 'text-[#8A8A93] hover:text-[#F2F2F2]'
              }`}
            >
              CLI PREVIEW
            </button>
            <button
              id={logsTabId}
              type="button"
              role="tab"
              aria-selected={activeTab === 'logs'}
              onClick={() => {
                setActiveTab('logs');
                if (!open) setOpen(true);
              }}
              onKeyDown={onTabKeyDown}
              className={`tela-tab h-[32px] px-2 font-mono text-[10.5px] uppercase tracking-[0.06em] tabular-nums cursor-pointer ${
                activeTab === 'logs' ? 'text-[#F2F2F2]' : 'text-[#8A8A93] hover:text-[#F2F2F2]'
              }`}
            >
              LOGS ({jobLogs.length})
            </button>
          </div>

          {/* Live Halftone Progress & Telemetry Summary */}
          {targetJob && (
            <div className="hidden sm:flex items-center gap-2 font-mono text-[10px] tabular-nums text-[#8A8A93] truncate">
              <span className="text-[#F2F2F2] tracking-[0.03em] select-none">{renderDensityBar(targetJob.progress)}</span>
              <span>{targetJob.progress}%</span>
              {stepMatch && <span>· {stepMatch[0].toUpperCase()}</span>}
              {metricsSummary && <span>· {metricsSummary}</span>}
            </div>
          )}
        </div>

        <div className="flex items-center gap-2 shrink-0">
          {preview?.execution_strategy && (
            <span className="font-mono text-[10px] uppercase px-1.5 py-0.5 border border-[#222228] bg-[#16161A] text-[#8A8A93] rounded-[2px]">
              {diagnosis?.mock_mode ? 'MOCK' : preview.execution_strategy}
            </span>
          )}
          {activeTab === 'cli' ? (
            <button
              type="button"
              onClick={handleCopyCLI}
              disabled={!preview?.cli_command}
              className="h-5 px-2 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#D4D4D8] font-mono text-[10px] uppercase rounded-[2px] cursor-pointer disabled:opacity-40"
            >
              {copied ? 'COPIED' : 'COPY'}
            </button>
          ) : (
            <button
              type="button"
              onClick={clearConsoleLogs}
              disabled={consoleLogs.length === 0}
              className="h-5 px-2 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#D4D4D8] font-mono text-[10px] uppercase rounded-[2px] cursor-pointer disabled:opacity-40"
            >
              CLEAR
            </button>
          )}
        </div>
      </div>

      {/* Tab Panels */}
      {open && (
        <div>
          <div role="tabpanel" aria-labelledby={cliTabId} hidden={activeTab !== 'cli'}>
            <div className="p-3 max-h-[144px] overflow-y-auto panel-scroller">
              <pre
                role="region"
                aria-label="Live CLI command preview"
                tabIndex={0}
                className="m-0 font-mono text-[11px] leading-[1.5] text-[#D4D4D8] whitespace-pre-wrap break-all"
              >
                <code>{preview?.cli_command || '# waiting for backend compiler preview...'}</code>
              </pre>
            </div>
          </div>

          <div role="tabpanel" aria-labelledby={logsTabId} hidden={activeTab !== 'logs'}>
            <div className="relative">
              <div
                ref={logsBoxRef}
                onScroll={handleLogsScroll}
                role="region"
                aria-label="Process log stream"
                tabIndex={0}
                className="p-3 h-[144px] overflow-y-auto panel-scroller font-mono text-[10.5px] leading-[1.5] text-[#8A8A93] tabular-nums space-y-0.5"
              >
                {jobLogs.length === 0 ? (
                  <div className="text-[#55555E]"># waiting for engine logs &amp; [tela:perf] telemetry...</div>
                ) : (
                  jobLogs.map((entry, idx) => (
                    <div
                      key={`${entry.ts}-${idx}`}
                      className={entry.line.includes('[tela:perf]') ? 'text-[#4ADE80]' : 'text-[#D4D4D8]'}
                    >
                      {entry.line}
                    </div>
                  ))
                )}
              </div>

              {autoScrollPaused && (
                <button
                  type="button"
                  onClick={jumpToBottom}
                  className="absolute right-3 bottom-2.5 h-6 px-2.5 border border-[#F2F2F2] bg-[#09090B] text-[#F2F2F2] font-mono text-[10px] uppercase rounded-[2px] cursor-pointer"
                >
                  ↓ JUMP TO LATEST
                </button>
              )}
            </div>
          </div>
        </div>
      )}
    </div>
  );
}
