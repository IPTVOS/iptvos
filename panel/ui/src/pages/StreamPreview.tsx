import { useEffect, useRef, useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { Maximize, RotateCcw, Volume2, VolumeX } from 'lucide-react';
import type Hls from 'hls.js';
import { Video } from '../player/Video';
import { toggleFullscreen } from '../lib/fullscreen';
import { useI18n } from '../lib/i18n';
import { fmtKbps, fmtRelative, fixed } from '../lib/format';
import { usePreviewURL, useStreamLive } from '../lib/queries';
import { choose, heightsOf, keepEstimate, startEstimate } from '../lib/hlsLevels';
import { trackBitrate } from '../lib/hlsRate';
import { bufferedAhead, hlsOptions, type PreviewMode } from '../lib/hlsPreview';
import type { Stream, StreamLive } from '../lib/types';
import { Badge, Button, Modal, Segmented, cn } from '../components/ui';

// ---- formatting ---------------------------------------------------------------------

const codecNames: Record<string, string> = {
  'MPEG-4 Audio': 'AAC', H265: 'HEVC', 'MPEG-1/2 Audio': 'MPEG Audio', 'MPEG-1/2 Video': 'MPEG-2', 'MPEG-4 Video': 'MPEG-4',
};
export const codecName = (c?: string) => (c ? codecNames[c] ?? c : '');
export const codecLabel = (s: string) => Object.entries(codecNames).reduce((acc, [k, v]) => acc.replace(k, v), s);

/** "720p", "1080p", "4K" from a frame height. */
export function resLabel(h?: number, w?: number) {
  if (!h) return '';
  if (h >= 2000 || (w ?? 0) >= 3800) return '4K';
  if (h >= 1400) return '1440p';
  if (h >= 1000) return '1080p';
  if (h >= 700) return '720p';
  if (h >= 560) return '576p';
  return `${h}p`;
}

/** Compact quality summary for tables: "1080p · H264 · 5.2 Mbit/s". */
export function QualityLine({ live, className }: { live: { width?: number; height?: number; video?: string; in_kbps: number }; className?: string }) {
  const parts = [resLabel(live.height, live.width), codecName(live.video), live.in_kbps ? fmtKbps(live.in_kbps) : ''].filter(Boolean);
  if (!parts.length) return null;
  return <span className={cn('text-[11px] text-muted tabular', className)}>{parts.join(' · ')}</span>;
}

// ---- live data rows ------------------------------------------------------------------

function Row({ label, children }: { label: ReactNode; children: ReactNode }) {
  return <><dt className="text-muted">{label}</dt><dd className="min-w-0 truncate text-text">{children}</dd></>;
}

export function LiveRows({ live }: { live: StreamLive | undefined }) {
  const { t, lang } = useI18n();
  if (!live?.online) return null;
  return (
    <>
      {live.height ? (
        <Row label={t('admin.live_resolution')}>
          <span className="flex items-center gap-1.5"><Badge tone="info">{resLabel(live.height, live.width)}</Badge><span className="tabular">{live.width}×{live.height}</span></span>
        </Row>
      ) : null}
      {live.video && <Row label={t('admin.live_video')}>{codecName(live.video)}{live.profile && ` · ${live.profile}`}</Row>}
      {live.audio.length > 0 && <Row label={t('admin.live_audio')}>{live.audio.map(codecLabel).join(', ')}</Row>}
      <Row label={t('admin.live_bitrate_in')}><span className="tabular">{fmtKbps(live.in_kbps)}</span></Row>
      <Row label={t('admin.live_bitrate_out')}><span className="tabular">{fmtKbps(live.out_kbps)}</span></Row>
      {live.since && <Row label={t('admin.since')}>{fmtRelative(live.since, lang)}</Row>}
    </>
  );
}

// ---- player ----------------------------------------------------------------------------

interface ClientStats { level: string; buffer: number; dropped: number; bitrate: number; bandwidth: number; latency: number | null; stalls: number }

/**
 * How the preview plays a live channel. stable (the default): a few seconds behind live with a buffer,
 * playing only once MIN_START_BUFFER is there – the server's low-latency HLS (200 ms parts)
 * played at its live edge stalls at every hiccup of the source. low: the live edge (the old behaviour).
 */
const MODE_KEY = 'iptvos.preview.mode';
function storedMode(): PreviewMode {
  try { return localStorage.getItem(MODE_KEY) === 'low' ? 'low' : 'stable'; } catch { return 'stable'; }
}
/** Seconds buffered ahead before a stable preview starts playing. */
const MIN_START_BUFFER = 3;
/** A stable preview plays anyway this long after its first data arrived (a channel slower than real time). */
const START_BUFFER_WAIT = 8_000;

/** Seconds the preview waits for a channel: the server waits up to 60 s for an on-demand channel's first segment – a little longer, so its answer (and its reason) comes first. */
const START_TIMEOUT = 80;
/** Media errors recovered within a minute before the player gives up (a stream the browser cannot decode). */
const MEDIA_RECOVERIES = 3;

/** Why the preview stopped: a message key, its arguments and the player's own detail. */
interface Failure { key: string; args?: Record<string, string | number>; detail?: string }

/** An HTTPS page cannot load a plain-HTTP play address (mixed content): the stream servers need a play domain. */
const mixedContent = (url: string) => window.location.protocol === 'https:' && /^http:\/\//i.test(url);

/** The reason behind a playlist request's HTTP status (the panel's relay answers 502 when the Main server is unreachable). */
function failureFor(code: number | undefined, detail?: string): Failure {
  if (code === 502) return { key: 'admin.preview_main_unreachable', detail };
  if (code === 503) return { key: 'admin.preview_not_started', detail };
  if (code === 401 || code === 403) return { key: 'admin.preview_denied', detail };
  return { key: 'admin.preview_error', detail };
}

function PreviewPlayer({ streamId, mode, height, online, lastError, onStats, onHeights }: {
  streamId: number; mode: PreviewMode; /** the quality chosen, 0 = automatic */ height: number; online?: boolean; lastError?: string;
  onStats: (s: ClientStats) => void; /** the qualities the channel has, [] = only one */ onHeights: (list: number[]) => void;
}) {
  const { t } = useI18n();
  const video = useRef<HTMLVideoElement>(null);
  const hlsRef = useRef<Hls | null>(null);
  const rate = useRef<() => number>(() => 0);
  const started = useRef(false); // played once in this attempt: a later stall is buffering, not a start
  const stalls = useRef(0); // the times it ran dry after it started
  const preview = usePreviewURL();
  const [state, setState] = useState<'loading' | 'playing' | 'error'>('loading');
  const [failure, setFailure] = useState<Failure | null>(null);
  const [elapsed, setElapsed] = useState(0);
  const [muted, setMuted] = useState(true);
  const [attempt, setAttempt] = useState(0);
  const wanted = useRef(height);
  useEffect(() => { wanted.current = height; if (hlsRef.current?.levels.length) choose(hlsRef.current, height); }, [height]);

  const fail = (f: Failure) => {
    hlsRef.current?.stopLoad(); // no more retries behind the message
    setFailure(f);
    setState('error');
  };

  useEffect(() => {
    let cancelled = false;
    started.current = false;
    stalls.current = 0;
    setState('loading');
    setFailure(null);
    setElapsed(0);
    (async () => {
      try {
        const { url } = await preview.mutateAsync(streamId);
        if (cancelled) return;
        if (mixedContent(url)) { fail({ key: 'admin.preview_mixed_content' }); return; } // the browser would block it
        const { default: HlsCtor } = await import('hls.js');
        if (cancelled || !video.current) return;
        const v = video.current;
        if (HlsCtor.isSupported()) {
          // The first playlist comes once the channel runs (up to START_TIMEOUT); one retry for a network hiccup,
          // none when the server already said why (refused, Main unreachable, not started).
          const hls = new HlsCtor({
            ...hlsOptions(mode), ...startEstimate(),
            manifestLoadPolicy: { default: { maxTimeToFirstByteMs: START_TIMEOUT * 1000, maxLoadTimeMs: (START_TIMEOUT + 15) * 1000, timeoutRetry: null,
              errorRetry: { maxNumRetry: 1, retryDelayMs: 1000, maxRetryDelayMs: 2000,
                shouldRetry: (_c, _n, _timeout, res, retry) => retry && ![401, 403, 404, 502, 503].includes(res?.code ?? 0) } } },
          });
          hlsRef.current = hls;
          rate.current = trackBitrate(hls, HlsCtor);
          hls.on(HlsCtor.Events.MANIFEST_PARSED, () => {
            const list = heightsOf(hls.levels);
            onHeights(list);
            if (list.length && wanted.current) choose(hls, wanted.current);
          });
          hls.on(HlsCtor.Events.FRAG_BUFFERED, () => keepEstimate(hls));
          const recoveries: number[] = [];
          hls.on(HlsCtor.Events.ERROR, (_, d) => {
            if (!d.fatal) return;
            if (d.type === HlsCtor.ErrorTypes.MEDIA_ERROR) {
              const now = Date.now();
              while (recoveries.length && now - recoveries[0] > 60_000) recoveries.shift();
              if (recoveries.length < MEDIA_RECOVERIES) { recoveries.push(now); hls.recoverMediaError(); return; }
              fail({ key: 'admin.preview_media_error', detail: d.details });
              return;
            }
            const code = d.response?.code;
            fail(failureFor(code, d.details + (code ? ` (HTTP ${code})` : '')));
          });
          hls.loadSource(url);
          hls.attachMedia(v);
          if (mode === 'stable') {
            // play once MIN_START_BUFFER is buffered ahead (or START_BUFFER_WAIT after the first data)
            let first = false;
            const go = () => {
              if (cancelled || started.current || !v.paused) return;
              hls.off(HlsCtor.Events.BUFFER_APPENDED, ready);
              v.play().catch(() => {});
            };
            const ready = () => {
              if (!first) { first = true; setTimeout(go, START_BUFFER_WAIT); } // also when no more data comes
              if (bufferedAhead(v) >= MIN_START_BUFFER) go();
            };
            hls.on(HlsCtor.Events.BUFFER_APPENDED, ready);
            return;
          }
        } else if (v.canPlayType('application/vnd.apple.mpegurl')) {
          v.src = url; // Safari: errors arrive on the video element (onError below)
        } else {
          fail({ key: 'admin.preview_error', detail: 'HLS not supported' });
          return;
        }
        v.play().catch(() => {});
      } catch (e) {
        if (!cancelled) fail({ key: 'admin.preview_error', detail: (e as Error).message });
      }
    })();
    return () => {
      cancelled = true;
      hlsRef.current?.destroy();
      hlsRef.current = null;
      if (video.current) video.current.removeAttribute('src');
    };
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [streamId, attempt, mode]);

  // The start is timed: seconds on screen, an error with the reason when it takes too long.
  useEffect(() => {
    if (state !== 'loading' || started.current) return;
    const id = setInterval(() => setElapsed((n) => n + 1), 1000);
    return () => clearInterval(id);
  }, [state, attempt]);
  useEffect(() => {
    if (state === 'loading' && !started.current && elapsed >= START_TIMEOUT) fail({ key: 'admin.preview_timeout', args: { n: START_TIMEOUT } });
  }, [elapsed]); // eslint-disable-line react-hooks/exhaustive-deps

  // Client-side stats once per second.
  useEffect(() => {
    const id = setInterval(() => {
      const v = video.current;
      const hls = hlsRef.current;
      if (!v) return;
      const buffered = bufferedAhead(v);
      const q = v.getVideoPlaybackQuality?.();
      onStats({
        level: v.videoWidth ? `${v.videoWidth}×${v.videoHeight}` : '–',
        buffer: Math.max(0, buffered),
        dropped: q?.droppedVideoFrames ?? 0,
        bitrate: hls ? rate.current() : 0,
        bandwidth: hls ? Math.round(hls.bandwidthEstimate / 1000) : 0,
        latency: hls?.latency ? hls.latency : null,
        stalls: stalls.current,
      });
    }, 1000);
    return () => clearInterval(id);
  }, [onStats]);

  // native HLS (Safari) reports no HTTP status: a media error code, and the channel's own reason below
  const nativeError = () => {
    const v = video.current;
    if (hlsRef.current || !v?.error || state === 'error') return;
    fail({ key: 'admin.preview_error', detail: `MediaError ${v.error.code}${v.error.message ? `: ${v.error.message}` : ''}` });
  };
  const showLastError = !!lastError && !online && failure?.key !== 'admin.preview_main_unreachable';
  return (
    <div className="group relative aspect-video overflow-hidden rounded-lg bg-black">
      <video ref={video} muted={muted} playsInline controls className="size-full" onError={nativeError}
        onPlaying={() => { started.current = true; setState('playing'); }} onWaiting={() => { if (state === 'playing' && !video.current?.seeking) { stalls.current++; setState('loading'); } }} />
      {state !== 'playing' && (
        <div className="pointer-events-none absolute inset-0 flex flex-col items-center justify-center gap-3 p-6 text-center text-sm text-white/80">
          {state === 'loading' && (
            <>
              <span className="size-8 animate-spin rounded-full border-2 border-white/20 border-t-white" />
              <span className="tabular">{online || started.current ? t('ui.loading') : t('admin.preview_starting_for', { n: elapsed })}</span>
              {/* known while it starts: the reason the last start failed (cleared once the channel ran) */}
              {showLastError && !started.current && <span className="max-w-full text-xs break-words text-white/70">{t('admin.preview_last_error', { error: lastError })}</span>}
            </>
          )}
          {state === 'error' && failure && (
            <>
              <span className="text-white">{t(failure.key, failure.args)}</span>
              {/* the channel's own reason: the player's detail alone rarely says why */}
              {showLastError && <span className="max-w-full text-xs break-words text-white">{t('admin.preview_last_error', { error: lastError })}</span>}
              {failure.detail && <code className="text-xs text-white/60">{failure.detail}</code>}
              {failure.key === 'admin.preview_mixed_content'
                ? <Link to="/settings#streaming" className="pointer-events-auto rounded-md bg-white px-3 py-1.5 text-xs font-medium text-black hover:bg-white/90">{t('admin.preview_set_play_domain')}</Link>
                : <Button size="sm" icon={<RotateCcw />} className="pointer-events-auto" onClick={() => setAttempt((a) => a + 1)}>{t('admin.retry')}</Button>}
            </>
          )}
        </div>
      )}
      <div className="absolute top-2 right-2 flex gap-1 opacity-0 transition-opacity group-hover:opacity-100">
        <Button size="icon-sm" variant="secondary" icon={muted ? <VolumeX /> : <Volume2 />} aria-label={t('admin.mute')} onClick={() => setMuted((m) => !m)} />
        <Button size="icon-sm" variant="secondary" icon={<Maximize />} aria-label={t('admin.fullscreen')} onClick={() => toggleFullscreen(video.current, video.current)} />
      </div>
    </div>
  );
}

/** A VOD stream in the browser: the source file, relayed by the panel (ranges for seeking). */
function FilePreviewPlayer({ streamId }: { streamId: number }) {
  const { t } = useI18n();
  const preview = usePreviewURL();
  const [url, setUrl] = useState('');
  const [error, setError] = useState('');
  useEffect(() => {
    let cancelled = false;
    preview.mutateAsync(streamId).then((r) => { if (!cancelled) setUrl(r.url); }).catch((e) => { if (!cancelled) setError((e as Error).message); });
    return () => { cancelled = true; };
  }, [streamId]); // eslint-disable-line react-hooks/exhaustive-deps
  return (
    <div className="relative aspect-video overflow-hidden rounded-lg bg-black">
      {url && <Video src={{ url, live: false, title: '' }} tracks={null} />}
      {!url && !error && <div className="absolute inset-0 flex items-center justify-center text-sm text-white/70">{t('admin.preview_connecting')}</div>}
      {error && <div className="absolute inset-x-0 bottom-0 bg-black/70 p-2 text-center text-xs text-white">{error}</div>}
    </div>
  );
}

export function PreviewDrawer({ stream, onClose }: { stream: Pick<Stream, 'id' | 'name' | 'stream_slug'> & Partial<Pick<Stream, 'stream_type'>>; onClose: () => void }) {
  const { t } = useI18n();
  const vod = stream.stream_type === 'vod';
  const live = useStreamLive(stream.id, !vod);
  const [cs, setCs] = useState<ClientStats | null>(null);
  const [mode, setModeState] = useState<PreviewMode>(storedMode);
  const [heights, setHeights] = useState<number[]>([]);
  const [height, setHeight] = useState(0);
  const setMode = (m: PreviewMode) => { setModeState(m); try { localStorage.setItem(MODE_KEY, m); } catch { /* this browser only */ } };
  if (vod) {
    return (
      <Modal open onClose={onClose} width={820} title={`${t('admin.preview')}: ${stream.name}`}
        description={<code className="text-xs">{stream.stream_slug}</code>} footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
        <FilePreviewPlayer streamId={stream.id} />
        <p className="text-xs text-muted">{t('admin.preview_file_hint')}</p>
      </Modal>
    );
  }
  return (
    <Modal open onClose={onClose} width={820} title={`${t('admin.preview')}: ${stream.name}`}
      description={<span className="flex items-center gap-2"><code className="text-xs">{stream.stream_slug}</code>{live.data?.online ? <Badge tone="success" dot pulse>{t('admin.state_online')}</Badge>
        : <Badge dot>{t('admin.preview_connecting')}</Badge>}</span>}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      <PreviewPlayer streamId={stream.id} mode={mode} height={height} onHeights={setHeights} online={!!live.data?.online} lastError={live.data?.last_error} onStats={setCs} />
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <Segmented size="sm" value={mode} onChange={setMode} options={[
          { value: 'stable', label: t('admin.preview_mode_stable') }, { value: 'low', label: t('admin.preview_mode_low') }]} />
        {heights.length > 0 && <Segmented size="sm" value={String(height)} onChange={(v) => setHeight(Number(v))} options={[
          { value: '0', label: t('ui.quality_auto') }, ...heights.map((n) => ({ value: String(n), label: `${n}p` }))]} />}
        <p className="min-w-0 flex-1 basis-60 text-xs text-muted">{t(mode === 'stable' ? 'admin.preview_mode_stable_hint' : 'admin.preview_mode_low_hint')}</p>
      </div>
      <p className="text-xs text-muted">{t(stream.stream_slug.startsWith('247-') ? 'admin.preview_hint_247' : 'admin.preview_hint')}</p>
      <div className="grid gap-4 sm:grid-cols-2">
        <section className="rounded-lg border border-border p-3">
          <h3 className="mb-2 text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.live_server')}</h3>
          {live.data?.online ? (
            <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-[13px]">
              <LiveRows live={live.data} />
              <Row label={t('admin.col_viewers')}>{live.data.viewers}</Row>
            </dl>
          ) : live.isError ? <p className="text-[13px] text-danger">{(live.error as Error).message}</p>
            : <p className="text-[13px] text-muted">{t('admin.preview_waiting')}</p>}
        </section>
        <section className="rounded-lg border border-border p-3">
          <h3 className="mb-2 text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.live_player')}</h3>
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1.5 text-[13px] tabular">
            <Row label={t('admin.live_resolution')}>{cs?.level ?? '–'}</Row>
            <Row label={t('admin.live_buffer')}>{cs ? `${fixed(cs.buffer, 1)} s` : '–'}</Row>
            <Row label={t('admin.live_latency')}>{cs?.latency != null ? `${fixed(cs.latency, 1)} s` : '–'}</Row>
            <Row label={t('admin.live_bitrate_player')}>{cs?.bitrate ? fmtKbps(cs.bitrate) : '–'}</Row>
            <Row label={<span title={t('admin.live_bandwidth_hint')}>{t('admin.live_bandwidth')}</span>}><span className="text-muted" title={t('admin.live_bandwidth_hint')}>{cs?.bandwidth ? fmtKbps(cs.bandwidth) : '–'}</span></Row>
            <Row label={t('admin.live_dropped')}>{cs?.dropped ?? 0}</Row>
            <Row label={t('admin.live_stalls')}><span className={cn(cs?.stalls ? 'text-warning' : undefined)}>{cs?.stalls ?? 0}</span></Row>
          </dl>
        </section>
      </div>
    </Modal>
  );
}
