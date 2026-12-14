import { afterAll, beforeAll, beforeEach, describe, expect, it } from 'vitest';
import { cleanup, fireEvent, render, screen, waitFor } from '@testing-library/react';
import { execFileSync, spawn, type ChildProcess } from 'node:child_process';
import fs from 'node:fs';
import net from 'node:net';
import os from 'node:os';
import path from 'node:path';
import zlib from 'node:zlib';
import App from '../App';
import { uploadMediaFile } from '../api/client';
import { useWorkbenchStore } from '../store/workbenchStore';

const REPO_ROOT = path.resolve(__dirname, '../../..');
const NATIVE_FETCH = globalThis.fetch;

function getFreePort(): Promise<number> {
  return new Promise((resolve, reject) => {
    const srv = net.createServer();
    srv.unref();
    srv.on('error', reject);
    srv.listen(0, '127.0.0.1', () => {
      const addr = srv.address();
      if (!addr || typeof addr === 'string') {
        reject(new Error('unexpected addr'));
        return;
      }
      const { port } = addr;
      srv.close(() => resolve(port));
    });
  });
}

async function waitHealthy(baseURL: string): Promise<void> {
  const deadline = Date.now() + 10000;
  while (Date.now() < deadline) {
    try {
      const res = await NATIVE_FETCH(`${baseURL}/api/v1/healthz`);
      if (res.ok) return;
    } catch {
      // retry
    }
    await new Promise((r) => setTimeout(r, 50));
  }
  throw new Error(`Timed out waiting for ${baseURL}/api/v1/healthz`);
}

function makeCookieJarFetch(): typeof fetch {
  const cookies = new Map<string, string>();
  return async (input: RequestInfo | URL, init?: RequestInit) => {
    const { signal, ...restInit } = init ?? {};
    if (signal?.aborted) {
      throw new DOMException('Aborted', 'AbortError');
    }
    const headers = new Headers(restInit.headers);
    if (cookies.size > 0 && !headers.has('cookie')) {
      const jar = Array.from(cookies.entries())
        .map(([k, v]) => `${k}=${v}`)
        .join('; ');
      headers.set('Cookie', jar);
    }
    const res = await new Promise<Response>((resolve, reject) => {
      const onAbort = () => reject(new DOMException('Aborted', 'AbortError'));
      signal?.addEventListener('abort', onAbort, { once: true });
      NATIVE_FETCH(input, { ...restInit, headers }).then(
        (r) => {
          signal?.removeEventListener('abort', onAbort);
          resolve(r);
        },
        (err) => {
          signal?.removeEventListener('abort', onAbort);
          reject(err);
        },
      );
    });
    const getSetCookie = (res.headers as unknown as { getSetCookie?: () => string[] }).getSetCookie;
    const rawSetCookies = typeof getSetCookie === 'function' ? getSetCookie.call(res.headers) : [];
    for (const sc of rawSetCookies) {
      const pair = sc.split(';', 1)[0];
      const eq = pair.indexOf('=');
      if (eq > 0) {
        const name = pair.slice(0, eq).trim();
        const val = pair.slice(eq + 1).trim();
        if (val === '' || /max-age=0/i.test(sc)) {
          cookies.delete(name);
        } else {
          cookies.set(name, val);
        }
      }
    }
    return res;
  };
}

