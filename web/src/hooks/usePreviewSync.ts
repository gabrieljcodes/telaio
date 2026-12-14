import { useEffect, useRef } from 'react';
import { previewJob } from '../api/client';
import { useWorkbenchStore } from '../store/workbenchStore';

// usePreviewSync synchronizes every CompileRequest change with Go's internal/compiler
// via POST /api/v1/jobs/preview using 150ms debounce and AbortController cancellation.
export function usePreviewSync() {
  const authStatus = useWorkbenchStore((s) => s.authStatus);
  const request = useWorkbenchStore((s) => s.request);
  const setPreviewResult = useWorkbenchStore((s) => s.setPreviewResult);
  const isFirstRef = useRef(true);

  useEffect(() => {
    if (authStatus !== 'authenticated') {
      return;
    }

    const controller = new AbortController();
    const delayMs = isFirstRef.current ? 0 : 150;
    isFirstRef.current = false;

    setPreviewResult(useWorkbenchStore.getState().preview, true);

    const timer = setTimeout(() => {
      void previewJob(request, controller.signal)
        .then((res) => {
          if (!controller.signal.aborted) {
            setPreviewResult(res, false);
          }
        })
        .catch((err) => {
          if (!controller.signal.aborted && (err as { name?: string })?.name !== 'AbortError') {
            setPreviewResult(useWorkbenchStore.getState().preview, false);
          }
        });
    }, delayMs);

    return () => {
      clearTimeout(timer);
      controller.abort();
    };
  }, [authStatus, request, setPreviewResult]);
}
