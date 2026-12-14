import { useEffect, useRef, useState, type KeyboardEvent, type PointerEvent } from 'react';
import { mediaThumbUrl, mediaUrl } from '../api/client';
import type { MediaAsset } from '../api/types';

type ZoomLevel = 'fit' | '1:1' | '2:1';
type AudioSource = 'A' | 'B' | 'mute';

interface SplitComparatorProps {
  jobId: string;
  mediaAId: string | null;
  mediaA?: MediaAsset;
  mediaBId: string;
  mediaB?: MediaAsset;
  fallbackIsVideo: boolean;
  fallbackWidth?: number;
  fallbackHeight?: number;
  isOverrideActive: boolean;
  onClearOverride?: () => void;
}

function formatClock(sec: number): string {
  if (!Number.isFinite(sec) || sec < 0) return '00:00.0';
  const mins = Math.floor(sec / 60);
  const rem = sec - mins * 60;
  return `${String(mins).padStart(2, '0')}:${rem.toFixed(1).padStart(4, '0')}`;
}

export function SplitComparator({
  jobId,
  mediaAId,
  mediaA,
  mediaBId,
  mediaB,
  fallbackIsVideo,
  fallbackWidth,
  fallbackHeight,
  isOverrideActive,
  onClearOverride,
}: SplitComparatorProps) {
  const canSplit = Boolean(mediaAId && mediaAId !== mediaBId);
  const [splitEnabled, setSplitEnabled] = useState(canSplit);
  const [splitPct, setSplitPct] = useState(50);

  // Image inspection state
  const [zoom, setZoom] = useState<ZoomLevel>('fit');
  const [pixelated, setPixelated] = useState(false);
  const [pan, setPan] = useState({ x: 0, y: 0 });

  // Synchronized video transport state
  const [playing, setPlaying] = useState(false);
  const [looping, setLooping] = useState(true);
  const [audioSource, setAudioSource] = useState<AudioSource>('B');
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);

  const stageBoxRef = useRef<HTMLDivElement>(null);
  const videoARef = useRef<HTMLVideoElement>(null);
  const videoBRef = useRef<HTMLVideoElement>(null);
  const scrubberRef = useRef<HTMLInputElement>(null);
  const panDragRef = useRef<{ startX: number; startY: number; origX: number; origY: number } | null>(null);
  const splitDragRef = useRef(false);

  // Auto-bind A/B split whenever a job has compare_media_id or Filmstrip sets an override.
  useEffect(() => {
    setSplitEnabled(canSplit);
    setSplitPct(50);
    setZoom('fit');
    setPan({ x: 0, y: 0 });
    setPlaying(false);
    setCurrentTime(0);
  }, [mediaAId, mediaBId, canSplit]);

  const bIsVideo = mediaB ? mediaB.media_type === 'video' : fallbackIsVideo;
  const aIsVideo = mediaA ? mediaA.media_type === 'video' : false;
  const isVideoView = bIsVideo;

  const w = mediaB?.width || fallbackWidth || 320;
  const h = mediaB?.height || fallbackHeight || 256;

  // Enforce strictly exclusive audio routing across both video elements.
  useEffect(() => {
    if (videoARef.current) {
      videoARef.current.muted = audioSource !== 'A';
    }
    if (videoBRef.current) {
      videoBRef.current.muted = audioSource !== 'B';
    }
  }, [audioSource, splitEnabled, mediaAId, mediaBId]);

  // Sync range CSS custom properties per modern-web-guidance/slider.
  useEffect(() => {
    const el = scrubberRef.current;
    if (!el) return;
    el.style.setProperty('--attr-min', '0');
    el.style.setProperty('--attr-max', String(duration || 1));
    el.style.setProperty('--control-value', String(currentTime));
  }, [currentTime, duration]);

  // Pragmatic video drift correction (|A - B| > 80ms) while playing.
  useEffect(() => {
    if (!playing || !isVideoView || !splitEnabled || !canSplit || !aIsVideo) {
      return;
    }
    let rafId = 0;
    const checkDrift = () => {
      const va = videoARef.current;
      const vb = videoBRef.current;
      if (va && vb && !vb.paused) {
        if (Math.abs(va.currentTime - vb.currentTime) > 0.08) {
          va.currentTime = vb.currentTime;
        }
      }
      rafId = requestAnimationFrame(checkDrift);
    };
    rafId = requestAnimationFrame(checkDrift);
    return () => cancelAnimationFrame(rafId);
  }, [playing, isVideoView, splitEnabled, canSplit, aIsVideo]);

  const handleTogglePlay = async () => {
    const vb = videoBRef.current;
    const va = videoARef.current;
    if (!vb) return;

    if (playing) {
      vb.pause();
      va?.pause();
      setPlaying(false);
      return;
    }

    if (va && splitEnabled && aIsVideo) {
      va.currentTime = vb.currentTime;
    }
    vb.muted = audioSource !== 'B';
    if (va) va.muted = audioSource !== 'A';

    try {
      await vb.play();
      if (va && splitEnabled && aIsVideo) {
        await va.play().catch(() => {});
      }
      setPlaying(true);
    } catch {
      setPlaying(false);
    }
  };

  const handleStop = () => {
    const vb = videoBRef.current;
    const va = videoARef.current;
    vb?.pause();
    va?.pause();
    if (vb) vb.currentTime = 0;
    if (va) va.currentTime = 0;
    setCurrentTime(0);
    setPlaying(false);
  };

  const handleSeek = (t: number) => {
    const clamped = Math.max(0, Math.min(duration || 0, t));
    if (videoBRef.current) videoBRef.current.currentTime = clamped;
    if (videoARef.current && aIsVideo) videoARef.current.currentTime = clamped;
    setCurrentTime(clamped);
  };

  const updateSplitFromClientX = (clientX: number) => {
    const rect = stageBoxRef.current?.getBoundingClientRect();
    if (!rect || rect.width <= 0) return;
    const next = ((clientX - rect.left) / rect.width) * 100;
    setSplitPct(Math.max(0, Math.min(100, next)));
  };

  const onDividerPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    e.stopPropagation();
    splitDragRef.current = true;
    e.currentTarget.setPointerCapture?.(e.pointerId);
    updateSplitFromClientX(e.clientX);
  };

  const onDividerPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!splitDragRef.current) return;
    updateSplitFromClientX(e.clientX);
  };

  const onDividerPointerUp = (e: PointerEvent<HTMLDivElement>) => {
    if (!splitDragRef.current) return;
    splitDragRef.current = false;
    e.currentTarget.releasePointerCapture?.(e.pointerId);
  };

  const onDividerKeyDown = (e: KeyboardEvent<HTMLDivElement>) => {
    const step = e.shiftKey ? 10 : 2;
    if (e.key === 'ArrowLeft') {
      e.preventDefault();
      setSplitPct((v) => Math.max(0, v - step));
    } else if (e.key === 'ArrowRight') {
      e.preventDefault();
      setSplitPct((v) => Math.min(100, v + step));
    } else if (e.key === 'Home') {
      e.preventDefault();
      setSplitPct(0);
    } else if (e.key === 'End') {
      e.preventDefault();
      setSplitPct(100);
    }
  };

  const onViewportPointerDown = (e: PointerEvent<HTMLDivElement>) => {
    if (isVideoView || zoom === 'fit') return;
    panDragRef.current = {
      startX: e.clientX,
      startY: e.clientY,
      origX: pan.x,
      origY: pan.y,
    };
    e.currentTarget.setPointerCapture?.(e.pointerId);
  };

  const onViewportPointerMove = (e: PointerEvent<HTMLDivElement>) => {
    if (!panDragRef.current) return;
    const dx = e.clientX - panDragRef.current.startX;
    const dy = e.clientY - panDragRef.current.startY;
    setPan({ x: panDragRef.current.origX + dx, y: panDragRef.current.origY + dy });
  };

  const onViewportPointerUp = (e: PointerEvent<HTMLDivElement>) => {
    if (!panDragRef.current) return;
    panDragRef.current = null;
    e.currentTarget.releasePointerCapture?.(e.pointerId);
  };

  const scaleFactor = zoom === '2:1' ? 2 : 1;
  const zoomed = !isVideoView && zoom !== 'fit';
  const zoomImgStyle = zoomed
    ? {
        width: `${w}px`,
        height: `${h}px`,
        maxWidth: 'none',
        maxHeight: 'none',
        transform: `translate3d(${pan.x}px, ${pan.y}px, 0) scale(${scaleFactor})`,
        transformOrigin: 'center center',
        imageRendering: pixelated ? ('pixelated' as const) : ('auto' as const),
      }
    : {
        imageRendering: !isVideoView && pixelated ? ('pixelated' as const) : ('auto' as const),
      };

  return (
    <div className="w-full h-full flex flex-col items-center justify-center gap-2.5 min-h-0">
      {/* Main Media + A/B Split Viewport */}
      <div
        ref={stageBoxRef}
        onPointerDown={onViewportPointerDown}
        onPointerMove={onViewportPointerMove}
        onPointerUp={onViewportPointerUp}
        className={`relative flex items-center justify-center border border-[#222228] bg-[#09090B] rounded-[3px] overflow-hidden select-none ${
          zoomed
            ? 'w-full h-[calc(100vh-370px)] min-h-[220px] cursor-grab active:cursor-grabbing'
            : 'max-w-full max-h-[calc(100%-78px)]'
        }`}
      >
        {/* Corner Badges */}
        {splitEnabled && canSplit && splitPct > 8 && (
          <span className="pointer-events-none absolute top-2.5 left-2.5 z-20 font-mono text-[10px] uppercase tracking-[0.06em] px-2 py-0.5 bg-[#0F0F12]/90 border border-[#222228] text-[#F2F2F2] rounded-[2px]">
            A · GUIDE
          </span>
        )}
        {(!splitEnabled || !canSplit || splitPct < 92) && (
          <span className="pointer-events-none absolute top-2.5 right-2.5 z-20 font-mono text-[10px] uppercase tracking-[0.06em] px-2 py-0.5 bg-[#0F0F12]/90 border border-[#222228] text-[#F2F2F2] rounded-[2px]">
            B · RENDER
          </span>
        )}

        {/* Base Layer B (Output) */}
        {isVideoView ? (
          <video
            ref={videoBRef}
            key={`b-${mediaBId}`}
            src={mediaUrl(mediaBId)}
            poster={mediaThumbUrl(mediaBId)}
            loop={looping}
            playsInline
            preload="metadata"
            width={w}
            height={h}
            onLoadedMetadata={(e) => {
              const d = e.currentTarget.duration;
              if (Number.isFinite(d) && d > 0) setDuration(d);
            }}
            onTimeUpdate={(e) => setCurrentTime(e.currentTarget.currentTime)}
            onEnded={() => {
              if (!looping) setPlaying(false);
            }}
            className="max-h-[calc(100vh-370px)] max-w-full object-contain bg-[#050507] block"
          />
        ) : zoomed ? (
          <div className="absolute inset-0 flex items-center justify-center overflow-hidden pointer-events-none bg-[#050507]">
            <img
              key={`b-${mediaBId}`}
              src={mediaUrl(mediaBId)}
              alt={`Rendered output for ${jobId}`}
              width={w}
              height={h}
              style={zoomImgStyle}
              draggable={false}
              className="shrink-0 bg-[#050507] block"
            />
          </div>
        ) : (
          <img
            key={`b-${mediaBId}`}
            src={mediaUrl(mediaBId)}
            alt={`Rendered output for ${jobId}`}
            width={w}
            height={h}
            style={zoomImgStyle}
            draggable={false}
            className="max-h-[calc(100vh-370px)] max-w-full object-contain bg-[#050507] block"
          />
        )}

        {/* Fixed outer split clip-path overlay with synchronized inner pan/scale transform */}
        {splitEnabled && canSplit && mediaAId && (
          <div
            data-testid="split-layer-a"
            style={{ clipPath: `inset(0 ${100 - splitPct}% 0 0)` }}
            className="absolute inset-0 flex items-center justify-center pointer-events-none bg-[#050507] overflow-hidden"
          >
            {aIsVideo ? (
              <video
                ref={videoARef}
                key={`a-${mediaAId}`}
                src={mediaUrl(mediaAId)}
                poster={mediaThumbUrl(mediaAId)}
                loop={looping}
                muted
                playsInline
                preload="metadata"
                width={mediaA?.width || w}
                height={mediaA?.height || h}
                className="w-full h-full object-contain"
              />
            ) : (
              <img
                key={`a-${mediaAId}`}
                src={mediaUrl(mediaAId)}
                alt="Comparison reference guide A"
                width={w}
                height={h}
                style={zoomImgStyle}
                draggable={false}
                className={zoomed ? 'shrink-0 block' : 'w-full h-full object-contain block'}
              />
            )}
          </div>
        )}

        {/* Vertical 1px #F2F2F2 Divider + Keyboard Accessible Split Handle */}
        {splitEnabled && canSplit && (
          <div
            data-testid="split-divider"
            style={{ left: `${splitPct}%` }}
            onPointerDown={onDividerPointerDown}
            onPointerMove={onDividerPointerMove}
            onPointerUp={onDividerPointerUp}
            onKeyDown={onDividerKeyDown}
            role="slider"
            tabIndex={0}
            aria-label="A/B split position"
            aria-valuemin={0}
            aria-valuemax={100}
            aria-valuenow={Math.round(splitPct)}
            className="absolute inset-y-0 z-30 -translate-x-1/2 w-5 flex items-center justify-center cursor-ew-resize focus:outline-none group"
          >
            <div className="w-[1px] h-full bg-[#F2F2F2] pointer-events-none" />
            <span className="absolute px-2 py-0.5 bg-[#09090B] border border-[#F2F2F2] group-focus-visible:outline-2 group-focus-visible:outline-[#F2F2F2] text-[#F2F2F2] font-mono text-[9.5px] uppercase tracking-[0.06em] whitespace-nowrap rounded-[2px] pointer-events-none">
              ◂ SPLIT ▸
            </span>
          </div>
        )}
      </div>

      {/* Synchronized Transport / Loupe / Split Controls */}
      <div className="w-full max-w-[780px] shrink-0 space-y-1.5 px-1">
        {isVideoView && (
          <div className="flex items-center gap-2">
            <input
              ref={scrubberRef}
              type="range"
              aria-label="Video playback timeline"
              min={0}
              max={duration > 0 ? duration : 1}
              step={0.01}
              value={currentTime}
              onChange={(e) => handleSeek(parseFloat(e.target.value))}
              className="tela-range flex-1"
            />
          </div>
        )}

        <div className="flex flex-wrap items-center justify-between gap-2 font-mono text-[10.5px]">
          {/* Left: Video transport OR Image Loupe */}
          {isVideoView ? (
            <div className="flex items-center gap-1.5">
              <span className="tabular-nums text-[#8A8A93] mr-1">
                {formatClock(currentTime)} / {formatClock(duration)}
                {mediaB?.frames ? ` · ${mediaB.frames}f` : ''}
              </span>
              <button
                type="button"
                onClick={() => handleSeek(currentTime - 1)}
                aria-label="Rewind 1 second"
                className="h-6 px-2 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
              >
                ↺ -1s
              </button>
              <button
                type="button"
                onClick={() => void handleTogglePlay()}
                className="h-6 px-2.5 border border-[#222228] bg-[#16161A] hover:bg-[#1E1E24] text-[#F2F2F2] rounded-[2px] cursor-pointer"
              >
                {playing ? '❚❚ PAUSE' : '▶ PLAY'}
              </button>
              <button
                type="button"
                onClick={handleStop}
                className="h-6 px-2 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
              >
                ■ STOP
              </button>
              <button
                type="button"
                onClick={() => handleSeek(currentTime + 1)}
                aria-label="Forward 1 second"
                className="h-6 px-2 border border-[#222228] bg-[#0F0F12] hover:bg-[#1E1E24] text-[#D4D4D8] rounded-[2px] cursor-pointer"
              >
                +1s ↻
              </button>
            </div>
          ) : (
            <div className="flex items-center gap-1.5">
              <div className="flex border border-[#222228] bg-[#0F0F12] rounded-[2px]">
                {(['fit', '1:1', '2:1'] as ZoomLevel[]).map((z) => {
                  const active = zoom === z;
                  return (
                    <button
                      key={z}
                      type="button"
                      onClick={() => {
                        setZoom(z);
                        if (z === 'fit') setPan({ x: 0, y: 0 });
                      }}
                      className={`h-6 px-2.5 uppercase cursor-pointer ${
                        active ? 'bg-[#F2F2F2] text-[#09090B] font-semibold' : 'text-[#8A8A93] hover:text-[#F2F2F2]'
                      }`}
                    >
                      {z}
                    </button>
                  );
                })}
              </div>
              <button
                type="button"
                onClick={() => setPixelated((v) => !v)}
                aria-pressed={pixelated}
                className={`h-6 px-2 border rounded-[2px] uppercase cursor-pointer ${
                  pixelated
                    ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
                    : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:text-[#F2F2F2]'
                }`}
              >
                PIXELATED
              </button>
              {zoom !== 'fit' && (pan.x !== 0 || pan.y !== 0) && (
                <button
                  type="button"
                  onClick={() => setPan({ x: 0, y: 0 })}
                  className="h-6 px-2 border border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:text-[#F2F2F2] rounded-[2px] cursor-pointer"
                >
                  RESET PAN
                </button>
              )}
            </div>
          )}

          {/* Right: Split Toggle, Audio Selector, Loop */}
          <div className="flex items-center gap-1.5">
            {canSplit && (
              <button
                type="button"
                onClick={() => setSplitEnabled((v) => !v)}
                aria-pressed={splitEnabled}
                className={`h-6 px-2.5 border rounded-[2px] uppercase cursor-pointer ${
                  splitEnabled
                    ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
                    : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:text-[#F2F2F2]'
                }`}
              >
                SPLIT A/B
              </button>
            )}

            {isOverrideActive && onClearOverride && (
              <button
                type="button"
                onClick={onClearOverride}
                className="h-6 px-2 border border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:text-[#F2F2F2] rounded-[2px] uppercase cursor-pointer"
              >
                RESET A
              </button>
            )}

            {isVideoView && (
              <>
                <div className="flex border border-[#222228] bg-[#0F0F12] rounded-[2px]">
                  {(['A', 'B', 'mute'] as AudioSource[]).map((src) => {
                    if (src === 'A' && (!splitEnabled || !aIsVideo)) return null;
                    const active = audioSource === src;
                    return (
                      <button
                        key={src}
                        type="button"
                        onClick={() => setAudioSource(src)}
                        className={`h-6 px-2 uppercase cursor-pointer ${
                          active ? 'bg-[#F2F2F2] text-[#09090B] font-semibold' : 'text-[#8A8A93] hover:text-[#F2F2F2]'
                        }`}
                      >
                        {src === 'mute' ? 'MUTE' : `AUDIO ${src}`}
                      </button>
                    );
                  })}
                </div>

                <button
                  type="button"
                  onClick={() => setLooping((v) => !v)}
                  aria-pressed={looping}
                  className={`h-6 px-2 border rounded-[2px] uppercase cursor-pointer ${
                    looping
                      ? 'border-[#F4F4F5] bg-[#1E1E24] text-[#F2F2F2]'
                      : 'border-[#222228] bg-[#0F0F12] text-[#8A8A93] hover:text-[#F2F2F2]'
                  }`}
                >
                  LOOP
                </button>
              </>
            )}
          </div>
        </div>
      </div>
    </div>
  );
}
