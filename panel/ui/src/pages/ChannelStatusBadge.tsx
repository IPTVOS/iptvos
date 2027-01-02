import { LoaderCircle } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { liveNow } from '../lib/runMode';
import type { Stream } from '../lib/types';
import type { ChannelStatus } from '../lib/channelStatus';
import { Badge } from '../components/ui';

/** A channel's status, the same in the list and the editor; of a live channel it names the mode too.
 *  dead: its source failed for good in the last checks. */
export function ChannelStatusBadge({ s, status, dead }: { s: Pick<Stream, 'stream_type' | 'run_mode' | 'run_held' | 'engine_options'>; status: ChannelStatus; dead?: boolean }) {
  const { t } = useI18n();
  const vod = s.stream_type === 'vod';
  switch (status) {
    case 'online': return <Badge tone="success" dot pulse>{t(vod ? 'admin.online' : s.run_mode === 'live' ? 'admin.rm_live' : 'admin.rm_on_demand_runs')}</Badge>;
    case 'starting': return <Badge tone="neutral"><LoaderCircle className="size-3 animate-spin" />{t('admin.ctl_starting')}</Badge>;
    case 'down': return <Badge tone="danger" dot>{t('admin.st_down')}</Badge>;
    case 'no_connection': return <span title={t('admin.rm_no_connection_hint')}><Badge tone="warning" dot>{t('admin.rm_no_connection')}</Badge></span>;
    case 'agent_old': return <span title={t('admin.rm_agent_old_hint')}><Badge tone="warning" dot>{t('admin.rm_agent_old')}</Badge></span>;
    case 'problem': return <Badge tone={dead ? 'danger' : 'warning'} dot>{t(dead ? 'admin.st_source_down' : 'admin.st_source_problem')}</Badge>;
    case 'stopped': return <span title={t('admin.st_stopped_hint')}><Badge tone="warning">{t('admin.st_stopped')}</Badge></span>;
    case 'disabled': return <Badge tone="neutral">{t('admin.disabled_flag')}</Badge>;
    // a Live channel is only here while no server has told anything yet
    default: return <Badge tone="neutral" dot>{t(vod ? 'admin.st_ready' : liveNow(s) ? 'admin.rm_live' : 'admin.rm_on_demand')}</Badge>;
  }
}
