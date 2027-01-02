import { TriangleAlert } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { Stream } from '../lib/types';
import type { ChannelStatus } from '../lib/channelStatus';
import { Badge, type Tone } from '../components/ui';

/** A channel's status, the same in the list, the editor and on a server's page. Of a live channel it always names
 *  the mode: green while it runs, red or yellow with a sign when its source does not work (why stands beside it).
 *  On demand that runs now says so behind it. dead: its source failed for good in the last checks. */
export function ChannelStatusBadge({ s, status, dead }: { s: Pick<Stream, 'stream_type' | 'run_mode'>; status: ChannelStatus; dead?: boolean }) {
  const { t } = useI18n();
  const wrong = status === 'down' ? 'admin.st_down' : status === 'problem' ? (dead ? 'admin.st_source_down' : 'admin.st_source_problem') : '';
  const tone: Tone = status === 'down' || (wrong && dead) ? 'danger' : wrong ? 'warning' : 'neutral';
  if (s.stream_type === 'vod') { // a file has no mode
    if (status === 'online') return <Badge tone="success" dot pulse>{t('admin.online')}</Badge>;
    return <Badge tone={tone} dot={status === 'ready'}>{t(wrong || (status === 'disabled' ? 'admin.disabled_flag' : status === 'stopped' ? 'admin.st_stopped' : 'admin.st_ready'))}</Badge>;
  }
  const mode = t(`admin.rm_${status === 'stopped' ? 'stopped' : s.run_mode ?? 'on_demand'}`);
  if (wrong) return <Badge tone={tone}><TriangleAlert role="img" aria-label={t(wrong)} className="size-3" />{mode}</Badge>;
  if (status === 'online') {
    return s.run_mode === 'live' ? <Badge tone="success" dot pulse>{mode}</Badge>
      : <Badge tone="neutral">{mode}<span aria-hidden>·</span>
          <span className="inline-flex items-center gap-1 text-success"><span className="size-1.5 rounded-full bg-success" />{t('admin.rm_live')}</span></Badge>;
  }
  if (status === 'disabled') return <><Badge tone="neutral">{mode}</Badge><Badge tone="neutral">{t('admin.disabled_flag')}</Badge></>;
  return <span title={status === 'stopped' ? t('admin.st_stopped_hint') : undefined}><Badge tone="neutral">{mode}</Badge></span>;
}
