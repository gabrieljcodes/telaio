import { useState } from 'react';
import { APIError } from '../../api/client';
import { useWorkbenchStore } from '../../store/workbenchStore';

export function QueuePanel() {
  const jobs = useWorkbenchStore((s) => s.jobs);
  const selectJob = useWorkbenchStore((s) => s.selectJob);
  const reloadParamsFromJob = useWorkbenchStore((s) => s.reloadParamsFromJob);
  const cancelActiveJob = useWorkbenchStore((s) => s.cancelActiveJob);
  const removeJob = useWorkbenchStore((s) => s.removeJob);
  const setDrawer = useWorkbenchStore((s) => s.setDrawer);

  const [modeFilter, setModeFilter] = useState('all');
  const [statusFilter, setStatusFilter] = useState('all');
  const [queueError, setQueueError] = useState<string | null>(null);

  const filtered = jobs.filter((j) => {
    if (modeFilter !== 'all' && j.mode !== modeFilter) return false;
    if (statusFilter !== 'all' && j.status !== statusFilter) return false;
    return true;
  });

  const handleDelete = async (id: string) => {
    setQueueError(null);
    try {
      await removeJob(id);
    } catch (err) {
      if (err instanceof APIError && err.status === 409) {
        setQueueError('409 Conflict: cannot delete a running job; cancel it first.');
      } else {
        setQueueError(err instanceof Error ? err.message : 'failed to delete job');
      }
    }
  };

  return (
    <div className="space-y-3">
      {/* Filters */}
      <div className="grid grid-cols-2 gap-2">
        <div>
          <label htmlFor="queue-mode-filter" className="block font-mono text-[10px] text-[#8A8A93] uppercase mb-1">
            Mode Filter
          </label>
          <select
            id="queue-mode-filter"
            value={modeFilter}
            onChange={(e) => setModeFilter(e.target.value)}
            className="w-full h-7 px-2 font-mono text-[10.5px] tela-select"
          >
            <option value="all">ALL MODES</option>
            <option value="video">video</option>
            <option value="swap">swap</option>
            <option value="image">image</option>
            <option value="upscale">upscale</option>
            <option value="refmod">refmod</option>
          </select>
        </div>

        <div>
          <label htmlFor="queue-status-filter" className="block font-mono text-[10px] text-[#8A8A93] uppercase mb-1">
            Status Filter
          </label>
          <select
            id="queue-status-filter"
            value={statusFilter}
            onChange={(e) => setStatusFilter(e.target.value)}
            className="w-full h-7 px-2 font-mono text-[10.5px] tela-select"
          >
            <option value="all">ALL STATUS</option>
            <option value="running">running</option>
            <option value="queued">queued</option>
            <option value="completed">completed</option>
            <option value="failed">failed</option>
            <option value="cancelled">cancelled</option>
          </select>
        </div>
      </div>

      {queueError && (
        <div role="alert" className="p-2 border border-[#F87171]/50 bg-[#16161A] font-mono text-[10.5px] text-[#F87171] rounded-[2px]">
          {queueError}
        </div>
      )}

      {filtered.length === 0 ? (
        <p className="font-mono text-[11px] text-[#8A8A93]">No matching jobs in queue or history.</p>
      ) : (
        <div className="space-y-2.5">
          {filtered.map((j) => {
            const isActive = j.status === 'queued' || j.status === 'running';
            return (
              <div key={j.id} className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-2">
                <div className="flex items-center justify-between font-mono text-[11px]">
                  <span className="uppercase font-medium flex items-center gap-1.5 text-[#F2F2F2]">
                    <span
                      className={`w-1.5 h-1.5 rounded-full ${
                        j.status === 'completed'
                          ? 'bg-[#4ADE80]'
                          : j.status === 'failed'
                            ? 'bg-[#F87171]'
                            : j.status === 'running'
                              ? 'bg-[#FBBF24]'
                              : 'bg-[#8A8A93]'
                      }`}
                      aria-hidden="true"
                    />
                    {j.mode} · {j.status}
                  </span>
                  <span className="tabular-nums text-[#8A8A93]">
                    {j.stage} · {j.progress}%
                  </span>
                </div>

                {isActive && (
                  <div className="w-full h-1 bg-[#222228] overflow-hidden">
                    <div className="h-full bg-[#F2F2F2]" style={{ width: `${j.progress}%` }} />
                  </div>
                )}

                <div className="font-mono text-[10px] text-[#55555E] truncate">{j.id}</div>
                {j.error_msg && <div className="font-mono text-[10.5px] text-[#F87171]">{j.error_msg}</div>}

                <div className="flex flex-wrap items-center gap-1.5 pt-1 font-mono text-[10px]">
                  <button
                    type="button"
                    onClick={() => {
                      selectJob(j.id);
                      setDrawer(null);
                    }}
                    className="px-2 py-1 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] text-[#F2F2F2] rounded-[2px] cursor-pointer"
                  >
                    LOAD IN STAGE
                  </button>

                  {j.mode !== 'refmod' && (
                    <button
                      type="button"
                      onClick={() => {
                        void reloadParamsFromJob(j);
                        setDrawer(null);
                      }}
                      className="px-2 py-1 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
                    >
                      RELOAD PARAMS
                    </button>
                  )}

                  {isActive ? (
                    <button
                      type="button"
                      onClick={() => void cancelActiveJob(j.id)}
                      className="px-2 py-1 border border-[#F87171]/50 text-[#F87171] hover:bg-[#1E1E24] rounded-[2px] cursor-pointer"
                    >
                      CANCEL
                    </button>
                  ) : (
                    <button
                      type="button"
                      onClick={() => void handleDelete(j.id)}
                      className="px-2 py-1 border border-[#222228] text-[#8A8A93] hover:text-[#F87171] rounded-[2px] cursor-pointer"
                    >
                      DELETE
                    </button>
                  )}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
