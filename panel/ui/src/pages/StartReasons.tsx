import { useCallback } from 'react';
import { useI18n } from '../lib/i18n';
import { dateTime } from '../lib/format';
import { useStreamStarts } from '../lib/queries';
import type { StartAttempt } from '../lib/types';
import { Badge, useToast } from '../components/ui';
import { startReason, startServer, startText } from '../lib/startReasons';

export { failedStarts, startReason, startServer, startText } from '../lib/startReasons';

/** POST /api/admin/streams/{id}/control's answer; start: how the start went (asked with wait), failed: servers that refused a restart. */
export interface ControlResult {
  action: string; disconnected?: number; restarted?: boolean; start?: StartAttempt;
  failed?: { server: number; name: string; error: string }[];
}

/** Toasts how a Start / Restart ended: running, or why not – and the servers that refused a restart. */
export function useStartOutcome(names?: Map<number, string>) {
  const { t } = useI18n();
  const toast = useToast();
  return useCallback((name: string, r: ControlResult) => {
    if (r.failed?.length) {
      const list = r.failed.map((f) => `${f.name || startServer(f.server, t, names)}: ${f.error}`).join('; ');
      toast(t('admin.ctl_restart_failed_on', { name, servers: list }), 'error');
    }
    if (!r.start) return;
    if (r.start.ok) toast(t('admin.ctl_started', { name }), 'success');
    else toast(t('admin.ctl_start_failed', { name, why: startText(r.start, t, names) }), 'error');
  }, [t, toast, names]);
}

/** A channel's last start attempts, newest first: when, where, how it went – the server's own words on hover. */
export function StartHistory({ id, names }: { id: number; names?: Map<number, string> }) {
  const { t } = useI18n();
  const starts = useStreamStarts(id);
  const list = starts.data ?? [];
  if (!list.length) return null;
  return (
    <div className="space-y-1">
      <div className="text-xs font-medium text-text-2">{t('admin.ed_starts')}</div>
      <ul className="space-y-1 text-xs">
        {list.map((a) => (
          <li key={`${a.server}-${a.since}`} className="flex flex-wrap items-baseline gap-x-2" title={a.detail || undefined}>
            <span className="shrink-0 tabular-nums text-muted">{dateTime(a.at)}</span>
            <span className="shrink-0 font-medium">{startServer(a.server, t, names, a.server_name)}</span>
            <span className={a.ok ? 'text-success' : a.cleared ? 'text-text-2' : 'text-danger'}>{startReason(a, t, true)}</span>
            {(a.repeats ?? 1) > 1 && <Badge tone="neutral">{t('admin.ed_starts_repeats', { n: a.repeats ?? 1, since: dateTime(a.since) })}</Badge>}
            {a.cleared && <Badge tone="neutral">{t('admin.ed_starts_cleared')}</Badge>}
            {a.detail && <span className="w-full break-words text-muted">{a.detail}</span>}
          </li>
        ))}
      </ul>
    </div>
  );
}