// Build a genuine, valid PNG binary using Node zlib so Go's image.DecodeConfig & png.Decode succeed.
function buildValidPNG(width: number, height: number): Uint8Array {
  const crcTable = new Uint32Array(256);
  for (let n = 0; n < 256; n++) {
    let c = n;
    for (let k = 0; k < 8; k++) {
      c = c & 1 ? 0xedb88320 ^ (c >>> 1) : c >>> 1;
    }
    crcTable[n] = c >>> 0;
  }
  const crc32 = (buf: Uint8Array) => {
    let c = 0xffffffff;
    for (let i = 0; i < buf.length; i++) {
      c = crcTable[(c ^ buf[i]) & 0xff] ^ (c >>> 8);
    }
    return (c ^ 0xffffffff) >>> 0;
  };
  const makeChunk = (type: string, data: Uint8Array) => {
    const typeBuf = Buffer.from(type, 'ascii');
    const lenBuf = Buffer.alloc(4);
    lenBuf.writeUInt32BE(data.length, 0);
    const crcInput = Buffer.concat([typeBuf, Buffer.from(data)]);
    const crcBuf = Buffer.alloc(4);
    crcBuf.writeUInt32BE(crc32(crcInput), 0);
    return Buffer.concat([lenBuf, typeBuf, Buffer.from(data), crcBuf]);
  };

  const ihdr = Buffer.alloc(13);
  ihdr.writeUInt32BE(width, 0);
  ihdr.writeUInt32BE(height, 4);
  ihdr[8] = 8; // bit depth
  ihdr[9] = 6; // RGBA

  const stride = 1 + width * 4;
  const raw = Buffer.alloc(stride * height);
  let state = 0x9e3779b9;
  for (let y = 0; y < height; y++) {
    raw[y * stride] = 0;
    for (let x = 0; x < width; x++) {
      state = (Math.imul(state, 1664525) + 1013904223) >>> 0;
      const off = y * stride + 1 + x * 4;
      raw[off] = (state >>> 24) & 0xff;
      raw[off + 1] = (state >>> 16) & 0xff;
      raw[off + 2] = (state >>> 8) & 0xff;
      raw[off + 3] = 255;
    }
  }
  const idat = zlib.deflateSync(raw);
  return new Uint8Array(
    Buffer.concat([
      Buffer.from([0x89, 0x50, 0x4e, 0x47, 0x0d, 0x0a, 0x1a, 0x0a]),
      makeChunk('IHDR', ihdr),
      makeChunk('IDAT', idat),
      makeChunk('IEND', Buffer.alloc(0)),
    ]),
  );
}

function resetWorkbenchStore() {
  useWorkbenchStore.setState({
    authStatus: 'checking',
    authRequired: false,
    authError: null,
    diagnosis: null,
    telemetry: null,
    engineState: null,
    sseConnected: false,
    modelsData: null,
    recipes: [],
    refmods: [],
    jobs: [],
    selectedJobId: null,
    consoleLogs: [],
    mediaById: {},
    attachments: [],
    uploads: [],
    mode: 'video',
    aspectPreset: '9:16',
    request: {
      mode: 'video',
      checkpoint: 'minimax-h3-ref2va-int4.safetensors',
      prompt: '',
      width: 736,
      height: 1312,
      size: '736x1312',
      frames: 73,
      seed: 1489,
      sampler: 'euler',
      spark: 'on',
      dit_quant: 'auto',
      text_quant: 'auto',
      attn_quant: 'auto',
      vram_budget: 'auto',
      ram_budget: 'auto',
    },
    preview: null,
    previewLoading: false,
    hasAttemptedSubmit: false,
    submitting: false,
    submitError: null,
    activeDrawer: null,
    compareOverrideAId: null,
    downloadSpeedsBps: {},
    downloadTrackers: {},
  });
}

