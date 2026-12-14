import { mediaThumbUrl, mediaUrl } from '../api/client';
import type { Job } from '../api/types';
import { useWorkbenchStore } from '../store/workbenchStore';

export function Filmstrip() {
  const jobs = useWorkbenchStore((s) => s.jobs);
  const selectedJobId = useWorkbenchStore((s) => s.selectedJobId);
  const compareOverrideAId = useWorkbenchStore((s) => s.compareOverrideAId);
  const mediaById = useWorkbenchStore((s) => s.mediaById);

  const selectJob = useWorkbenchStore((s) => s.selectJob);
  const setCompareOverrideA = useWorkbenchStore((s) => s.setCompareOverrideA);
  const reloadParamsFromJob = useWorkbenchStore((s) => s.reloadParamsFromJob);

  const completedOrActive = jobs.filter((j) => j.output_media_id || j.status === 'running' || j.status === 'queued').slice(0, 24);
  if (completedOrActive.length === 0) {
    return null;
  }

  const copyCLI = async (cmd: string) => {
    try {
      await navigator.clipboard.writeText(cmd);
    } catch {
      // Ignore headless clipboard unavailability.
    }
  };

  return (
    <div
      aria-label="Recent renders filmstrip"
      className="shrink-0 border-t border-[#222228] bg-[#09090B] px-3 py-2 flex items-stretch gap-2 overflow-x-auto panel-scroller"
    >
      {completedOrActive.map((job: Job, idx: number) => {
        const selected = selectedJobId === job.id;
        const asset = job.output_media_id ? mediaById[job.output_media_id] : undefined;
        const labelIdx = String(completedOrActive.length - idx).padStart(2, '0');
        const name = asset?.orig_name || job.mode;
        const isPinnedAsA = Boolean(job.output_media_id && compareOverrideAId === job.output_media_id);

        return (
          <div
            key={job.id}
            className={`shrink-0 w-[166px] bg-[#0F0F12] border rounded-[2px] p-1.5 space-y-1 transition-colors ${
              selected ? 'border-[#F2F2F2]' : 'border-[#222228] hover:border-[#45454F]'
            }`}
          >
            <button
              type="button"
              onClick={() => selectJob(job.id)}
              className="w-full block text-left cursor-pointer space-y-1"
            >
              <div className="relative w-full h-[64px] bg-[#050507] border border-[#222228] rounded-[2px] overflow-hidden flex items-center justify-center">
                {job.output_media_id ? (
                  <img
                    src={mediaThumbUrl(job.output_media_id)}
                    alt={`${job.mode} render ${name}`}
                    width={152}
                    height={64}
                    loading="lazy"
                    className="w-full h-full object-cover"
                  />
                ) : (
                  <span className="font-mono text-[10px] uppercase text-[#8A8A93] tabular-nums">
                    {job.status} · {job.progress}%
                  </span>
                )}
              </div>
              <div className="font-mono text-[10px] text-[#D4D4D8] truncate tabular-nums">
                {labelIdx} · {name}
              </div>
            </button>

            <div className="flex items-center justify-between gap-1 font-mono text-[9.5px]">
              <button
                type="button"
                onClick={() => void reloadParamsFromJob(job)}
                title="Reload parameters into composer"
                className="px-1.5 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
              >
                RELOAD
              </button>

              {job.output_media_id && (
                <>
                  <button
                    type="button"
                    onClick={() => setCompareOverrideA(isPinnedAsA ? null : job.output_media_id!)}
                    title="Pin this item as Comparison Side A"
                    className={`px-1.5 py-0.5 border rounded-[2px] cursor-pointer ${
                      isPinnedAsA
                        ? 'border-[#F2F2F2] bg-[#F2F2F2] text-[#09090B] font-semibold'
                        : 'border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#8A8A93] hover:text-[#F2F2F2]'
                    }`}
                  >
                    A/B
                  </button>
                  <a
                    href={mediaUrl(job.output_media_id)}
                    download={name}
                    className="px-1.5 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#8A8A93] hover:text-[#F2F2F2] rounded-[2px] no-underline"
                  >
                    DL
                  </a>
                </>
              )}

              <button
                type="button"
                onClick={() => void copyCLI(job.cli_command)}
                title="Copy CLI command"
                className="px-1.5 py-0.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#8A8A93] hover:text-[#F2F2F2] rounded-[2px] cursor-pointer"
              >
                CLI
              </button>
            </div>
          </div>
        );
      })}
    </div>
  );
}
