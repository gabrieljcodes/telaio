import { apiBase } from './client';
import type { Download, EngineStateSnapshot, GPUTelemetry, Job } from './types';

export interface SSEHandlers {
  onConnectionChange?: (connected: boolean) => void;
  onSystemHello?: (data: { version?: string; engine?: EngineStateSnapshot; telemetry?: GPUTelemetry }) => void;
  onEngineState?: (snap: EngineStateSnapshot) => void;
  onTelemetry?: (tel: GPUTelemetry) => void;
  onJobQueued?: (job: Job) => void;
  onJobProgress?: (data: { job_id: string; status: Job['status']; stage: string; progress: number }) => void;
  onJobLog?: (data: { job_id: string; line: string }) => void;
  onJobCompleted?: (job: Job) => void;
  onJobFailed?: (data: { job_id: string; error: string }) => void;
  onJobCancelled?: (job: Job) => void;
  onDownloadUpdate?: (dl: Download) => void;
}

export function connectEvents(handlers: SSEHandlers): () => void {
  if (typeof EventSource === 'undefined') {
    return () => {};
  }

  let closed = false;
  let es: EventSource | null = null;
  let retryTimer: ReturnType<typeof setTimeout> | null = null;
  let retryMs = 1000;

  const parseAndCall = <T,>(raw: string, cb?: (payload: T) => void) => {
    if (!cb) return;
    try {
      cb(JSON.parse(raw) as T);
    } catch {
      // ignore malformed SSE JSON frame
    }
  };

  const open = () => {
    if (closed) return;
    es = new EventSource(`${apiBase()}/api/v1/events`, { withCredentials: true });

    es.onopen = () => {
      retryMs = 1000;
      handlers.onConnectionChange?.(true);
    };

    es.addEventListener('system.hello', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onSystemHello));
    es.addEventListener('engine.state', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onEngineState));
    es.addEventListener('telemetry.gpu', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onTelemetry));
    es.addEventListener('job.queued', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onJobQueued));
    es.addEventListener('job.progress', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onJobProgress));
    es.addEventListener('job.log', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onJobLog));
    es.addEventListener('job.completed', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onJobCompleted));
    es.addEventListener('job.failed', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onJobFailed));
    es.addEventListener('job.cancelled', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onJobCancelled));
    es.addEventListener('download.progress', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onDownloadUpdate));
    es.addEventListener('download.completed', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onDownloadUpdate));
    es.addEventListener('download.failed', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onDownloadUpdate));
    es.addEventListener('download.cancelled', (ev) => parseAndCall((ev as MessageEvent).data, handlers.onDownloadUpdate));

    es.onerror = () => {
      handlers.onConnectionChange?.(false);
      if (es) {
        es.close();
        es = null;
      }
      if (!closed) {
        retryTimer = setTimeout(() => {
          retryMs = Math.min(retryMs * 2, 10000);
          open();
        }, retryMs);
      }
    };
  };

  open();

  return () => {
    closed = true;
    if (retryTimer) {
      clearTimeout(retryTimer);
      retryTimer = null;
    }
    if (es) {
      es.close();
      es = null;
    }
    handlers.onConnectionChange?.(false);
  };
}