describe('telaio workbench integration against live mock server', () => {
  let tmpRoot = '';
  let testBin = '';
  let openProc: ChildProcess | null = null;
  let openURL = '';

  beforeAll(async () => {
    tmpRoot = fs.mkdtempSync(path.join(os.tmpdir(), 'telaio-web-int-'));
    testBin = path.join(tmpRoot, process.platform === 'win32' ? 'telaio.exe' : 'telaio');

    execFileSync('go', ['build', '-o', testBin, './cmd/telaio'], {
      cwd: REPO_ROOT,
      env: { ...process.env, CGO_ENABLED: '0' },
      stdio: 'pipe',
    });

    const port = await getFreePort();
    openURL = `http://127.0.0.1:${port}`;
    openProc = spawn(
      testBin,
      [
        '--mock',
        '--listen',
        `127.0.0.1:${port}`,
        '--data-dir',
        path.join(tmpRoot, 'data-open'),
        '--models-dir',
        path.join(tmpRoot, 'models-open'),
      ],
      { stdio: 'ignore' },
    );
    await waitHealthy(openURL);
  });

  afterAll(() => {
    if (openProc) {
      openProc.kill('SIGTERM');
      openProc = null;
    }
    if (tmpRoot) {
      fs.rmSync(tmpRoot, { recursive: true, force: true });
    }
  });

  beforeEach(() => {
    cleanup();
    resetWorkbenchStore();
    window.__TELAIO_API_BASE__ = openURL;
    window.__TELAIO_FETCH__ = makeCookieJarFetch();
  });

  it('serves embedded web/dist bundle, runs doctor + live preview + image edit upload + job render', async () => {
    // 1. Verify embedded SPA HTML and hashed asset are served directly by the Go binary.
    const rootRes = await NATIVE_FETCH(`${openURL}/`);
    expect(rootRes.status).toBe(200);
    const html = await rootRes.text();
    expect(html).toContain('<div id="root"></div>');
    const jsMatch = html.match(/src="(\/assets\/[^"]+\.js)"/);
    expect(jsMatch).not.toBeNull();
    const assetRes = await NATIVE_FETCH(`${openURL}${jsMatch![1]}`);
    expect(assetRes.status).toBe(200);

    // 2. Render full Workbench and verify doctor + Go preview sync.
    render(<App />);

    await waitFor(() => {
      expect(screen.getByText(/L4 · .*VRAM/i)).toBeInTheDocument();
    });

    const cliRegion = await screen.findByRole('region', { name: /Live CLI command preview/i });
    await waitFor(() => {
      expect(cliRegion.textContent).toContain('--checkpoint minimax-h3-ref2va-int4.safetensors');
      expect(cliRegion.textContent).toContain('--frames 73');
    });

    // Click <Picture 1> pill to insert into prompt textarea.
    fireEvent.click(screen.getByRole('button', { name: '<Picture 1>' }));
    const promptInput = screen.getByLabelText(/^PROMPT ·/i) as HTMLTextAreaElement;
    expect(promptInput.value).toContain('<Picture 1>');

    // Collapsed Inspector disclosures stay closed by default.
    const samplingSummary = screen.getByText('SAMPLING & KNOTS').closest('details');
    expect(samplingSummary?.open).toBe(false);

    // 3. Switch to IMAGE mode -> selects Ideogram 4.6, updates prompt header & shows SNAPBACK.
    fireEvent.click(screen.getByRole('button', { name: 'image' }));
    await waitFor(() => {
      expect(screen.getByText('PROMPT · IDEOGRAM 4.6')).toBeInTheDocument();
      expect(screen.getByRole('button', { name: /SNAPBACK ON/i })).toBeInTheDocument();
    });
    expect(screen.queryByLabelText('Negative Prompt')).toBeNull();

    // 4. Upload a real 32x32 PNG file via REFERENCES input and verify Go preview compiles --ref + --snapback on.
    const pngBytes = buildValidPNG(32, 32);
    const file = new File([pngBytes.buffer as ArrayBuffer], 'portrait.png', { type: 'image/png' });
    const fileInput = screen.getByLabelText('Upload reference media') as HTMLInputElement;
    fireEvent.change(fileInput, { target: { files: [file] } });

    await waitFor(() => {
      expect(screen.getByText('REFERENCES (1)')).toBeInTheDocument();
      expect(screen.getByText('portrait.png')).toBeInTheDocument();
    });

    await waitFor(() => {
      expect(cliRegion.textContent).toContain('--checkpoint ideogram_4.6_int8_convrot.safetensors');
      expect(cliRegion.textContent).toContain('--ref ');
      expect(cliRegion.textContent).toContain('--snapback on');
    });

    // 5. Submit render job and verify completion opens Split A/B + Filmstrip thumbnails.
    const editPrompt = 'Change the denim jacket to a tailored charcoal wool coat.';
    fireEvent.change(screen.getByLabelText(/^PROMPT ·/i), {
      target: { value: editPrompt },
    });
    const renderBtn = screen.getByRole('button', { name: 'RENDER IMAGE' });
    await waitFor(() => expect(renderBtn).not.toBeDisabled());
    fireEvent.click(renderBtn);

    await waitFor(() => {
      expect(screen.getByText('A · GUIDE')).toBeInTheDocument();
      expect(screen.getByText('B · RENDER')).toBeInTheDocument();
      expect(screen.getByAltText(/Rendered output for job_/i)).toBeInTheDocument();
    });

    // Split divider supports keyboard arrows and updates clip-path.
    const divider = screen.getByTestId('split-divider');
    expect(divider).toHaveAttribute('aria-valuenow', '50');
    fireEvent.keyDown(divider, { key: 'ArrowRight' });
    expect(divider).toHaveAttribute('aria-valuenow', '52');
    expect(screen.getByTestId('split-layer-a')).toHaveStyle({ clipPath: 'inset(0 48% 0 0)' });

    // Image Loupe toggles cleanly.
    fireEvent.click(screen.getByRole('button', { name: '2:1' }));
    fireEvent.click(screen.getByRole('button', { name: 'PIXELATED' }));
    expect(screen.getByAltText(/Rendered output for job_/i)).toHaveStyle({ imageRendering: 'pixelated' });

    // Console tablist switches from CLI PREVIEW to LOGS.
    const logsTab = screen.getByRole('tab', { name: /LOGS/i });
    fireEvent.click(logsTab);
    expect(logsTab).toHaveAttribute('aria-selected', 'true');
    expect(screen.getByRole('region', { name: 'Process log stream' })).toBeInTheDocument();
    fireEvent.click(screen.getByRole('tab', { name: 'CLI PREVIEW' }));

    // Filmstrip renders thumbnails (/thumb) and 1-click RELOAD hydrates mode, prompt, and refs back.
    const filmstrip = screen.getByLabelText('Recent renders filmstrip');
    const thumbImgs = filmstrip.querySelectorAll('img');
    expect(thumbImgs.length).toBeGreaterThanOrEqual(1);
    expect(thumbImgs[0].getAttribute('src')).toContain('/thumb');

    // Switch away to video + mutate prompt, then click RELOAD on Filmstrip.
    fireEvent.click(screen.getByRole('button', { name: 'video' }));
    await waitFor(() => expect(screen.getByText('PROMPT · MINIMAX-H3')).toBeInTheDocument());
    fireEvent.change(screen.getByLabelText(/^PROMPT ·/i), { target: { value: 'temporary text' } });
    fireEvent.click(filmstrip.querySelector('button[title="Reload parameters into composer"]')!);

    await waitFor(() => {
      expect(screen.getByText('PROMPT · IDEOGRAM 4.6')).toBeInTheDocument();
      expect((screen.getByLabelText(/^PROMPT ·/i) as HTMLTextAreaElement).value).toBe(editPrompt);
      expect(screen.getByText('REFERENCES (1)')).toBeInTheDocument();
    });

    // 6. Queue Drawer: enqueue a small batch of jobs, filter to queued, and cancel one deterministically.
    const specForQueue = useWorkbenchStore.getState().request;
    await Promise.all(
      [0, 1, 2, 3, 4].map(() =>
        fetch(`${openURL}/api/v1/jobs`, {
          method: 'POST',
          headers: { 'Content-Type': 'application/json' },
          body: JSON.stringify(specForQueue),
        }),
      ),
    );
    await useWorkbenchStore.getState().refreshJobs();
    fireEvent.click(screen.getByRole('button', { name: /QUEUE \(/i }));
    expect(screen.getByText('QUEUE & HISTORY')).toBeInTheDocument();
    const statusFilter = screen.getByLabelText('Status Filter');
    fireEvent.change(statusFilter, { target: { value: 'queued' } });
    const cancelButtons = await screen.findAllByRole('button', { name: 'CANCEL' }, { timeout: 4000 });
    fireEvent.click(cancelButtons[0]);
    fireEvent.change(statusFilter, { target: { value: 'cancelled' } });
    await waitFor(
      () => {
        expect(screen.getAllByText(/image · cancelled/i).length).toBeGreaterThanOrEqual(1);
      },
      { timeout: 5000 },
    );
    fireEvent.click(screen.getByRole('button', { name: 'CLOSE ×' }));

    // 7. Models Drawer: simulate HF catalog download and verify item flips from GET -> READY.
    fireEvent.click(screen.getByRole('button', { name: 'MODELS' }));
    expect(screen.getByText('MODELS & DOWNLOADS')).toBeInTheDocument();
    expect(screen.getByText(/Colab L4 · Low-Disk Starter/i)).toBeInTheDocument();
    const getButtons = screen.getAllByRole('button', { name: 'GET' });
    const getBefore = getButtons.length;
    expect(getBefore).toBeGreaterThan(0);
    // Pick qwen3vl_2b_instruct or first enabled GET button (e.g. Qwen3-VL 2B / H3 Image).
    const enabledGet = getButtons.find((b) => !(b as HTMLButtonElement).disabled)!;
    expect(enabledGet).toBeDefined();
    fireEvent.click(enabledGet);
    await waitFor(
      () => {
        expect(screen.getAllByRole('button', { name: 'GET' }).length).toBeLessThan(getBefore);
      },
      { timeout: 6000 },
    );
    fireEvent.click(screen.getByRole('button', { name: 'CLOSE ×' }));

    // 8. RefMods Drawer: bake a RefMod from the uploaded image -> appears in Installed RefMods.
    fireEvent.click(screen.getByRole('button', { name: 'REFMODS' }));
    expect(screen.getByText('REFMOD LIBRARY & BAKER')).toBeInTheDocument();
    fireEvent.change(screen.getByLabelText('Output Name'), { target: { value: 'dama_hero_m5' } });
    fireEvent.click(screen.getByRole('button', { name: 'BAKE REFMOD' }));
    await waitFor(
      () => {
        expect(screen.getByText(/dama_hero_m5\.safetensors/i)).toBeInTheDocument();
      },
      { timeout: 6000 },
    );
    fireEvent.click(screen.getByRole('button', { name: 'CLOSE ×' }));

    // 9. Settings / Doctor Drawer: inspect Capabilities Matrix & POST /free.
    fireEvent.click(screen.getByRole('button', { name: 'Settings' }));
    expect(screen.getByText('BINARY CAPABILITIES MATRIX')).toBeInTheDocument();
    expect(screen.getByText('Ideogram 4.6 dev')).toBeInTheDocument();
    fireEvent.click(screen.getByRole('button', { name: 'CLOSE ×' }));
  });

  it('uploads multi-chunk media >= threshold reliably and enforces --token AuthGate session cookie', async () => {
    // 1. Multi-chunk upload verification directly against live Go /upload/init + PATCH + /complete.
    const bigPng = buildValidPNG(48, 48); // > 3 KB so chunkSize=1024 splits into >=3 chunks
    expect(bigPng.byteLength).toBeGreaterThan(2500);
    const chunkFile = new File([bigPng.buffer as ArrayBuffer], 'chunked_ref.png', { type: 'image/png' });
    const progressPoints: number[] = [];
    const asset = await uploadMediaFile(chunkFile, {
      chunkThresholdBytes: 1024,
      chunkSizeBytes: 1024,
      onProgress: (u) => progressPoints.push(u),
    });
    expect(asset.media_type).toBe('image');
    expect(asset.width).toBe(48);
    expect(asset.height).toBe(48);
    expect(asset.bytes).toBe(bigPng.byteLength);
    expect(progressPoints[progressPoints.length - 1]).toBe(bigPng.byteLength);

    // 2. Protected server with --token renders AuthGate and unlocks via HttpOnly session cookie.
    const authPort = await getFreePort();
    const authURL = `http://127.0.0.1:${authPort}`;
    const authProc = spawn(
      testBin,
      [
        '--mock',
        '--token',
        'studio-secret-token',
        '--listen',
        `127.0.0.1:${authPort}`,
        '--data-dir',
        path.join(tmpRoot, 'data-auth'),
        '--models-dir',
        path.join(tmpRoot, 'models-auth'),
      ],
      { stdio: 'ignore' },
    );

    try {
      await waitHealthy(authURL);
      cleanup();
      resetWorkbenchStore();
      window.__TELAIO_API_BASE__ = authURL;
      window.__TELAIO_FETCH__ = makeCookieJarFetch();

      render(<App />);

      const tokenInput = await screen.findByLabelText(/ACCESS TOKEN/i);
      fireEvent.change(tokenInput, { target: { value: 'studio-secret-token' } });
      fireEvent.click(screen.getByRole('button', { name: 'AUTHENTICATE' }));

      await waitFor(() => {
        expect(screen.getByText(/L4 · .*VRAM/i)).toBeInTheDocument();
        expect(screen.getByText('01 · PROMPT & MEDIA')).toBeInTheDocument();
      });
    } finally {
      authProc.kill('SIGTERM');
    }
  });
});
