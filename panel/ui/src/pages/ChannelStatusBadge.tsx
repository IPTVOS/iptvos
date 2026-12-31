import { LoaderCircle } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { ChannelStatus } from '../lib/channelStatus';
import { Badge } from '../components/ui';

/** A channel's status, the same in the list and the editor. dead: its source failed for good in the last checks. */
export function ChannelStatusBadge({ status, dead }: { status: ChannelStatus; dead?: boolean }) {
  const { t } = useI18n();
  switch (status) {
    case 'online': return <Badge tone="success" dot pulse>{t('admin.online')}</Badge>;
    case 'starting': return <Badge tone="neutral"><LoaderCircle className="size-3 animate-spin" />{t('admin.ctl_starting')}</Badge>;
    case 'down': return <Badge tone="danger" dot>{t('admin.st_down')}</Badge>;
    case 'problem': return <Badge tone={dead ? 'danger' : 'warning'} dot>{t(dead ? 'admin.st_source_down' : 'admin.st_source_problem')}</Badge>;
    case 'stopped': return <span title={t('admin.st_stopped_hint')}><Badge tone="warning">{t('admin.st_stopped')}</Badge></span>;
    case 'disabled': return <Badge tone="neutral">{t('admin.disabled_flag')}</Badge>;
    default: return <Badge tone="neutral" dot>{t('admin.st_ready')}</Badge>;
  }
}
