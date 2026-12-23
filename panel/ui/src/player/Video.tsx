import { forwardRef, useEffect, useImperativeHandle, useRef, useState } from 'react';
import type Hls from 'hls.js';
import { Check, Info, Languages, Loader2, Maximize, Minimize, Pause, PictureInPicture2, Play, RotateCcw, Volume2, VolumeX } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { trackBitrate } from '../lib/hlsRate';
import { cn } from '../components/ui';
import type { PlayTrack, PlayTracks } from './api';

export interface Source { url: string; live: boolean; title: string; subtitle?: string; startAt?: number }
export interface VideoHandle { toggleFullscreen(): void; toggleMute(): void; togglePlay(): void; seek(delta: number): void; toggleStats(): void }

const fmtTime = (s: number) => {
  if (!isFinite(s)) return '';
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = Math.floor(s % 60);
  return `${h ? `${h}:` : ''}${String(m).padStart(h ? 2 : 1, '0')}:${String(sec).padStart(2, '0')}`;
};

const withQ = (u: string, q: string) => `${u}${u.includes('?') ? '&' : '?'}${q}`;
const isSafari = /^((?!chrome|android|crios|fxios).)*safari/i.test(navigator.userAgent);

/** The browser decodes this audio codec itself. */
function audioPlayable(codec: string, v: HTMLVideoElement) {
  switch (codec) {
    case 'aac': case 'mp3': case 'opus': case 'vorbis': case 'flac': return true;
    case 'ac3': return !!v.canPlayType('audio/mp4; codecs="ac-3"');
    case 'eac3': return !!v.canPlayType('audio/mp4; codecs="ec-3"');
    default: return false;
  }
}

// ISO 639-2/B codes Intl does not know.
const BIBLIO: Record<string, string> = { ger: 'de', fre: 'fr', dut: 'nl', chi: 'zh', cze: 'cs', gre: 'el', per: 'fa', rum: 'ro', slo: 'sk', alb: 'sq', arm: 'hy', baq: 'eu', bur: 'my', geo: 'ka', ice: 'is', mac: 'mk', mao: 'mi', may: 'ms', tib: 'bo', wel: 'cy' };
const channelsLabel = (n?: number) => (!n ? '' : n === 1 ? 'Mono' : n === 2 ? 'Stereo' : n === 6 ? '5.1' : n === 8 ? '7.1' : `${n} ch`);

interface Cue { start: number; end: number; text: string }

/** Parses WebVTT into cues (styling dropped; positions are the player's). */
function parseVTT(text: string): Cue[] {
  const time = (s: string) => {
    const p = s.trim().split(':').map(Number);
    return p.length === 3 ? p[0] * 3600 + p[1] * 60 + p[2] : p[0] * 60 + p[1];
  };
  const out: Cue[] = [];
  for (const block of text.replace(/\r/g, '').split(/\n\n+/)) {
    const lines = block.split('\n');
    const i = lines.findIndex((l) => l.includes('-->'));
    if (i < 0) continue;
    const [a, b] = lines[i].split('-->');
    const start = time(a), end = time(b.trim().split(/\s+/)[0]);
    const body = lines.slice(i + 1).join('\n').replace(/<[^>]+>/g, '').replace(/\{\\[^}]*\}/g, '').trim();
    if (body && isFinite(start) && isFinite(end)) out.push({ start, end, text: body });
  }
  return out;
}

type Prefs = { audio?: string; sub?: string };
const PREFS = 'iptvos.player.langs';
const readPrefs = (): Prefs => { try { return JSON.parse(localStorage.getItem(PREFS) ?? '{}'); } catch { return {}; } };
const savePrefs = (p: Prefs) => { try { localStorage.setItem(PREFS, JSON.stringify({ ...readPrefs(), ...p })); } catch { /* ignore */ } };

