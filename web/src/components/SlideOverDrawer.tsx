import { useEffect, useId, useRef } from 'react';
import { useWorkbenchStore } from '../store/workbenchStore';
import { ModelsPanel } from './drawers/ModelsPanel';
import { QueuePanel } from './drawers/QueuePanel';
import { RefModsPanel } from './drawers/RefModsPanel';
import { SettingsDoctorPanel } from './drawers/SettingsDoctorPanel';

export function SlideOverDrawer() {
  const activeDrawer = useWorkbenchStore((s) => s.activeDrawer);
  const setDrawer = useWorkbenchStore((s) => s.setDrawer);

  const dialogRef = useRef<HTMLDialogElement>(null);
  const titleId = useId();

  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    if (activeDrawer) {
      if (!dialog.open) {
        dialog.showModal();
      }
    } else if (dialog.open) {
      dialog.close();
    }
  }, [activeDrawer]);

  // Mandatory Safari light-dismiss fallback when HTMLDialogElement.prototype.closedBy is unsupported.
  useEffect(() => {
    const dialog = dialogRef.current;
    if (!dialog) return;

    const handleClose = () => {
      if (useWorkbenchStore.getState().activeDrawer !== null) {
        setDrawer(null);
      }
    };
    dialog.addEventListener('close', handleClose);

    if (!('closedBy' in HTMLDialogElement.prototype)) {
      const handleBackdropClick = (event: MouseEvent) => {
        if (event.target !== dialog) return;
        const rect = dialog.getBoundingClientRect();
        const inside =
          rect.top <= event.clientY &&
          event.clientY <= rect.top + rect.height &&
          rect.left <= event.clientX &&
          event.clientX <= rect.left + rect.width;
        if (!inside) {
          dialog.close();
        }
      };
      dialog.addEventListener('click', handleBackdropClick);
      return () => {
        dialog.removeEventListener('close', handleClose);
        dialog.removeEventListener('click', handleBackdropClick);
      };
    }

    return () => {
      dialog.removeEventListener('close', handleClose);
    };
  }, [setDrawer]);

  const titleMap: Record<string, string> = {
    queue: 'QUEUE & HISTORY',
    models: 'MODELS & DOWNLOADS',
    refmods: 'REFMOD LIBRARY & BAKER',
    settings: 'SYSTEM & DOCTOR',
  };

  return (
    <dialog
      ref={dialogRef}
      aria-labelledby={titleId}
      {...({ closedby: 'any' } as Record<string, string>)}
      className="tela-dialog fixed inset-y-0 right-0 left-auto h-screen w-full max-w-[480px]"
    >
      <div className="h-full w-full bg-[#0F0F12] border-l border-[#222228] flex flex-col">
        <div className="h-[42px] shrink-0 px-4 border-b border-[#222228] flex items-center justify-between">
          <h2 id={titleId} className="font-mono text-[12px] font-semibold uppercase tracking-[0.08em] text-[#F2F2F2] m-0">
            {activeDrawer ? titleMap[activeDrawer] : ''}
          </h2>
          <button
            type="button"
            onClick={() => setDrawer(null)}
            className="h-7 px-2.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] font-mono text-[10.5px] text-[#D4D4D8] rounded-[2px] cursor-pointer"
          >
            CLOSE ×
          </button>
        </div>

        <div className="flex-1 min-h-0 overflow-y-auto panel-scroller p-4">
          {activeDrawer === 'queue' && <QueuePanel />}
          {activeDrawer === 'models' && <ModelsPanel />}
          {activeDrawer === 'refmods' && <RefModsPanel />}
          {activeDrawer === 'settings' && <SettingsDoctorPanel />}
        </div>
      </div>
    </dialog>
  );
}
