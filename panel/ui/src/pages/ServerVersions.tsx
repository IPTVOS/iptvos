import { Link } from 'react-router';
import { useQueryClient } from '@tanstack/react-query';
import { CheckCircle2, TriangleAlert } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useSaveSettings } from '../lib/queries';
import { Badge, Switch, useToastError, type Tone } from '../components/ui';

// Maintenance › Updates: the servers' versions against the panel's and the load balancers' own updates after the
// panel's (#181; panel/internal/streamlink/agentupdate.go).

export interface AgentUpdate {
  server_id: number; name: string; from: string; state: 'waiting' | 'updating' | 'updated' | 'skipped' | 'failed';
  reason?: string; detail?: string; at: string;
}
export interface ServerVersion { id: number; name: string; role: 'main' | 'lb' | 'proxy'; version: string; connected: boolean; behind: boolean }
export interface Rollout {
  target: string; auto: boolean; running: boolean; started?: string; updates: AgentUpdate[]; servers: ServerVersion[]; total: number; current: number;
}

const stateTone: Record<AgentUpdate['state'], Tone> = { waiting: 'neutral', updating: 'info', updated: 'success', skipped: 'warning', failed: 'danger' };

/** "3 of 4 servers are on 2.1.0", the servers behind with their state, and the switch for the automatic updates. */
export function ServerVersions({ r }: { r: Rollout }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const save = useSaveSettings();
  const toastError = useToastError();
  if (!r.target || r.total === 0) return null;
  const behind = r.servers.filter((s) => s.behind || !s.version);
  const upd = new Map(r.updates.map((u) => [u.server_id, u]));
  const toggle = (on: boolean) => save.mutate({ auto_update_agents: on }, {
    onSuccess: () => qc.invalidateQueries({ queryKey: ['updates'] }), onError: (e) => toastError(e),
  });
  return (
    <div className="space-y-3 rounded-lg border border-border p-4">
      <p className="flex items-center gap-2 text-sm font-medium text-text">
        {behind.length === 0 ? <CheckCircle2 aria-hidden className="size-4 text-success" /> : <TriangleAlert aria-hidden className="size-4 text-warning" />}
        {behind.length === 0 ? t('admin.updp_srv_all', { v: r.target, n: r.total }) : t('admin.updp_srv_some', { n: r.current, total: r.total, v: r.target })}
      </p>
      {behind.length > 0 && (
        <ul className="space-y-1.5 text-[13px]">
          {behind.map((s) => {
            const u = upd.get(s.id);
            return (
              <li key={s.id} className="flex flex-wrap items-center gap-x-2 gap-y-1">
                <Link to={`/servers/${s.id}`} className="font-medium text-text hover:text-primary hover:underline">{s.name}</Link>
                <span className="font-mono text-xs text-text-2">{s.version || '–'}</span>
                {u ? <Badge tone={stateTone[u.state]}>{t(`admin.updp_lb_${u.state}`)}</Badge>
                  : s.role === 'main' ? <Badge tone="warning">{t('admin.updp_lb_main')}</Badge> : null}
                {u?.reason && <span className="text-text-2">{t(`admin.srv_upd_reason_${u.reason}`)}</span>}
              </li>
            );
          })}
        </ul>
      )}
      <Switch checked={r.auto} disabled={save.isPending} onChange={toggle} label={t('admin.updp_auto_agents')} description={t('admin.updp_auto_agents_desc')} />
    </div>
  );
}
