import { useEffect, useState } from 'react';
import { connectEvents } from './api/sse';
import { AuthGate } from './components/AuthGate';
import { InspectorColumn } from './components/InspectorColumn';
import { PromptMediaColumn } from './components/PromptMediaColumn';
import { SlideOverDrawer } from './components/SlideOverDrawer';
import { StageColumn } from './components/StageColumn';
import { TopBar } from './components/TopBar';
import { usePreviewSync } from './hooks/usePreviewSync';
import { useWorkbenchStore } from './store/workbenchStore';

type MobileTab = 'prompt' | 'stage' | 'inspector';

export function App() {
  const authStatus = useWorkbenchStore((s) => s.authStatus);
  const bootstrap = useWorkbenchStore((s) => s.bootstrap);

  const setSSEConnected = useWorkbenchStore((s) => s.setSSEConnected);
  const handleSystemHello = useWorkbenchStore((s) => s.handleSystemHello);
  const setEngineState = useWorkbenchStore((s) => s.setEngineState);
  const setTelemetry = useWorkbenchStore((s) => s.setTelemetry);
  const upsertJob = useWorkbenchStore((s) => s.upsertJob);
  const updateJobProgress = useWorkbenchStore((s) => s.updateJobProgress);
  const failJob = useWorkbenchStore((s) => s.failJob);
  const appendConsoleLog = useWorkbenchStore((s) => s.appendConsoleLog);
  const upsertDownload = useWorkbenchStore((s) => s.upsertDownload);
  const refreshMedia = useWorkbenchStore((s) => s.refreshMedia);
  const refreshModels = useWorkbenchStore((s) => s.refreshModels);
  const refreshRefMods = useWorkbenchStore((s) => s.refreshRefMods);

  const [mobileTab, setMobileTab] = useState<MobileTab>('prompt');

  usePreviewSync();

  useEffect(() => {
    void bootstrap();
  }, [bootstrap]);

  useEffect(() => {
    if (authStatus !== 'authenticated') {
      return;
    }
    const disconnect = connectEvents({
      onConnectionChange: setSSEConnected,
      onSystemHello: handleSystemHello,
      onEngineState: setEngineState,
      onTelemetry: setTelemetry,
      onJobQueued: upsertJob,
      onJobProgress: (p) => updateJobProgress(p.job_id, p.status, p.stage, p.progress),
      onJobLog: (l) => appendConsoleLog(l.job_id, l.line),
      onJobCompleted: (j) => {
        upsertJob(j);
        if (j.output_media_id) {
          void refreshMedia();
        }
        if (j.mode === 'refmod') {
          void refreshRefMods();
        }
      },
      onJobFailed: (f) => failJob(f.job_id, f.error),
      onJobCancelled: upsertJob,
      onDownloadUpdate: (dl) => {
        upsertDownload(dl);
        if (dl.status === 'completed') {
          void refreshModels(true);
        }
      },
    });
    return disconnect;
  }, [
    authStatus,
    setSSEConnected,
    handleSystemHello,
    setEngineState,
    setTelemetry,
    upsertJob,
    updateJobProgress,
    failJob,
    appendConsoleLog,
    upsertDownload,
    refreshMedia,
    refreshModels,
    refreshRefMods,
  ]);

  if (authStatus === 'checking') {
    return (
      <div className="h-screen w-screen bg-[#09090B] text-[#8A8A93] font-mono text-[12px] flex items-center justify-center stage-dot-grid">
        ░▒▓█ CONNECTING TO TELAIO...
      </div>
    );
  }

  if (authStatus === 'login_required') {
    return <AuthGate />;
  }

  return (
    <div className="h-screen w-screen overflow-hidden flex flex-col bg-[#09090B] text-[#F2F2F2]">
      <TopBar />

      {/* Mobile / Narrow Viewport Column Switcher (< lg) */}
      <div className="lg:hidden grid grid-cols-3 border-b border-[#222228] bg-[#0F0F12] shrink-0">
        {(['prompt', 'stage', 'inspector'] as MobileTab[]).map((tab) => {
          const active = mobileTab === tab;
          return (
            <button
              key={tab}
              type="button"
              onClick={() => setMobileTab(tab)}
              className={`h-8 font-mono text-[10.5px] uppercase tracking-[0.06em] cursor-pointer ${
                active ? 'bg-[#F2F2F2] text-[#09090B] font-semibold' : 'text-[#8A8A93]'
              }`}
            >
              {tab}
            </button>
          );
        })}
      </div>

      {/* Fixed 3-Column 100vh Studio Grid */}
      <main className="flex-1 min-h-0 grid grid-cols-1 lg:grid-cols-[330px_minmax(0,1fr)_320px]">
        <div className={`min-h-0 h-full ${mobileTab === 'prompt' ? 'block' : 'hidden lg:block'}`}>
          <PromptMediaColumn />
        </div>
        <div className={`min-h-0 h-full ${mobileTab === 'stage' ? 'block' : 'hidden lg:block'}`}>
          <StageColumn />
        </div>
        <div className={`min-h-0 h-full ${mobileTab === 'inspector' ? 'block' : 'hidden lg:block'}`}>
          <InspectorColumn />
        </div>
      </main>

      <SlideOverDrawer />
    </div>
  );
}

export default App;
