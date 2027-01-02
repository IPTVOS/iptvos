import { forwardRef, useEffect, useImperativeHandle, useRef, useState, type ReactNode } from 'react';
import { fixed, formatLocale } from '../lib/format';
import type Hls from 'hls.js';
import { Check, Info, Languages, Loader2, Maximize, Minimize, PictureInPicture2, Play, RotateCcw, Settings2, Volume2, VolumeX } from 'lucide-react';
import { toggleFullscreen } from '../lib/fullscreen';
import { useI18n } from '../lib/i18n';
import { choose, heightsOf, keepEstimate, startEstimate } from '../lib/hlsLevels';
import { trackBitrate } from '../lib/hlsRate';
import { cn } from '../components/ui';
import type { PlayTracks } from './api';
import { Retries } from './retries';
import { useExtTracks } from './extSubs';
import { SPEEDS, stepSpeed } from './titles';
import { carryPosition, choiceLabel, langCode, languageChoices, shortLang, type LangChoice, type Version } from './versions';

/** hls: the film's HLS address, when url is a plain file (used when tracks.hls says there is one). */
export interface Source { url: string; hls?: string; live: boolean; title: string; subtitle?: string; startAt?: number; /** startAt was kept in another version of the film, or may have been: the length of that one in seconds (0 = not known) */ startOf?: number; /** another number: asked for again, the same film plays on or from startAt 0 */ play?: number; /** poster or logo, for the lock screen */ image?: string; /** a radio station: its logo stands where the picture would be */ radio?: boolean }
export interface VideoHandle { toggleFullscreen(): void; toggleMute(): void; togglePlay(): void; seek(delta: number): void; toggleStats(): void; speed(dir: 1 | -1): void; /** where the film is, in seconds */ position(): number; /** how long it is, 0 = not known */ length(): number }

const fmtTime = (s: number) => {
  if (!isFinite(s)) return '';
  const h = Math.floor(s / 3600), m = Math.floor((s % 3600) / 60), sec = Math.floor(s % 60);
  return `${h ? `${h}:` : ''}${String(m).padStart(h ? 2 : 1, '0')}:${String(sec).padStart(2, '0')}`;
};

// The languages the viewer chose last, in this browser: audio also decides which version of a title opens first.
type Prefs = { audio?: string; sub?: string };
const PREFS = 'iptvos.player.langs';
export const readPrefs = (): Prefs => { try { return JSON.parse(localStorage.getItem(PREFS) ?? '{}'); } catch { return {}; } };
// The speed of films and catch-up lasts for the browser tab.
const SPEED = 'iptvos.player.speed';
const readSpeed = () => { try { const n = Number(sessionStorage.getItem(SPEED)); return SPEEDS.includes(n) ? n : 1; } catch { return 1; } };
const saveSpeed = (n: number) => { try { sessionStorage.setItem(SPEED, String(n)); } catch { /* ignore */ } };
export const savePrefs = (p: Prefs) => { try { localStorage.setItem(PREFS, JSON.stringify({ ...readPrefs(), ...p })); } catch { /* ignore */ } };

/** An audio or subtitle track the film's HLS offers (index: hls.js's). */
interface Track { index: number; name: string; lang: string }
const isHLS = (u: string) => /\.m3u8($|\?)/i.test(u);

/** What the panel answered a refused request with: its own short text for the viewer (which rule of the line
 *  refused him), when the browser lets the page read it. */
