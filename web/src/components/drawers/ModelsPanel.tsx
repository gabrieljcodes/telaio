import { useState, type FormEvent } from 'react';
import { useWorkbenchStore } from '../../store/workbenchStore';

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes >= 1024 ** 3) return `${(bytes / 1024 ** 3).toFixed(2)} GB`;
  if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.round(bytes / 1024)} KB`;
}

function formatSpeed(bps: number): string {
  if (!bps || bps <= 0) return '';
  if (bps >= 1024 ** 2) return `${(bps / 1024 ** 2).toFixed(1)} MB/s`;
  return `${Math.round(bps / 1024)} KB/s`;
}

export function ModelsPanel() {
  const modelsData = useWorkbenchStore((s) => s.modelsData);
  const downloadSpeedsBps = useWorkbenchStore((s) => s.downloadSpeedsBps);
  const startDownload = useWorkbenchStore((s) => s.startDownload);
  const abortDownload = useWorkbenchStore((s) => s.abortDownload);
  const saveHFTokenValue = useWorkbenchStore((s) => s.saveHFTokenValue);
  const removeHFTokenValue = useWorkbenchStore((s) => s.removeHFTokenValue);
  const refreshModels = useWorkbenchStore((s) => s.refreshModels);

  const [hfTokenInput, setHFTokenInput] = useState('');
  const [tokenFeedback, setTokenFeedback] = useState('');
  const [itemFilter, setItemFilter] = useState<'all' | 'installed' | 'missing'>('all');

  const handleSaveToken = async (e: FormEvent) => {
    e.preventDefault();
    if (!hfTokenInput.trim()) return;
    await saveHFTokenValue(hfTokenInput.trim());
    setHFTokenInput('');
    setTokenFeedback('Saved securely (never exposed in GET responses)');
    setTimeout(() => setTokenFeedback(''), 2200);
  };

  if (!modelsData) {
    return <p className="font-mono text-[11px] text-[#8A8A93]">Loading model catalog &amp; inventory...</p>;
  }

  const filteredItems = modelsData.catalog.items.filter((it) => {
    if (itemFilter === 'installed') return it.installed;
    if (itemFilter === 'missing') return !it.installed;
    return true;
  });

  const installedCount = modelsData.catalog.items.filter((it) => it.installed).length;

  return (
    <div className="space-y-4">
      {/* Models Root & Disk */}
      <div className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-1 font-mono text-[11px]">
        <div className="flex items-center justify-between">
          <span className="text-[#8A8A93] uppercase text-[10px]">MODELS ROOT · $TELA_MODELS</span>
          <button
            type="button"
            onClick={() => void refreshModels(true)}
            className="text-[10px] text-[#D4D4D8] hover:underline cursor-pointer"
          >
            RESCAN
          </button>
        </div>
        <div className="text-[#F2F2F2] truncate">{modelsData.models_dir}</div>
        <div className="text-[#8A8A93] tabular-nums">
          Free Disk: {formatBytes(modelsData.catalog.free_bytes)} · Installed: {installedCount}/{modelsData.catalog.items.length}
        </div>
      </div>

      {/* Hugging Face Token (Never returned in plaintext) */}
      <div className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-2">
        <div className="flex items-center justify-between font-mono text-[10.5px]">
          <span className="uppercase tracking-[0.06em] text-[#F2F2F2]">HUGGING FACE TOKEN</span>
          <span className={modelsData.has_hf_token ? 'text-[#4ADE80]' : 'text-[#8A8A93]'}>
            {modelsData.has_hf_token ? 'CONFIGURED' : 'NOT SET'}
          </span>
        </div>
        <p className="font-mono text-[10px] text-[#8A8A93] m-0">
          Required for gated repositories (such as Ideogram 4.6 dev). Accept license on huggingface.co before downloading.
        </p>
        <form onSubmit={handleSaveToken} className="flex gap-1.5">
          <input
            type="password"
            aria-label="Hugging Face Token"
            value={hfTokenInput}
            onChange={(e) => setHFTokenInput(e.target.value)}
            placeholder="hf_..."
            className="flex-1 h-8 px-2 font-mono text-[11px] tela-input"
          />
          <button
            type="submit"
            className="h-8 px-3 bg-[#F2F2F2] text-[#09090B] font-mono text-[10.5px] font-semibold uppercase rounded-[2px] cursor-pointer"
          >
            SAVE
          </button>
        </form>
        <div className="flex items-center justify-between font-mono text-[10px]">
          <span className="text-[#4ADE80]">{tokenFeedback}</span>
          {modelsData.has_hf_token && (
            <button
              type="button"
              onClick={() => void removeHFTokenValue()}
              className="text-[#F87171] hover:underline cursor-pointer"
            >
              Clear HF token
            </button>
          )}
        </div>
      </div>

      {/* Active / Recent Multi-Connection Downloads */}
      {modelsData.downloads.length > 0 && (
        <div className="space-y-2">
          <div className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
            DOWNLOAD QUEUE ({modelsData.downloads.length})
          </div>
          {modelsData.downloads.slice(0, 8).map((dl) => {
            const pct =
              dl.bytes_total > 0 ? Math.min(100, Math.round((dl.bytes_downloaded / dl.bytes_total) * 100)) : 0;
            const spd = formatSpeed(downloadSpeedsBps[dl.id] ?? 0);
            const isRunning = dl.status === 'queued' || dl.status === 'downloading';

            return (
              <div key={dl.id} className="p-2.5 bg-[#16161A] border border-[#222228] rounded-[2px] space-y-1.5">
                <div className="flex items-center justify-between font-mono text-[10.5px] gap-2">
                  <span className="truncate text-[#F2F2F2]">{dl.catalog_id || dl.hf_repo}</span>
                  <span className="tabular-nums text-[#8A8A93] shrink-0">
                    {dl.status} · {pct}%{spd ? ` · ${spd}` : ''}
                  </span>
                </div>

                {isRunning && (
                  <div className="w-full h-1 bg-[#222228] overflow-hidden">
                    <div className="h-full bg-[#F2F2F2]" style={{ width: `${pct}%` }} />
                  </div>
                )}

                <div className="flex items-center justify-between font-mono text-[10px] text-[#55555E] tabular-nums">
                  <span>
                    {formatBytes(dl.bytes_downloaded)} / {formatBytes(dl.bytes_total)}
                  </span>
                  {isRunning && (
                    <div className="flex items-center gap-2">
                      <button
                        type="button"
                        onClick={() => void abortDownload(dl.id, false)}
                        className="text-[#FBBF24] hover:underline cursor-pointer"
                      >
                        CANCEL
                      </button>
                      <button
                        type="button"
                        onClick={() => void abortDownload(dl.id, true)}
                        className="text-[#F87171] hover:underline cursor-pointer"
                      >
                        PURGE .PART
                      </button>
                    </div>
                  )}
                </div>

                {dl.error_msg && <div className="font-mono text-[10px] text-[#F87171]">{dl.error_msg}</div>}
              </div>
            );
          })}
        </div>
      )}

      {/* Smart Bundles */}
      <div className="space-y-2">
        <div className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
          SMART BUNDLES
        </div>
        {modelsData.catalog.bundles.map((b) => {
          const needsToken = b.gated && !modelsData.has_hf_token;
          return (
            <div key={b.id} className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <div className="flex items-center gap-1.5 min-w-0">
                  <span className="font-mono text-[11px] font-medium text-[#F2F2F2] truncate">{b.name}</span>
                  {b.recommended && (
                    <span className="shrink-0 font-mono text-[9px] uppercase px-1 py-0.5 border border-[#4ADE80]/40 text-[#4ADE80] rounded-[2px]">
                      REC
                    </span>
                  )}
                </div>
                <span className="shrink-0 font-mono text-[10px] tabular-nums text-[#8A8A93]">
                  {b.installed ? 'INSTALLED' : formatBytes(b.missing_bytes)}
                </span>
              </div>
              <div className="font-mono text-[10px] text-[#8A8A93]">{b.tagline}</div>
              <div className="flex items-center justify-between pt-1">
                <span className="font-mono text-[10px] text-[#55555E]">
                  {!b.compatible
                    ? b.incompatible_reason
                    : !b.fits_disk
                      ? 'Insufficient disk'
                      : needsToken
                        ? 'HF token required'
                        : b.gated
                          ? 'Gated · token ready'
                          : 'Compatible'}
                </span>
                <button
                  type="button"
                  disabled={b.installed || !b.compatible || !b.fits_disk || needsToken}
                  onClick={() => void startDownload({ bundle_id: b.id })}
                  className="h-6 px-2.5 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] disabled:opacity-35 font-mono text-[10px] uppercase text-[#F2F2F2] rounded-[2px] cursor-pointer"
                >
                  {b.installed ? 'INSTALLED' : 'INSTALL BUNDLE'}
                </button>
              </div>
            </div>
          );
        })}
      </div>

      {/* Catalog Items */}
      <div className="space-y-2">
        <div className="flex items-center justify-between">
          <span className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
            CATALOG ({filteredItems.length})
          </span>
          <div className="flex border border-[#222228] bg-[#16161A] rounded-[2px]">
            {(['all', 'installed', 'missing'] as const).map((f) => (
              <button
                key={f}
                type="button"
                onClick={() => setItemFilter(f)}
                className={`px-2 py-0.5 font-mono text-[9.5px] uppercase cursor-pointer ${
                  itemFilter === f ? 'bg-[#F2F2F2] text-[#09090B] font-semibold' : 'text-[#8A8A93]'
                }`}
              >
                {f}
              </button>
            ))}
          </div>
        </div>

        {filteredItems.map((it) => {
          const needsToken = it.gated && !modelsData.has_hf_token;
          return (
            <div key={it.id} className="p-2.5 bg-[#16161A] border border-[#222228] rounded-[2px] flex items-center justify-between gap-2">
              <div className="min-w-0 space-y-0.5">
                <div className="flex items-center gap-1.5">
                  <span className="font-mono text-[11px] text-[#F2F2F2] truncate">{it.name}</span>
                  {it.gated && (
                    <span className="font-mono text-[9px] px-1 border border-[#FBBF24]/40 text-[#FBBF24] rounded-[2px]">
                      GATED
                    </span>
                  )}
                </div>
                <div className="font-mono text-[10px] text-[#8A8A93] truncate tabular-nums">
                  {it.category}/{it.filename} · {formatBytes(it.size_bytes)}
                </div>
                {!it.compatible && it.incompatible_reason && (
                  <div className="font-mono text-[9.5px] text-[#F87171]">{it.incompatible_reason}</div>
                )}
              </div>
              <button
                type="button"
                disabled={it.installed || !it.compatible || needsToken}
                onClick={() => void startDownload({ catalog_id: it.id })}
                className="shrink-0 h-6 px-2 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] disabled:opacity-35 font-mono text-[10px] uppercase text-[#F2F2F2] rounded-[2px] cursor-pointer"
              >
                {it.installed ? 'READY' : !it.compatible ? 'INCOMPAT' : needsToken ? 'TOKEN' : 'GET'}
              </button>
            </div>
          );
        })}
      </div>
    </div>
  );
}
