import { Layers } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import type { SourceTracks } from '../lib/types';
import { Badge, Card, CardBody, CardHeader } from '../components/ui';
import { startServer } from './StartReasons';

// Channel › Streams: the source's tracks as the ingest's FFmpeg read them and
// what happens to each – passed through, re-encoded or not carried (IPT-265).

const codecs: Record<string, string> = {
  h264: 'H.264', hevc: 'H.265', mpeg2video: 'MPEG-2', mpeg1video: 'MPEG-1', mpeg4: 'MPEG-4 part 2', av1: 'AV1', vp9: 'VP9', vp8: 'VP8',
  aac: 'AAC', aac_latm: 'AAC (LATM)', ac3: 'AC-3', eac3: 'E-AC-3', mp2: 'MP2', mp3: 'MP3', dts: 'DTS', opus: 'Opus',
  dvb_teletext: 'Teletext', dvb_subtitle: 'DVB subtitles', subrip: 'SubRip', webvtt: 'WebVTT', mov_text: 'MP4 text',
};
const codec = (c: string) => codecs[c] ?? c.toUpperCase();
const layout = (c?: string) => (c ?? '').replace(/side$/, '');

/** The newest report of the channel's tracks (any server). */
export function newestTracks(list?: SourceTracks[]) {
  return list && list.length > 0 ? list[0] : undefined;
}

export function ChannelStreams({ tracks, names }: { tracks: SourceTracks; names: Map<number, string> }) {
  const { t, lang } = useI18n();
  const v = tracks.video;
  // The panel's preview plays in the browser: no browser decodes MPEG-1/2 or
  // MPEG-4 part 2 video, and copied MP2 / MP3 audio plays only in some.
  const previewLimited = (v && ['mpeg2video', 'mpeg1video', 'mpeg4'].includes(v.codec) && !v.encoded) || tracks.audio.some((a) => a.copied && (a.codec === 'mp2' || a.codec === 'mp3'));
  const row = 'flex items-start justify-between gap-3 py-1.5 text-[13px]';
  return (
    <Card>
      <CardHeader icon={<Layers />} title={t('admin.streams_title')} />
      <CardBody className="space-y-3">
        <div className="divide-y divide-border">
          {v && (
            <div className={row}>
              <span className="min-w-0">
                <span className="text-muted">{t('admin.streams_video')} </span>
                {codec(v.codec)}{v.width && v.height ? <span className="tabular"> · {v.width}×{v.height}</span> : null}{v.fps ? <span className="tabular"> · {v.fps} fps</span> : null}
              </span>
              {v.no_mpegts ? <Badge tone="danger">{t('admin.streams_needs_profile')}</Badge>
                : <Badge tone={v.encoded ? 'warning' : 'success'}>{t(v.encoded ? 'admin.streams_reencoded' : 'admin.streams_passed')}</Badge>}
            </div>
          )}
          {tracks.audio.map((a, i) => (
            <div key={`a${i}`} className={row}>
              <span className="min-w-0">
                <span className="text-muted">{t('admin.streams_audio', { n: i + 1 })} </span>
                {a.language && <span className="font-medium uppercase">{a.language} · </span>}{codec(a.codec)}{a.channels ? ` · ${layout(a.channels)}` : ''}
              </span>
              <Badge tone={a.copied ? 'success' : 'warning'}>{t(a.copied ? 'admin.streams_passed' : 'admin.streams_to_aac')}</Badge>
            </div>
          ))}
          {tracks.subtitles.map((s, i) => (
            <div key={`s${i}`} className={row}>
              <span className="min-w-0">
                <span className="text-muted">{t('admin.streams_subtitle')} </span>
                {s.language && <span className="font-medium uppercase">{s.language} · </span>}{codec(s.codec)}
              </span>
              {tracks.passthrough
                ? <Badge tone="success">{t('admin.streams_passed')}</Badge>
                : <Badge tone="neutral">{t('admin.streams_dropped')}</Badge>}
            </div>
          ))}
        </div>
        {tracks.subtitles.length > 0 && !tracks.passthrough && <p className="text-xs text-text-2">{t('admin.streams_subtitles_note')}</p>}
        {previewLimited && <p className="text-xs text-text-2">{t('admin.streams_preview_note')}</p>}
        <p className="text-xs text-muted">{t('admin.streams_reported', { server: startServer(tracks.server, t, names, tracks.server_name), when: fmtRelative(tracks.at, lang) })}</p>
      </CardBody>
    </Card>
  );
}
