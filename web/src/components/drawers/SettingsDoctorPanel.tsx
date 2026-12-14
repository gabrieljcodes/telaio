import { useWorkbenchStore } from '../../store/workbenchStore';

export function SettingsDoctorPanel() {
  const diagnosis = useWorkbenchStore((s) => s.diagnosis);
  const modelsData = useWorkbenchStore((s) => s.modelsData);
  const authRequired = useWorkbenchStore((s) => s.authRequired);
  const switchMockProfile = useWorkbenchStore((s) => s.switchMockProfile);
  const triggerFreeVRAM = useWorkbenchStore((s) => s.triggerFreeVRAM);
  const refreshDoctor = useWorkbenchStore((s) => s.refreshDoctor);
  const logout = useWorkbenchStore((s) => s.logout);

  const caps = diagnosis?.capabilities;
  const capabilityRows: Array<[string, boolean]> = caps
    ? [
        ['Serve Daemon (--serve)', caps.has_serve],
        ['Serve API Key File', caps.has_serve_api_key_file],
        ['Serve Local Paths', caps.has_serve_allow_local_paths],
        ['Serve SSE Events', caps.has_serve_events_sse],
        ['Ideogram 4.6 dev', caps.has_ideogram],
        ['Native Upscalers (RelayVSR/SeedVR2)', caps.has_upscaler],
        ['Latent Upscaler', caps.has_latent_upscaler],
        ['Plato Keys', caps.has_plato_key],
        ['ControlNet', caps.has_controlnet],
        ['Dials', caps.has_dials],
        ['RefMod Encoder', caps.has_refmod],
        ['Quantize Subcommand', caps.has_quantize],
      ]
    : [];

  return (
    <div className="space-y-4">
      {/* Structured Environment & GPU Diagnostics */}
      {diagnosis && (
        <div className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-3">
          <div className="flex items-center justify-between border-b border-[#222228] pb-2">
            <span className="font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#F2F2F2]">
              DOCTOR DIAGNOSTICS
            </span>
            <button
              type="button"
              onClick={() => void refreshDoctor(true)}
              className="font-mono text-[10px] text-[#8A8A93] hover:text-[#F2F2F2] cursor-pointer"
            >
              REFRESH
            </button>
          </div>

          {!diagnosis.arch_supported && diagnosis.arch_warning && (
            <div className="p-2 border border-[#F87171]/50 bg-[#09090B] font-mono text-[10.5px] text-[#F87171] rounded-[2px]">
              {diagnosis.arch_warning}
            </div>
          )}

          <dl className="grid grid-cols-2 gap-x-3 gap-y-2 font-mono text-[10.5px] m-0">
            <div>
              <dt className="text-[#55555E] text-[9.5px] uppercase">GPU / SM ARCH</dt>
              <dd className="text-[#F2F2F2] m-0 mt-0.5 tabular-nums">
                {diagnosis.doctor?.gpu?.name || 'N/A'} {diagnosis.doctor?.gpu?.cc ? `(sm_${diagnosis.doctor.gpu.cc})` : ''}
              </dd>
            </div>
            <div>
              <dt className="text-[#55555E] text-[9.5px] uppercase">VRAM TOTAL / FREE</dt>
              <dd className="text-[#F2F2F2] m-0 mt-0.5 tabular-nums">
                {diagnosis.doctor?.gpu ? `${(diagnosis.doctor.gpu.vram_total_mb / 1024).toFixed(1)}G / ${(diagnosis.doctor.gpu.vram_free_mb / 1024).toFixed(1)}G` : 'N/A'}
              </dd>
            </div>
            <div>
              <dt className="text-[#55555E] text-[9.5px] uppercase">HOST RAM AVAIL</dt>
              <dd className="text-[#D4D4D8] m-0 mt-0.5 tabular-nums">
                {diagnosis.doctor?.host ? `${(diagnosis.doctor.host.ram_avail_mb / 1024).toFixed(1)}G / ${(diagnosis.doctor.host.ram_total_mb / 1024).toFixed(1)}G` : 'N/A'}
              </dd>
            </div>
            <div>
              <dt className="text-[#55555E] text-[9.5px] uppercase">TELA BINARY</dt>
              <dd className="text-[#D4D4D8] m-0 mt-0.5 truncate" title={diagnosis.tela_bin}>
                {diagnosis.tela_version || (diagnosis.tela_found ? 'found' : 'missing')} (ABI v{diagnosis.abi_version})
              </dd>
            </div>
          </dl>

          {modelsData && (
            <div className="pt-2 border-t border-[#222228]/70 font-mono text-[10px] space-y-1">
              <div className="text-[#55555E] uppercase">MODEL ROOTS</div>
              <div className="text-[#D4D4D8] truncate">{modelsData.models_dir}</div>
              {modelsData.extra_models_dirs.map((d) => (
                <div key={d} className="text-[#8A8A93] truncate">
                  + {d}
                </div>
              ))}
            </div>
          )}
        </div>
      )}

      {/* Capabilities Matrix */}
      {capabilityRows.length > 0 && (
        <div className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-2">
          <div className="font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#F2F2F2]">
            BINARY CAPABILITIES MATRIX
          </div>
          <div className="divide-y divide-[#222228]/60 font-mono text-[10px]">
            {capabilityRows.map(([label, enabled]) => (
              <div key={label} className="py-1 flex items-center justify-between gap-2">
                <span className="text-[#8A8A93]">{label}</span>
                <span className={enabled ? 'text-[#4ADE80]' : 'text-[#F87171]'}>
                  {enabled ? 'ENABLED' : 'MISSING'}
                </span>
              </div>
            ))}
          </div>
        </div>
      )}

      {/* Mock GPU Switcher */}
      {diagnosis?.mock_mode && (
        <div className="p-3 bg-[#16161A] border border-[#222228] rounded-[3px] space-y-2">
          <div className="font-mono text-[10.5px] uppercase tracking-[0.06em] text-[#F2F2F2]">
            MOCK HARDWARE PROFILE
          </div>
          <div className="grid grid-cols-2 gap-1.5">
            {(['colab-l4', 'rtx4060', 'rtx5090', 'unsupported-a100'] as const).map((prof) => {
              const active = diagnosis.mock_profile === prof;
              return (
                <button
                  key={prof}
                  type="button"
                  onClick={() => void switchMockProfile(prof)}
                  className={`h-7 px-2 border font-mono text-[10.5px] rounded-[2px] cursor-pointer ${
                    active
                      ? 'border-[#F4F4F5] bg-[#F2F2F2] text-[#09090B] font-semibold'
                      : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:text-[#F2F2F2]'
                  }`}
                >
                  {prof}
                </button>
              );
            })}
          </div>
        </div>
      )}

      {/* System Controls */}
      <div className="flex flex-wrap gap-2">
        <button
          type="button"
          onClick={() => void triggerFreeVRAM()}
          className="h-8 px-3 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] font-mono text-[11px] uppercase text-[#F2F2F2] rounded-[2px] cursor-pointer"
        >
          POST /free (PARK VRAM)
        </button>
        {authRequired && (
          <button
            type="button"
            onClick={() => void logout()}
            className="h-8 px-3 border border-[#F87171]/50 bg-[#16161A] font-mono text-[11px] uppercase text-[#F87171] rounded-[2px] cursor-pointer"
          >
            SIGN OUT
          </button>
        )}
      </div>

      {/* Collapsible Raw Doctor JSON */}
      {diagnosis && (
        <details className="inspector-disclosure border border-[#222228] bg-[#16161A] rounded-[2px]">
          <summary className="px-3 py-2 font-mono text-[10px] uppercase tracking-[0.06em] text-[#8A8A93] hover:text-[#F2F2F2]">
            <span className="disclosure-chevron mr-2" aria-hidden="true">
              ▸
            </span>
            RAW DOCTOR JSON
          </summary>
          <pre
            role="region"
            aria-label="Doctor diagnostics JSON"
            tabIndex={0}
            className="p-3 m-0 border-t border-[#222228] bg-[#09090B] font-mono text-[10px] text-[#8A8A93] overflow-auto max-h-60"
          >
            <code>{JSON.stringify(diagnosis, null, 2)}</code>
          </pre>
        </details>
      )}
    </div>
  );
}