function panelRefusal(xhr: unknown): string {
  try {
    const body = (xhr as { responseText?: unknown } | null)?.responseText;
    return typeof body === 'string' && body.length < 300 && !/[<#{]/.test(body) ? body.trim() : '';
  } catch { return ''; } // not a text answer
}

/**
 * Plays live channels (HLS via hls.js, reconnecting on network errors) and
 * films: as the file with the browser's own decoder, or as HLS when the
 * film is HLS at its source or its stream server made one (tracks.hls). Its
 * HLS brings the audio tracks and subtitles to choose from; a plain file
 * plays with the track the browser takes. Reports the position for resume.
 *
 * overlay: drawn over the picture, in fullscreen too. onNext, onPrev: the next
 * and previous keys of a keyboard, headset or lock screen.
 *
 * tracks: what the file has (undefined = still loading, null = unknown).
 *
 * versions: the title in its languages, the one that plays marked current. They
 * stand in the language list beside the file's own audio tracks; onVersion is
 * asked for one of them (with the language chosen) and gives another src.
 * onFailed: what was asked for does not play.
 */
export const Video = forwardRef<VideoHandle, { src: Source | null; tracks?: PlayTracks | null; versions?: Version[]; onVersion?: (id: number, lang: string) => void; onFailed?: () => void; onTime?: (pos: number, dur: number) => void; onEnded?: () => void; onPlaying?: () => void; onNext?: () => void; onPrev?: () => void; overlay?: ReactNode; className?: string }>(
  function Video({ src, tracks, versions, onVersion, onFailed, onTime, onEnded, onPlaying, onNext, onPrev, overlay, className }, ref) {
    const { t, languageName } = useI18n();
    const box = useRef<HTMLDivElement>(null);
    const video = useRef<HTMLVideoElement>(null);
    const hls = useRef<Hls | null>(null);
    const live = useRef<{ at(pos: number): void; failed(): void } | null>(null);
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
    const at = useRef({ url: '', pos: 0 }); // where the film is (a retry goes on there)
    const [menu, setMenu] = useState<'tracks' | 'speed' | 'quality' | null>(null);
    const [speed, setSpeed] = useState(readSpeed);
    const [sub, setSub] = useState(-1);
    const [audio, setAudio] = useState(-1);
    const [lists, setLists] = useState<{ audio: Track[]; subs: Track[] }>({ audio: [], subs: [] });

    const [heights, setHeights] = useState<number[]>([]); // a live channel's qualities, if it has several
    const [height, setHeight] = useState(0); // the one chosen, 0 = automatic; it stays for the next channel
    const wanted = useRef(0);
    wanted.current = height;

    const [held, setHeld] = useState(false); // paused, or the browser wants a click before it plays
    const lost = useRef(false); // the error was the connection: worth another try when it is back

    const now = () => video.current?.currentTime ?? 0;
    const total = () => tracks?.duration || video.current?.duration || 0;
    const seekTo = (pos: number) => {
      const v = video.current;
      if (v && src && !src.live) v.currentTime = Math.max(0, Math.min(pos, (total() || Infinity) - 1));
    };

    const begin = (v: HTMLVideoElement) => { v.play().catch((e: unknown) => { if ((e as DOMException)?.name === 'NotAllowedError') setHeld(true); }); };
    /** Plays on after a pause; a live channel at what is on air now. */
    const goOn = () => {
      const v = video.current;
      if (!v) return;
      if (src?.live) {
        const edge = hls.current ? hls.current.liveSyncPosition : v.seekable.length ? v.seekable.end(v.seekable.length - 1) - 6 : null;
        if (edge != null && isFinite(edge) && edge > v.currentTime + 1) v.currentTime = edge;
      }
      begin(v);
    };
    const control = useRef({ goOn });
    control.current = { goOn };

    const chooseSpeed = (n: number) => { setSpeed(n); saveSpeed(n); };
    // A new source sets the speed back to the default one, so both are set. Live plays as it comes.
    const applySpeed = () => { const v = video.current; if (v) v.defaultPlaybackRate = v.playbackRate = !src || src.live ? 1 : speed; };
    useEffect(applySpeed, [speed, src?.url, src?.live]); // eslint-disable-line react-hooks/exhaustive-deps
    useEffect(() => setMenu(null), [src?.url]);

    useImperativeHandle(ref, () => ({
      toggleFullscreen: () => toggleFullscreen(box.current, video.current),
      toggleMute: () => setMuted((m) => !m),
      togglePlay: () => { const v = video.current; if (v) { if (v.paused) goOn(); else v.pause(); } },
      seek: (d) => seekTo(now() + d),
      toggleStats: () => setStats((s) => !s),
      speed: (dir) => { if (src && !src.live) { chooseSpeed(stepSpeed(speed, dir)); wake(); } },
      position: () => now() || at.current.pos,
      length: () => { const d = total(); return isFinite(d) ? d : 0; },
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }), [src?.live, src?.url, tracks, speed]);

    // What plays, for the lock screen, media keys and headsets.
    const skip = useRef({ onNext, onPrev, seekTo });
    skip.current = { onNext, onPrev, seekTo };
    const canNext = !!onNext, canPrev = !!onPrev;
    useEffect(() => {
      const ms = navigator.mediaSession;
      if (!ms || !src || typeof MediaMetadata === 'undefined') return;
      let artwork: MediaImage[] = [];
      try { if (src.image) artwork = [{ src: new URL(src.image, location.href).href }]; } catch { /* no picture */ }
      ms.metadata = new MediaMetadata({ title: src.title, artist: src.subtitle ?? '', artwork });
      const act: [MediaSessionAction, MediaSessionActionHandler | null][] = [
        ['play', () => control.current.goOn()],
        ['pause', () => video.current?.pause()],
        ['seekbackward', src.live ? null : (d) => skip.current.seekTo(now() - (d.seekOffset || 10))],
        ['seekforward', src.live ? null : (d) => skip.current.seekTo(now() + (d.seekOffset || 10))],
        ['seekto', src.live ? null : (d) => { if (d.seekTime != null) skip.current.seekTo(d.seekTime); }],
        ['nexttrack', canNext ? () => skip.current.onNext?.() : null],
        ['previoustrack', canPrev ? () => skip.current.onPrev?.() : null],
      ];
      const set = (a: MediaSessionAction, h: MediaSessionActionHandler | null) => { try { ms.setActionHandler(a, h); } catch { /* an action this browser does not know */ } };
      for (const [a, h] of act) set(a, h);
      return () => { for (const [a] of act) set(a, null); ms.metadata = null; try { ms.setPositionState?.(); } catch { /* ignore */ } };
    }, [src?.url, src?.title, src?.subtitle, src?.image, src?.live, canNext, canPrev]); // eslint-disable-line react-hooks/exhaustive-deps

    useEffect(() => { try { localStorage.setItem('iptvos.player.muted', muted ? '1' : '0'); } catch { /* ignore */ } }, [muted]);
    useEffect(() => {
      const on = () => setFull(!!document.fullscreenElement);
      document.addEventListener('fullscreenchange', on);
      return () => document.removeEventListener('fullscreenchange', on);
    }, []);

    // subtitles added to the title, for a film that plays without HLS of ours (also when the panel's API is at another origin)
    const ext = useExtTracks(tracks?.ext, !!src && !src.live && !isHLS(src.url) && !tracks?.hls);
    const tracksReady = !src || src.live || tracks !== undefined;
    useEffect(() => {
      const v = video.current;
      if (!v || !src) { setState('idle'); return; }
      if (!tracksReady) { setState('loading'); return; } // HLS or the file?
      let cancelled = false;
      const gone = new AbortController();
      const retries = new Retries();
      // Live: reconnect a few times with back-off before giving up.
      const reconnect = (message: string, refused = false, said = '') => {
        const wait = refused ? null : retries.reconnect();
        if (wait !== null) {
          setState('loading');
          setTimeout(() => !cancelled && start(), 1000 * wait);
          return;
        }
        lost.current = !refused;
        setState('error');
        setError(refused ? said || t('ui.err_forbidden') : message);
      };
      live.current = !src.live ? null : {
        at: (pos) => retries.at(pos),
        failed: () => reconnect(t('ui.err_format')), // the browser's own HLS
      };
      setState('loading');
      setError('');
      setHeld(false);
      lost.current = false;
      setSub(-1);
      setAudio(-1);
      setLists({ audio: [], subs: [] });
      setHeights([]);
      // a position from another version goes on where that is in this one (its length is known with its tracks, else with the file)
      const carried = src.startOf !== undefined && !src.live;
      if (at.current.url !== src.url) at.current = { url: src.url, pos: carried ? carryPosition(src.startAt ?? 0, src.startOf ?? 0, tracks?.duration ?? 0) : src.startAt ?? 0 };
      const hlsURL = src.live || isHLS(src.url) ? src.url : tracks?.hls ? src.hls : undefined;
      /** The browser's own player, from where the film was. */
      const playNative = (url: string) => {
        v.src = url;
        if (at.current.pos > 0) v.addEventListener('loadedmetadata', () => {
          if (carried && !tracks?.duration && isFinite(v.duration)) at.current.pos = carryPosition(at.current.pos, src.startOf ?? 0, v.duration);
          v.currentTime = at.current.pos;
        }, { once: true, signal: gone.signal });
        begin(v);
      };
      const start = async () => {
        hls.current?.destroy();
        hls.current = null;
        v.removeAttribute('src');
        if (!hlsURL) { playNative(src.url); return; }
        const { default: HlsCtor } = await import('hls.js');
        if (cancelled) return;
        if (!src.live) {
          if (!HlsCtor.isSupported()) { playNative(hlsURL); return; } // Safari on iOS: its own HLS, with its own track menu
          const h = new HlsCtor({ startPosition: at.current.pos, /* a running programme's catch-up too starts at its beginning */ backBufferLength: 30, manifestLoadingTimeOut: 30000 });
          hls.current = h;
          rate.current = trackBitrate(h, HlsCtor);
          const p = readPrefs();
          h.on(HlsCtor.Events.AUDIO_TRACKS_UPDATED, (_, d) => {
            setLists((l) => ({ ...l, audio: d.audioTracks.map((a, index) => ({ index, name: a.name, lang: a.lang ?? '' })) }));
            const want = p.audio ? d.audioTracks.findIndex((a) => shortLang(a.lang) === shortLang(p.audio)) : -1;
            if (want >= 0) h.audioTrack = want;
          });
          h.on(HlsCtor.Events.AUDIO_TRACK_SWITCHED, () => setAudio(h.audioTrack));
          h.on(HlsCtor.Events.SUBTITLE_TRACKS_UPDATED, (_, d) => {
            setLists((l) => ({ ...l, subs: d.subtitleTracks.map((x, index) => ({ index, name: x.name, lang: x.lang ?? '' })) }));
            const want = p.sub ? d.subtitleTracks.findIndex((x) => shortLang(x.lang) === shortLang(p.sub)) : -1;
            h.subtitleDisplay = want >= 0;
            h.subtitleTrack = want;
            setSub(want);
          });
          let recovered = 0;
          h.on(HlsCtor.Events.ERROR, (_, d) => {
            if (!d.fatal) return;
            if (d.type === HlsCtor.ErrorTypes.MEDIA_ERROR && recovered++ < 2) { h.recoverMediaError(); return; }
            h.destroy();
            hls.current = null;
            if (hlsURL !== src.url) { setLists({ audio: [], subs: [] }); playNative(src.url); return; } // the file itself is there too
            lost.current = d.type === HlsCtor.ErrorTypes.NETWORK_ERROR && d.response?.code !== 403 && d.response?.code !== 401;
            setState('error');
            setError(d.response?.code === 403 || d.response?.code === 401 ? panelRefusal(d.networkDetails) || t('ui.err_forbidden') : `${d.details}${d.response?.code ? ` (HTTP ${d.response.code})` : ''}`);
          });
          h.loadSource(hlsURL);
          h.attachMedia(v);
        } else if (HlsCtor.isSupported()) {
          const h = new HlsCtor({ lowLatencyMode: true, ...startEstimate(), manifestLoadingTimeOut: 30000, manifestLoadingMaxRetry: 3, backBufferLength: 30 });
          hls.current = h;
          rate.current = trackBitrate(h, HlsCtor);
          h.on(HlsCtor.Events.MANIFEST_PARSED, () => {
            const list = heightsOf(h.levels);
            setHeights(list);
            if (list.length && wanted.current) choose(h, wanted.current);
          });
          h.on(HlsCtor.Events.FRAG_BUFFERED, () => keepEstimate(h));
          h.on(HlsCtor.Events.ERROR, (_, d) => {
            if (!d.fatal) return;
            if (d.type === HlsCtor.ErrorTypes.MEDIA_ERROR) {
              if (retries.recover()) { h.recoverMediaError(); return; }
              h.destroy(); // a codec the browser does not have: recovering changes nothing
              setState('error');
              setError(t('ui.err_format'));
              return;
            }
            const code = d.response?.code;
            reconnect(`${d.details}${code ? ` (HTTP ${code})` : ''}`, code === 401 || code === 403, panelRefusal(d.networkDetails));
          });
          h.loadSource(src.url);
          h.attachMedia(v);
        } else {
          v.src = src.url; // Safari / iOS native HLS
        }
        begin(v);
      };
      start();
      return () => {
        cancelled = true;
        gone.abort();
        hls.current?.destroy();
        hls.current = null;
        if (!src.live) { v.removeAttribute('src'); v.load(); }
      };
      // eslint-disable-next-line react-hooks/exhaustive-deps
    }, [src?.url, attempt, tracksReady]);

    // The film on the screen asked for again: "From the start" and one that is over go to the beginning, a paused one plays on.
    const asked = useRef<Source | null>(null);
    useEffect(() => {
      const before = asked.current;
      asked.current = src;
      const v = video.current;
      if (!v || !src || src.live || before?.url !== src.url || before.play === src.play) return;
      const rewind = src.startAt === 0 || v.ended;
      if (rewind) at.current = { url: src.url, pos: 0 };
      if (state === 'error') { setAttempt((a) => a + 1); return; }
      if (rewind) v.currentTime = 0;
      begin(v);
    }, [src?.play]); // eslint-disable-line react-hooks/exhaustive-deps

    // The connection is back, or the tab is looked at again: what it stopped starts once more, where it was.
    const failed = state === 'error';
    const whenFailed = useRef(onFailed);
    whenFailed.current = onFailed;
    useEffect(() => { if (failed) whenFailed.current?.(); }, [failed]);
    useEffect(() => {
      if (!failed) return;
      const again = () => { if (lost.current && navigator.onLine !== false && !document.hidden) { lost.current = false; setAttempt((a) => a + 1); } };
      window.addEventListener('online', again);
      document.addEventListener('visibilitychange', again);
      return () => { window.removeEventListener('online', again); document.removeEventListener('visibilitychange', again); };
    }, [failed]);

    const chooseAudio = (a: Track) => {
      savePrefs({ audio: a.lang });
      setMenu(null);
      if (hls.current) hls.current.audioTrack = a.index;
    };
    const chooseSub = (x: Track | null) => {
      savePrefs({ sub: x?.lang ?? '' });
      setMenu(null);
      setSub(x ? x.index : -1);
      if (hls.current) { hls.current.subtitleDisplay = !!x; hls.current.subtitleTrack = x ? x.index : -1; }
    };
    const trackName = (tr: Track) => {
      const code = langCode(tr.lang);
      return code ? languageName(code) : tr.name || t('ui.track_n', { n: tr.index + 1 });
    };
    // One list of languages: the tracks of the file and the title's other versions.
    const spoken: LangChoice[] = src && !src.live && versions && versions.length > 1
      ? languageChoices(lists.audio, audio, versions)
      : lists.audio.map((a) => ({ key: `t${a.index}`, langs: [], quality: '', name: trackName(a), on: audio === a.index, track: a.index }));
    const spokenName = (c: LangChoice) => (!c.langs.length && c.track != null && lists.audio[c.track] ? trackName(lists.audio[c.track]) : choiceLabel(c, languageName, t('ui.language_unknown')));
    const chooseSpoken = (c: LangChoice) => {
      if (c.track != null) { chooseAudio(lists.audio[c.track]); return; }
      setMenu(null);
      if (c.version == null) return;
      if (c.langs[0]) savePrefs({ audio: c.langs[0] });
      onVersion?.(c.version, c.langs[0] ?? '');
    };
    const chooseHeight = (n: number) => {
      setMenu(null);
      setHeight(n);
      if (hls.current) choose(hls.current, n);
    };
    // what is on the screen: a quality that is just starting shows the channel's own picture first
    const playing = video.current?.videoHeight ? `${video.current.videoHeight}p` : '';
    const choice = spoken.length > 1 || lists.subs.length > 0;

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
        const end = total();
        if (!src.live && end > 0 && isFinite(end)) {
          try { navigator.mediaSession?.setPositionState?.({ duration: end, position: Math.min(now(), end), playbackRate: v.playbackRate || 1 }); } catch { /* ignore */ }
        }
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
        <video ref={video} className="size-full" muted={muted} playsInline controls={!!src && !src.live}
          controlsList="nofullscreen" /* the button above takes what lies over the picture along */
          onLoadedMetadata={applySpeed}
          onPlay={() => setHeld(false)}
          onPause={() => setHeld(true)}
          onPlaying={() => { setState('playing'); onPlaying?.(); }}
          onTimeUpdate={(e) => {
            if (e.currentTarget.currentTime <= 0) return;
            live.current?.at(e.currentTarget.currentTime);
            at.current.pos = e.currentTarget.currentTime;
          }}
          onWaiting={() => setState((s) => (s === 'playing' ? 'loading' : s))}
          onEnded={onEnded}
          onError={() => {
            if (!src || hls.current || !video.current?.getAttribute('src')) return;
            if (live.current) { live.current.failed(); return; }
            lost.current = video.current.error?.code === MediaError.MEDIA_ERR_NETWORK || navigator.onLine === false;
            setState('error');
            setError(t('ui.err_format'));
          }}
          onDoubleClick={() => toggleFullscreen(box.current, video.current)}>
          {/* subtitles added to the title: a film without HLS of ours gets them beside the file (the browser's own menu) */}
          {ext.map((x) => (
            <track key={x.id} kind="subtitles" src={x.src} srcLang={x.lang} label={languageName(x.lang) + (x.forced ? ` (${t('ui.sub_forced')})` : '')} />
          ))}
        </video>

        {src?.radio && src.image && (
          <div className="pointer-events-none absolute inset-0 flex items-center justify-center p-10">
            <img src={src.image} alt="" className="max-h-[45%] max-w-[45%] object-contain" />
          </div>
        )}
        {!src && (
          <div className="absolute inset-0 flex flex-col items-center justify-center gap-2 p-6 text-center text-white/60">
            <span className="text-sm">{t('ui.select_stream')}</span>
            <span className="text-xs text-white/40">{t('ui.shortcuts_hint')}</span>
          </div>
        )}
        {src?.live && held && state !== 'error' && (
          <button type="button" aria-label={t('ui.play')} title={t('ui.play')} onClick={goOn} className="group/play absolute inset-0 flex items-center justify-center bg-black/30">
            <span className="flex size-16 items-center justify-center rounded-full bg-black/60 text-white group-hover/play:bg-black/80"><Play className="size-8 fill-current" /></span>
          </button>
        )}
        {src && state === 'loading' && !held && (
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
                {choice && <CtlButton label={t('ui.languages')} expanded={menu === 'tracks'} onClick={() => setMenu((m) => (m === 'tracks' ? null : 'tracks'))}><Languages /></CtlButton>}
                {heights.length > 0 && <CtlButton label={t('ui.quality')} expanded={menu === 'quality'} onClick={() => setMenu((m) => (m === 'quality' ? null : 'quality'))}><Settings2 /></CtlButton>}
                {!src.live && <CtlButton label={t('ui.speed')} expanded={menu === 'speed'} onClick={() => setMenu((m) => (m === 'speed' ? null : 'speed'))}><span className="text-xs font-semibold tabular">{speedText(speed)}</span></CtlButton>}
                <CtlButton label={t('ui.stats')} onClick={() => setStats((s) => !s)}><Info /></CtlButton>
                {src.live && <CtlButton label={muted ? t('ui.unmute') : t('ui.mute')} onClick={() => setMuted((m) => !m)}>{muted ? <VolumeX /> : <Volume2 />}</CtlButton>}
                {'pictureInPictureEnabled' in document && <CtlButton label="PiP" onClick={() => video.current?.requestPictureInPicture?.().catch(() => {})}><PictureInPicture2 /></CtlButton>}
                <CtlButton label={t('ui.fullscreen')} onClick={() => toggleFullscreen(box.current, video.current)}>{full ? <Minimize /> : <Maximize />}</CtlButton>
              </div>
            </div>
          </div>
        )}
        {src && !src.live && menu === 'speed' && (
          <div className="absolute right-3 top-14 z-10 max-h-[70%] w-40 overflow-y-auto rounded-lg bg-black/85 p-2 text-sm text-white shadow-pop">
            <div className="px-2 pb-1 pt-1 text-[11px] font-semibold uppercase tracking-wide text-white/50">{t('ui.speed')}</div>
            {SPEEDS.map((n) => <MenuRow key={n} on={speed === n} onClick={() => { chooseSpeed(n); setMenu(null); }} label={speedText(n)} />)}
          </div>
        )}
        {src && menu === 'quality' && heights.length > 0 && (
          <div className="absolute right-3 top-14 z-10 max-h-[70%] w-52 overflow-y-auto rounded-lg bg-black/85 p-2 text-sm text-white shadow-pop">
            <div className="px-2 pb-1 pt-1 text-[11px] font-semibold uppercase tracking-wide text-white/50">{t('ui.quality')}</div>
            <MenuRow on={height === 0} onClick={() => chooseHeight(0)} label={t('ui.quality_auto')} />
            {heights.map((n) => <MenuRow key={n} on={height === n} onClick={() => chooseHeight(n)} label={`${n}p`} />)}
            {playing && <div className="px-2 pt-1 text-xs text-white/60">{t('ui.quality_now', { p: playing })}</div>}
          </div>
        )}
        {src && menu === 'tracks' && choice && (
          <div className="absolute right-3 top-14 z-10 max-h-[70%] w-64 overflow-y-auto rounded-lg bg-black/85 p-2 text-sm text-white shadow-pop">
            {spoken.length > 1 && <>
              <div className="px-2 pb-1 pt-1 text-[11px] font-semibold uppercase tracking-wide text-white/50">{t('ui.audio')}</div>
              {spoken.map((c) => <MenuRow key={c.key} on={c.on} onClick={() => chooseSpoken(c)} label={spokenName(c)} />)}
            </>}
            {lists.subs.length > 0 && <>
              <div className="px-2 pb-1 pt-2 text-[11px] font-semibold uppercase tracking-wide text-white/50">{t('ui.subtitles')}</div>
              <MenuRow on={sub < 0} onClick={() => chooseSub(null)} label={t('ui.subs_off')} />
              {lists.subs.map((x) => <MenuRow key={x.index} on={sub === x.index} onClick={() => chooseSub(x)} label={trackName(x)} />)}
            </>}
          </div>
        )}
        {src && stats && (
          <dl className="absolute bottom-14 left-3 grid grid-cols-[auto_auto] gap-x-3 rounded-md bg-black/75 px-3 py-2 font-mono text-[11px] text-white/90">
            <dt className="text-white/50">{t('ui.resolution')}</dt><dd>{info.res || '–'}</dd>
            {src.live && <><dt className="text-white/50">{t('ui.bitrate')}</dt><dd>{info.kbps ? `${fixed(info.kbps / 1000, 1)} Mbit/s` : '–'}</dd>
            <dt className="text-white/50">{t('ui.connection_speed')}</dt><dd>{info.speed ? `${fixed(info.speed / 1000, 0)} Mbit/s` : '–'}</dd></>}
            <dt className="text-white/50">{t('ui.buffer')}</dt><dd>{fixed(info.buffer, 1)} s</dd>
            <dt className="text-white/50">{t('ui.dropped')}</dt><dd>{info.dropped}</dd>
            {!src.live && video.current && <><dt className="text-white/50">{t('ui.position')}</dt><dd>{fmtTime(now())} / {fmtTime(total())}</dd></>}
          </dl>
        )}
        {overlay}
      </div>
    );
  },
);

const speedText = (n: number) => `${n.toLocaleString(formatLocale())}×`;

function MenuRow({ on, label, onClick }: { on: boolean; label: string; onClick: () => void }) {
  return (
    <button type="button" onClick={onClick} aria-pressed={on} className="flex w-full items-center gap-2 rounded-md px-2 py-1.5 text-left hover:bg-white/15">
      <Check className={cn('size-4 shrink-0', on ? 'opacity-100' : 'opacity-0')} />
      <span className="min-w-0 flex-1 truncate">{label}</span>
    </button>
  );
}

function CtlButton({ label, onClick, expanded, children }: { label: string; onClick: () => void; expanded?: boolean; children: ReactNode }) {
  return (
    <button type="button" aria-label={label} title={label} aria-expanded={expanded} onClick={onClick}
      className="flex h-8 min-w-8 px-1 items-center justify-center rounded-md bg-black/40 text-white hover:bg-white/20 [&_svg]:size-4">{children}</button>
  );
}
