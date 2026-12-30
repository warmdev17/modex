import { useCallback, useEffect, useRef, useState } from 'react';
import { Maximize2, Minimize2, Pause, Play, Volume2, VolumeX } from 'lucide-react';

interface ModexVideoPlayerProps {
  src: string;
  onError: () => void;
}

const AUTO_HIDE_DELAY_MS = 1800;
const LEAVE_HIDE_DELAY_MS = 250;
const CLICK_HIDE_MOVE_SUPPRESS_MS = 250;

function formatVideoTime(rawSeconds: number): string {
  if (!Number.isFinite(rawSeconds) || rawSeconds < 0) return '0:00';
  const total = Math.floor(rawSeconds);
  const hrs = Math.floor(total / 3600);
  const mins = Math.floor((total % 3600) / 60);
  const secs = total % 60;
  if (hrs > 0) {
    return `${hrs}:${String(mins).padStart(2, '0')}:${String(secs).padStart(2, '0')}`;
  }
  return `${mins}:${String(secs).padStart(2, '0')}`;
}

export function ModexVideoPlayer({ src, onError }: ModexVideoPlayerProps) {
  const stageRef = useRef<HTMLDivElement | null>(null);
  const videoRef = useRef<HTMLVideoElement | null>(null);
  const hideTimerRef = useRef<number | null>(null);
  const suppressMoveUntilRef = useRef(0);

  const [playing, setPlaying] = useState(false);
  const [controlsVisible, setControlsVisible] = useState(true);
  const [currentTime, setCurrentTime] = useState(0);
  const [duration, setDuration] = useState(0);
  const [muted, setMuted] = useState(false);
  const [scrubbing, setScrubbing] = useState(false);
  const [isFullscreen, setIsFullscreen] = useState(false);

  const clearHideTimer = useCallback(() => {
    if (hideTimerRef.current !== null) {
      window.clearTimeout(hideTimerRef.current);
      hideTimerRef.current = null;
    }
  }, []);

  const scheduleHide = useCallback(
    (delayMs = AUTO_HIDE_DELAY_MS) => {
      clearHideTimer();
      hideTimerRef.current = window.setTimeout(() => {
        hideTimerRef.current = null;
        setControlsVisible(false);
      }, delayMs);
    },
    [clearHideTimer],
  );

  useEffect(() => {
    clearHideTimer();
    setPlaying(false);
    setControlsVisible(true);
    setCurrentTime(0);
    setDuration(0);
    setScrubbing(false);
  }, [src, clearHideTimer]);

  useEffect(() => () => clearHideTimer(), [clearHideTimer]);

  useEffect(() => {
    const onFullscreenChange = () => {
      setIsFullscreen(Boolean(document.fullscreenElement && document.fullscreenElement === stageRef.current));
    };
    document.addEventListener('fullscreenchange', onFullscreenChange);
    return () => document.removeEventListener('fullscreenchange', onFullscreenChange);
  }, []);

  const togglePlay = useCallback(() => {
    const el = videoRef.current;
    if (!el) return;
    if (el.paused || el.ended) {
      const p = el.play?.();
      if (p && typeof p.catch === 'function') {
        p.catch(() => undefined);
      }
    } else {
      el.pause?.();
    }
  }, []);

  const toggleMute = useCallback(() => {
    const el = videoRef.current;
    if (!el) return;
    const next = !el.muted;
    el.muted = next;
    setMuted(next);
  }, []);

  const toggleFullscreen = useCallback(() => {
    const stage = stageRef.current;
    if (!stage) return;
    try {
      if (document.fullscreenElement) {
        const p = document.exitFullscreen?.();
        if (p && typeof p.catch === 'function') p.catch(() => undefined);
      } else if (typeof stage.requestFullscreen === 'function') {
        const p = stage.requestFullscreen();
        if (p && typeof p.catch === 'function') p.catch(() => undefined);
      }
    } catch {
      // Fullscreen API unavailable in this webview/test environment.
    }
  }, []);

  const handleSurfaceClick = useCallback(() => {
    setControlsVisible((prev) => {
      const next = !prev;
      if (!next) {
        clearHideTimer();
        suppressMoveUntilRef.current = Date.now() + CLICK_HIDE_MOVE_SUPPRESS_MS;
      } else if (playing && !scrubbing) {
        scheduleHide(AUTO_HIDE_DELAY_MS);
      }
      return next;
    });
  }, [clearHideTimer, playing, scheduleHide, scrubbing]);

  const handleMouseMove = useCallback(() => {
    if (Date.now() < suppressMoveUntilRef.current) return;
    setControlsVisible(true);
    if (playing && !scrubbing) {
      scheduleHide(AUTO_HIDE_DELAY_MS);
    }
  }, [playing, scheduleHide, scrubbing]);

  const handleMouseEnter = useCallback(() => {
    if (Date.now() < suppressMoveUntilRef.current) return;
    setControlsVisible(true);
    if (playing && !scrubbing) {
      scheduleHide(AUTO_HIDE_DELAY_MS);
    } else {
      clearHideTimer();
    }
  }, [clearHideTimer, playing, scheduleHide, scrubbing]);

  const handleMouseLeave = useCallback(() => {
    if (playing && !scrubbing) {
      scheduleHide(LEAVE_HIDE_DELAY_MS);
    }
  }, [playing, scheduleHide, scrubbing]);

  const handleKeyDown = useCallback(
    (e: React.KeyboardEvent<HTMLDivElement>) => {
      const el = videoRef.current;
      if (!el) return;
      if (e.key === ' ' || e.key === 'k' || e.key === 'K') {
        e.preventDefault();
        togglePlay();
      } else if (e.key === 'ArrowLeft') {
        e.preventDefault();
        el.currentTime = Math.max(0, (el.currentTime || 0) - 5);
        setCurrentTime(el.currentTime || 0);
      } else if (e.key === 'ArrowRight') {
        e.preventDefault();
        const maxDur = Number.isFinite(el.duration) && el.duration > 0 ? el.duration : Infinity;
        el.currentTime = Math.min(maxDur, (el.currentTime || 0) + 5);
        setCurrentTime(el.currentTime || 0);
      } else if (e.key === 'm' || e.key === 'M') {
        e.preventDefault();
        toggleMute();
      } else if (e.key === 'f' || e.key === 'F') {
        e.preventDefault();
        toggleFullscreen();
      }
    },
    [toggleFullscreen, toggleMute, togglePlay],
  );

  const safeDuration = Number.isFinite(duration) && duration > 0 ? duration : 0;
  const pct = safeDuration > 0 ? Math.max(0, Math.min(100, (currentTime / safeDuration) * 100)) : 0;

  return (
    <div
      ref={stageRef}
      className="mx-video-stage"
      tabIndex={0}
      data-controls-visible={controlsVisible ? 'true' : 'false'}
      onClick={handleSurfaceClick}
      onMouseMove={handleMouseMove}
      onMouseEnter={handleMouseEnter}
      onMouseLeave={handleMouseLeave}
      onKeyDown={handleKeyDown}
    >
      <video
        ref={videoRef}
        className="mx-video-player"
        playsInline
        preload="metadata"
        src={src}
        onError={onError}
        onDoubleClick={(e) => {
          e.stopPropagation();
          toggleFullscreen();
        }}
        onPlay={() => {
          setPlaying(true);
          if (controlsVisible && !scrubbing) {
            scheduleHide(AUTO_HIDE_DELAY_MS);
          }
        }}
        onPause={() => {
          setPlaying(false);
          clearHideTimer();
          setControlsVisible(true);
        }}
        onEnded={() => {
          setPlaying(false);
          clearHideTimer();
          setControlsVisible(true);
        }}
        onLoadedMetadata={(e) => {
          const d = e.currentTarget.duration;
          setDuration(Number.isFinite(d) && d > 0 ? d : 0);
          setMuted(Boolean(e.currentTarget.muted));
        }}
        onDurationChange={(e) => {
          const d = e.currentTarget.duration;
          setDuration(Number.isFinite(d) && d > 0 ? d : 0);
        }}
        onTimeUpdate={(e) => {
          if (!scrubbing) {
            setCurrentTime(e.currentTarget.currentTime || 0);
          }
        }}
        onVolumeChange={(e) => {
          setMuted(Boolean(e.currentTarget.muted));
        }}
      />
      <div
        className="mx-video-controls"
        onClick={(e) => e.stopPropagation()}
        onDoubleClick={(e) => e.stopPropagation()}
      >
        <button
          type="button"
          className="mx-video-ctrl-btn"
          aria-label={playing ? 'Pause' : 'Play'}
          onClick={togglePlay}
        >
          {playing ? <Pause size={14} aria-hidden="true" /> : <Play size={14} aria-hidden="true" />}
        </button>
        <span className="mx-video-time tabular">
          {formatVideoTime(currentTime)} / {formatVideoTime(safeDuration)}
        </span>
        <input
          type="range"
          className="mx-video-scrubber"
          aria-label="Seek video"
          min={0}
          max={safeDuration > 0 ? safeDuration : 100}
          step={0.1}
          value={safeDuration > 0 ? Math.min(currentTime, safeDuration) : 0}
          disabled={safeDuration <= 0}
          style={{ ['--mx-video-pct' as string]: `${pct}%` }}
          onPointerDown={() => {
            setScrubbing(true);
            clearHideTimer();
            setControlsVisible(true);
          }}
          onPointerUp={() => {
            setScrubbing(false);
            if (playing) scheduleHide(AUTO_HIDE_DELAY_MS);
          }}
          onBlur={() => {
            setScrubbing(false);
            if (playing) scheduleHide(AUTO_HIDE_DELAY_MS);
          }}
          onChange={(e) => {
            const next = Number.parseFloat(e.currentTarget.value);
            if (!Number.isFinite(next)) return;
            setCurrentTime(next);
            const el = videoRef.current;
            if (el) el.currentTime = next;
          }}
        />
        <button
          type="button"
          className="mx-video-ctrl-btn"
          aria-label={muted ? 'Unmute' : 'Mute'}
          onClick={toggleMute}
        >
          {muted ? <VolumeX size={14} aria-hidden="true" /> : <Volume2 size={14} aria-hidden="true" />}
        </button>
        <button
          type="button"
          className="mx-video-ctrl-btn"
          aria-label={isFullscreen ? 'Exit fullscreen' : 'Fullscreen'}
          onClick={toggleFullscreen}
        >
          {isFullscreen ? <Minimize2 size={14} aria-hidden="true" /> : <Maximize2 size={14} aria-hidden="true" />}
        </button>
      </div>
    </div>
  );
}