/**
 * Plays live channels (HLS via hls.js, reconnecting on network errors) and
 * VOD files: directly with the native decoder, or – for another audio track,
 * audio the browser cannot decode (AC3, DTS …) or MKV on Safari – remuxed by
 * the file's server (video copied, audio AAC; see node/webplay.go). Embedded
 * text subtitles are drawn over the picture. Reports the position for resume.
 *
 * tracks: the file's languages (undefined = still loading, null = unknown).
 */
export const Video = forwardRef<VideoHandle, { src: Source | null; tracks?: PlayTracks | null; onTime?: (pos: number, dur: number) => void; onEnded?: () => void; className?: string }>(
  function Video({ src, tracks, onTime, onEnded, className }, ref) {
    const { t, languageName } = useI18n();
    const box = useRef<HTMLDivElement>(null);
    const video = useRef<HTMLVideoElement>(null);
    const hls = useRef<Hls | null>(null);
    const [state, setState] = useState<'idle' | 'loading' | 'playing' | 'error'>('idle');
    const [error, setError] = useState('');
    const [attempt, setAttempt] = useState(0);
    const [muted, setMuted] = useState(() => { try { return localStorage.getItem('iptvos.player.muted') === '1'; } catch { return false; } });
    const [full, setFull] = useState(false);
    const [stats, setStats] = useState(false);
    const [info, setInfo] = useState({ res: '', kbps: 0, speed: 0, buffer: 0, dropped: 0 });
    const rate = useRef<() => number>(() => 0);
    const [ui, setUi] = useState(true);
    const hideTimer = useRef<number>(0);
    // VOD: chosen audio track, remuxed or direct, and where a remux starts in the file.
    const cur = useRef({ audio: -1, remux: false, offset: 0 });
    const [mode, setMode] = useState(cur.current);
    const loadSeq = useRef(0);
    const [clock, setClock] = useState(0);
    const [paused, setPaused] = useState(false);
    const [drag, setDrag] = useState<number | null>(null);
    const [menu, setMenu] = useState(false);
    const [sub, setSub] = useState(-1);
    const [cues, setCues] = useState<Cue[] | null>([]); // null = loading
    const [subErr, setSubErr] = useState(false);

    const now = () => cur.current.offset + (video.current?.currentTime ?? 0);
    const total = () => tracks?.duration || video.current?.duration || 0;
    const defaultAudio = () => Math.max(0, tracks?.audio.findIndex((a) => a.default) ?? 0);
    const needsRemux = (ai: number) => {
      const v = video.current;
      const a = tracks?.audio[ai];
      if (!v || !a) return false;
      return ai !== defaultAudio() || !audioPlayable(a.codec, v) || (tracks?.container === 'mkv' && isSafari);
    };

    /** Starts a VOD file with audio track ai at position at (seconds). */
    const loadVod = async (ai: number, at: number) => {
      const v = video.current;
      if (!v || !src || src.live) return;
      const seq = ++loadSeq.current;
      setState('loading');
      const remux = ai >= 0 && needsRemux(ai);
      let url = src.url, offset = 0;
      if (remux) {
        if (at > 1) { // the remux starts at a keyframe: ask which, so the clock stays exact
          try { offset = (await (await fetch(withQ(src.url, `kf=${at.toFixed(3)}`))).json()).t ?? at; } catch { offset = at; }
        }
        if (seq !== loadSeq.current) return;
        url = withQ(src.url, `audio=${ai}&t=${offset.toFixed(3)}`);
      }
      cur.current = { audio: ai, remux, offset };
      setMode(cur.current);
      setClock(at);
      v.src = url;
      if (!remux && at > 0) v.addEventListener('loadedmetadata', () => { v.currentTime = at; }, { once: true });
      v.play().catch(() => { /* autoplay blocked: user presses play */ });
    };
    const seekTo = (pos: number) => {
      const v = video.current;
      if (!v || !src || src.live) return;
      pos = Math.max(0, Math.min(pos, (total() || Infinity) - 1));
      if (cur.current.remux) loadVod(cur.current.audio, pos);
      else v.currentTime = pos;
    };

    useImperativeHandle(ref, () => ({
      toggleFullscreen: () => (document.fullscreenElement ? document.exitFullscreen() : box.current?.requestFullscreen()),
      toggleMute: () => setMuted((m) => !m),
      togglePlay: () => { const v = video.current; if (v) (v.paused ? v.play() : v.pause()); },
      seek: (d) => seekTo(now() + d),
      toggleStats: () => setStats((s) => !s),
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }), [src?.live, src?.url, tracks]);

    useEffect(() => { try { localStorage.setItem('iptvos.player.muted', muted ? '1' : '0'); } catch { /* ignore */ } }, [muted]);
    useEffect(() => {
      const on = () => setFull(!!document.fullscreenElement);
      document.addEventListener('fullscreenchange', on);
      return () => document.removeEventListener('fullscreenchange', on);
    }, []);

    const tracksReady = !src || src.live || tracks !== undefined;
    useEffect(() => {
      const v = video.current;
      if (!v || !src) { setState('idle'); return; }
      if (!tracksReady) { setState('loading'); return; } // languages first: the start may need a remux
      let cancelled = false;
      let retries = 0;
      setState('loading');
      setError('');
      const start = async () => {
        hls.current?.destroy();
        hls.current = null;
        v.removeAttribute('src');
        if (src.live) {
          const { default: HlsCtor } = await import('hls.js');
          if (cancelled) return;
          if (HlsCtor.isSupported()) {
            const h = new HlsCtor({ lowLatencyMode: true, manifestLoadingTimeOut: 30000, manifestLoadingMaxRetry: 3, backBufferLength: 30 });
            hls.current = h;
            rate.current = trackBitrate(h, HlsCtor);
            h.on(HlsCtor.Events.ERROR, (_, d) => {
              if (!d.fatal) return;
              if (d.type === HlsCtor.ErrorTypes.MEDIA_ERROR) { h.recoverMediaError(); return; }
              // Network trouble: reconnect a few times with back-off before giving up.
              if (retries < 4 && d.response?.code !== 403 && d.response?.code !== 401) {
                retries++;
                setState('loading');
                setTimeout(() => !cancelled && start(), 1500 * retries);
                return;
              }
              setState('error');
              setError(d.response?.code === 403 || d.response?.code === 401 ? t('ui.err_forbidden') : `${d.details}${d.response?.code ? ` (HTTP ${d.response.code})` : ''}`);
            });
            h.loadSource(src.url);
            h.attachMedia(v);
          } else {
            v.src = src.url; // Safari / iOS native HLS
          }
        } else {
          // Preferred languages of this browser, else the file's default.
          const p = readPrefs();
          const list = tracks?.audio ?? [];
          const pa = p.audio ? list.findIndex((a) => a.lang === p.audio) : -1;
          const ai = list.length ? (pa >= 0 ? pa : defaultAudio()) : -1;
          const ps = p.sub ? (tracks?.subs ?? []).find((x) => x.text && x.lang === p.sub) : undefined;
          setSub(ps ? ps.index : -1);
          await loadVod(ai, attempt ? now() : src.startAt ?? 0);
          return;
        }
        v.play().catch(() => { /* autoplay blocked: user presses play */ });
      };
      start();
      return () => {
        cancelled = true;
        hls.current?.destroy();
        hls.current = null;
        if (!src.live) { loadSeq.current++; v.removeAttribute('src'); v.load(); } // ends a remux on the server
      };
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [src?.url, attempt, tracksReady]);

    // Subtitles: the chosen track as WebVTT from the file's server.
    useEffect(() => {
      setSubErr(false);
      if (!src || src.live || sub < 0) { setCues([]); return; }
      let off = false;
      setCues(null);
      fetch(withQ(src.url, `sub=${sub}`))
        .then((r) => (r.ok ? r.text() : Promise.reject(new Error(String(r.status)))))
        .then((text) => { if (!off) setCues(parseVTT(text)); })
        .catch(() => { if (!off) { setCues([]); setSubErr(true); } });
      return () => { off = true; };
    }, [src?.url, src?.live, sub]);
    const cueText = (cues ?? []).filter((c) => c.start <= clock && clock < c.end).map((c) => c.text).join('\n');

    const chooseAudio = (a: PlayTrack) => {
      savePrefs({ audio: a.lang });
      setMenu(false);
      if (a.index !== cur.current.audio) loadVod(a.index, now());
    };
    const chooseSub = (s: PlayTrack | null) => {
      savePrefs({ sub: s?.lang ?? '' });
      setMenu(false);
      setSub(s ? s.index : -1);
    };
    const trackName = (tr: PlayTrack) => {
      const code = BIBLIO[tr.lang] ?? tr.lang;
      return code && code !== 'und' ? languageName(code) : t('ui.track_n', { n: tr.index + 1 });
    };

    // Stats + resume position.
    useEffect(() => {
      const id = setInterval(() => {
        const v = video.current;
        if (!v || !src) return;
        const q = v.getVideoPlaybackQuality?.();
        setInfo({
          res: v.videoWidth ? `${v.videoWidth}×${v.videoHeight}` : '',
          kbps: hls.current ? rate.current() : 0,
          speed: hls.current ? Math.round(hls.current.bandwidthEstimate / 1000) : 0,
          buffer: v.buffered.length ? Math.max(0, v.buffered.end(v.buffered.length - 1) - v.currentTime) : 0,
          dropped: q?.droppedVideoFrames ?? 0,
        });
        if (!src.live && !v.paused && onTime) onTime(now(), total());
      }, 2000);
      return () => clearInterval(id);
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [src, onTime, tracks]);

    const wake = () => {
      setUi(true);
      clearTimeout(hideTimer.current);
      hideTimer.current = window.setTimeout(() => setUi(false), 3000);
    };

    return (
      <div ref={box} onMouseMove={wake} onTouchStart={wake}
        className={cn('group relative overflow-hidden bg-black', full ? 'h-screen w-screen' : 'aspect-video w-full', !ui && state === 'playing' && 'cursor-none', className)}>
        <video ref={video} className="size-full" muted={muted} playsInline controls={!!src && !src.live && !mode.remux}
          onPlaying={() => setState('playing')}
          onTimeUpdate={(e) => setClock(cur.current.offset + e.currentTarget.currentTime)}
          onPlay={() => setPaused(false)} onPause={() => setPaused(true)}
          onWaiting={() => setState((s) => (s === 'playing' ? 'loading' : s))}
          onEnded={onEnded}
          onError={() => { if (!src?.live && src) { setState('error'); setError(t('ui.err_format')); } }}
          onDoubleClick={() => (document.fullscreenElement ? document.exitFullscreen() : box.current?.requestFullscreen())} />

        {!src && (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 p-6 text-center text-white/60">
            <span className="text-sm">{t('ui.select_stream')}</span>
            <span className="text-xs text-white/40">{t('ui.shortcuts_hint')}</span>
          </div>
        )}
        {src && state === 'loading' && (
          <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-3 text-sm text-white/80">
            <Loader2 className="size-9 animate-spin" />{t('ui.starting_stream')}
          </div>
        )}
        {src && state === 'error' && (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-3 bg-black/70 p-6 text-center text-white">
            <span className="font-medium">{t('ui.playback_failed')}</span>
            <code className="max-w-md text-xs text-white/60">{error}</code>
            <button type="button" onClick={() => setAttempt((a) => a + 1)} className="flex items-center gap-1.5 rounded-md bg-white/15 px-3 py-1.5 text-sm hover:bg-white/25"><RotateCcw className="size-4" />{t('ui.retry')}</button>
          </div>
        )}

        {/* Title + controls bar (live has no native controls). */}
        {src && (
          <div className={cn('pointer-events-none absolute inset-x-0 top-0 bg-gradient-to-b from-black/70 to-transparent p-4 transition-opacity', ui || state !== 'playing' ? 'opacity-100' : 'opacity-0')}>
            <div className="flex items-start gap-3">
              <div className="min-w-0 flex-1 text-white">
                <div className="truncate text-base font-semibold drop-shadow">{src.title}</div>
                {src.subtitle && <div className="truncate text-xs text-white/70">{src.subtitle}</div>}
              </div>
              <div className="pointer-events-auto flex gap-1">
                {src.live && <span className="rounded bg-red-600 px-1.5 py-0.5 text-[11px] font-bold tracking-wide text-white">LIVE</span>}
                {!src.live && tracks && (tracks.audio.length > 1 || tracks.subs.length > 0) && <CtlButton label={t('ui.languages')} onClick={() => setMenu((m) => !m)}><Languages /></CtlButton>}
                <CtlButton label={t('ui.stats')} onClick={() => setStats((s) => !s)}><Info /></CtlButton>
                {src.live && <CtlButton label={muted ? t('ui.unmute') : t('ui.mute')} onClick={() => setMuted((m) => !m)}>{muted ? <VolumeX /> : <Volume2 />}</CtlButton>}
                {'pictureInPictureEnabled' in document && <CtlButton label="PiP" onClick={() => video.current?.requestPictureInPicture?.().catch(() => {})}><PictureInPicture2 /></CtlButton>}
                <CtlButton label={t('ui.fullscreen')} onClick={() => (document.fullscreenElement ? document.exitFullscreen() : box.current?.requestFullscreen())}>{full ? <Minimize /> : <Maximize />}</CtlButton>
              </div>
            </div>
          </div>
        )}
        {src && menu && tracks && (
          <div className="absolute right-3 top-14 z-10 max-h-[70%] w-64 overflow-y-auto rounded-lg bg-black/85 p-2 text-sm text-white shadow-pop">
            {tracks.audio.length > 0 && <>
              <div className="px-2 pb-1 pt-1 text-[11px] font-semibold uppercase tracking-wide text-white/50">{t('ui.audio')}</div>
              {tracks.audio.map((a) => (
                <MenuRow key={a.index} on={mode.audio === a.index} onClick={() => chooseAudio(a)}
                  label={trackName(a)} hint={[a.codec.toUpperCase(), channelsLabel(a.channels)].filter(Boolean).join(' ')} />
              ))}
            </>}
            <div className="px-2 pb-1 pt-2 text-[11px] font-semibold uppercase tracking-wide text-white/50">{t('ui.subtitles')}</div>
            <MenuRow on={sub < 0} onClick={() => chooseSub(null)} label={t('ui.subs_off')} />
            {tracks.subs.map((x) => (
              <MenuRow key={x.index} on={sub === x.index} disabled={!x.text} onClick={() => chooseSub(x)}
                label={trackName(x) + (x.forced ? ` (${t('ui.forced')})` : '')} hint={x.text ? x.codec.toUpperCase() : t('ui.sub_picture')} />
            ))}
          </div>
        )}
        {src && !src.live && (cueText || cues === null || subErr) && (
          <div className={cn('pointer-events-none absolute inset-x-0 flex justify-center px-6 text-center transition-[bottom]', mode.remux || ui ? 'bottom-16' : 'bottom-8')}>
            {cueText
              ? <span className="whitespace-pre-line rounded bg-black/70 px-2 py-0.5 text-lg leading-snug text-white [text-shadow:0_1px_2px_black] sm:text-2xl">{cueText}</span>
              : <span className="rounded bg-black/60 px-2 py-0.5 text-xs text-white/70">{subErr ? t('ui.subs_failed') : t('ui.subs_loading')}</span>}
          </div>
        )}
        {src && !src.live && mode.remux && (
          <div className={cn('absolute inset-x-0 bottom-0 flex items-center gap-2 bg-gradient-to-t from-black/70 to-transparent px-3 pb-2 pt-8 text-white transition-opacity', ui || state !== 'playing' ? 'opacity-100' : 'opacity-0')}>
            <CtlButton label={paused ? t('ui.play') : t('ui.pause')} onClick={() => { const v = video.current; if (v) (v.paused ? v.play() : v.pause()); }}>{paused ? <Play /> : <Pause />}</CtlButton>
            <span className="w-14 text-right font-mono text-xs tabular-nums">{fmtTime(drag ?? clock)}</span>
            <input type="range" min={0} max={Math.max(1, Math.floor(total()))} step={1} value={Math.floor(drag ?? clock)} aria-label={t('ui.position')}
              onChange={(e) => setDrag(Number(e.target.value))}
              onPointerUp={() => { if (drag !== null) { seekTo(drag); setDrag(null); } }}
              onKeyUp={() => { if (drag !== null) { seekTo(drag); setDrag(null); } }}
              className="h-1 flex-1 cursor-pointer accent-white" />
            <span className="w-14 font-mono text-xs tabular-nums">{fmtTime(total())}</span>
            <CtlButton label={muted ? t('ui.unmute') : t('ui.mute')} onClick={() => setMuted((m) => !m)}>{muted ? <VolumeX /> : <Volume2 />}</CtlButton>
          </div>
        )}
        {src && stats && (
          <dl className="absolute bottom-14 left-3 grid grid-cols-[auto_auto] gap-x-3 rounded-md bg-black/75 px-3 py-2 font-mono text-[11px] text-white/90">
            <dt className="text-white/50">{t('ui.resolution')}</dt><dd>{info.res || '–'}</dd>
            {src.live && <><dt className="text-white/50">{t('ui.bitrate')}</dt><dd>{info.kbps ? `${(info.kbps / 1000).toFixed(1)} Mbit/s` : '–'}</dd>
            <dt className="text-white/50">{t('ui.connection_speed')}</dt><dd>{info.speed ? `${(info.speed / 1000).toFixed(0)} Mbit/s` : '–'}</dd></>}
            <dt className="text-white/50">{t('ui.buffer')}</dt><dd>{info.buffer.toFixed(1)} s</dd>
            <dt className="text-white/50">{t('ui.dropped')}</dt><dd>{info.dropped}</dd>
            {!src.live && video.current && <><dt className="text-white/50">{t('ui.position')}</dt><dd>{fmtTime(now())} / {fmtTime(total())}</dd></>}
            {!src.live && mode.remux && <><dt className="text-white/50">{t('ui.audio')}</dt><dd>AAC ({t('ui.remuxed')})</dd></>}
          </dl>
        )}
      </div>
    );
  },
);

function MenuRow({ on, label, hint, disabled, onClick }: { on: boolean; label: string; hint?: string; disabled?: boolean; onClick: () => void }) {
  return (
    <button type="button" disabled={disabled} onClick={onClick}
      className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-white/15 disabled:cursor-not-allowed disabled:opacity-40 disabled:hover:bg-transparent">
      <Check className={cn('size-4 shrink-0', on ? 'opacity-100' : 'opacity-0')} />
      <span className="min-w-0 flex-1 truncate">{label}</span>
      {hint && <span className="shrink-0 text-[11px] text-white/50">{hint}</span>}
    </button>
  );
}

function CtlButton({ label, onClick, children }: { label: string; onClick: () => void; children: React.ReactNode }) {
  return (
    <button type="button" aria-label={label} title={label} onClick={onClick}
      className="flex size-8 items-center justify-center rounded-md bg-black/40 text-white hover:bg-white/20 [&_svg]:size-4">{children}</button>
  );
}
