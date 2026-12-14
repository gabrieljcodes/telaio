import { useState, type FormEvent } from 'react';
import { useWorkbenchStore } from '../../store/workbenchStore';

function formatBytes(bytes: number): string {
  if (!bytes || bytes <= 0) return '0 B';
  if (bytes >= 1024 ** 2) return `${(bytes / 1024 ** 2).toFixed(1)} MB`;
  return `${Math.round(bytes / 1024)} KB`;
}

export function RefModsPanel() {
  const refmods = useWorkbenchStore((s) => s.refmods);
  const mediaById = useWorkbenchStore((s) => s.mediaById);
  const attachRefMod = useWorkbenchStore((s) => s.attachRefMod);
  const triggerBakeRefMod = useWorkbenchStore((s) => s.triggerBakeRefMod);
  const setDrawer = useWorkbenchStore((s) => s.setDrawer);

  const uploadedImages = Object.values(mediaById).filter((m) => m.media_type === 'image');

  const [mediaId, setMediaId] = useState(uploadedImages[0]?.id ?? '');
  const [outputName, setOutputName] = useState('');
  const [label, setLabel] = useState('');
  const [concept, setConcept] = useState('character');
  const [sizeSpec, setSizeSpec] = useState('0.92mp');
  const [dtype, setDtype] = useState('f16');
  const [baking, setBaking] = useState(false);
  const [bakeMsg, setBakeMsg] = useState<string | null>(null);
  const [bakeErr, setBakeErr] = useState<string | null>(null);

  const selectedMediaId = mediaId && mediaById[mediaId] ? mediaId : (uploadedImages[0]?.id ?? '');

  const handleBake = async (e: FormEvent) => {
    e.preventDefault();
    setBakeMsg(null);
    setBakeErr(null);
    if (!selectedMediaId || !outputName.trim()) {
      setBakeErr('Select a source image and output filename.');
      return;
    }
    setBaking(true);
    try {
      const job = await triggerBakeRefMod({
        media_id: selectedMediaId,
        output_name: outputName.trim(),
        label: label.trim() || undefined,
        concept: concept.trim() || undefined,
        size_spec: sizeSpec,
        dtype,
      });
      if (job) {
        setBakeMsg(`Queued bake job ${job.id}`);
        setOutputName('');
      }
    } catch (err) {
      setBakeErr(err instanceof Error ? err.message : 'failed to submit RefMod bake');
    } finally {
      setBaking(false);
    }
  };

  return (
    <div className="space-y-4">
      {/* Bake New RefMod Form */}
      <form onSubmit={handleBake} className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-2.5">
        <div className="font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#F2F2F2]">
          BAKE NEW REFMOD (`tela refmod`)
        </div>

        <div>
          <label htmlFor="refmod-media-select" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
            Source Image
          </label>
          <select
            id="refmod-media-select"
            value={selectedMediaId}
            onChange={(e) => setMediaId(e.target.value)}
            className="w-full h-8 px-2 font-mono text-[11px] tela-select"
          >
            {uploadedImages.length === 0 ? (
              <option value="">Upload an image in Column 01 first</option>
            ) : (
              uploadedImages.map((img) => (
                <option key={img.id} value={img.id}>
                  {img.orig_name} ({img.width}×{img.height})
                </option>
              ))
            )}
          </select>
        </div>

        <div className="grid grid-cols-2 gap-2">
          <div>
            <label htmlFor="refmod-output-name" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
              Output Name
            </label>
            <input
              id="refmod-output-name"
              type="text"
              placeholder="dama_refmod"
              value={outputName}
              onChange={(e) => setOutputName(e.target.value)}
              className="w-full h-7 px-2 font-mono text-[11px] tela-input"
            />
          </div>
          <div>
            <label htmlFor="refmod-label" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
              Label
            </label>
            <input
              id="refmod-label"
              type="text"
              placeholder="La Dama"
              value={label}
              onChange={(e) => setLabel(e.target.value)}
              className="w-full h-7 px-2 font-mono text-[11px] tela-input"
            />
          </div>
        </div>

        <div className="grid grid-cols-3 gap-1.5">
          <div>
            <label htmlFor="refmod-concept" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
              Concept
            </label>
            <input
              id="refmod-concept"
              type="text"
              value={concept}
              onChange={(e) => setConcept(e.target.value)}
              className="w-full h-7 px-2 font-mono text-[10.5px] tela-input"
            />
          </div>
          <div>
            <label htmlFor="refmod-size" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
              Resolution
            </label>
            <select
              id="refmod-size"
              value={sizeSpec}
              onChange={(e) => setSizeSpec(e.target.value)}
              className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
            >
              <option value="0.23mp">0.23mp</option>
              <option value="0.28mp">0.28mp</option>
              <option value="0.92mp">0.92mp</option>
              <option value="match">match</option>
            </select>
          </div>
          <div>
            <label htmlFor="refmod-dtype" className="block font-mono text-[10px] text-[#8A8A93] mb-1">
              Dtype
            </label>
            <select
              id="refmod-dtype"
              value={dtype}
              onChange={(e) => setDtype(e.target.value)}
              className="w-full h-7 px-1.5 font-mono text-[10.5px] tela-select"
            >
              <option value="f16">f16</option>
              <option value="bf16">bf16</option>
              <option value="f32">f32</option>
            </select>
          </div>
        </div>

        {bakeErr && <div className="font-mono text-[10.5px] text-[#F87171]">{bakeErr}</div>}
        {bakeMsg && <div className="font-mono text-[10.5px] text-[#4ADE80]">{bakeMsg}</div>}

        <button
          type="submit"
          disabled={baking || uploadedImages.length === 0 || !outputName.trim()}
          className="w-full h-8 bg-[#F2F2F2] text-[#09090B] hover:bg-white disabled:opacity-40 font-mono text-[10.5px] font-semibold uppercase tracking-[0.06em] rounded-[2px] cursor-pointer"
        >
          {baking ? 'SUBMITTING...' : 'BAKE REFMOD'}
        </button>
      </form>

      {/* Existing RefMods List */}
      <div className="space-y-2">
        <div className="font-mono text-[10px] uppercase tracking-[0.08em] text-[#8A8A93]">
          INSTALLED REFMODS ({refmods.length})
        </div>
        {refmods.length === 0 ? (
          <p className="font-mono text-[11px] text-[#8A8A93]">No pre-encoded RefMods found in models/refmods.</p>
        ) : (
          refmods.map((rm) => (
            <div key={rm.name} className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-1.5">
              <div className="flex items-center justify-between gap-2">
                <span className="font-mono text-[11.5px] text-[#F2F2F2] truncate">{rm.label || rm.name}</span>
                <button
                  type="button"
                  onClick={() => {
                    attachRefMod(rm.name);
                    setDrawer(null);
                  }}
                  className="shrink-0 h-6 px-2.5 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] font-mono text-[10px] uppercase text-[#F2F2F2] rounded-[2px] cursor-pointer"
                >
                  ATTACH
                </button>
              </div>
              <div className="font-mono text-[10px] text-[#8A8A93] truncate tabular-nums">
                {rm.name} · {rm.kind || 'image'} · {rm.concept || 'general'} · {formatBytes(rm.size_bytes)}
                {rm.members ? ` · ${rm.members} members` : ''}
              </div>
              {rm.description && <div className="font-mono text-[10px] text-[#55555E]">{rm.description}</div>}
            </div>
          ))
        )}
      </div>
    </div>
  );
}
