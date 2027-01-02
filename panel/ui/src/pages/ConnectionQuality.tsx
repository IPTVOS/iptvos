import { useQuery } from '@tanstack/react-query';
import { Gauge, Network, Server } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import type { ViewQuality } from '../lib/types';
import { Alert, Badge, Card, CardBody, CardHeader, type Tone } from '../components/ui';

// How well each viewer's connection keeps up (streamlink/viewquality.go):
// the verdict with its reason in words in the list, and the summary per
// server and per network that tells one viewer's bad line from a bad server.

const tone: Record<ViewQuality['verdict'], Tone> = { good: 'success', fair: 'warning', poor: 'danger' };

/** The reason of a verdict, in words. */
export function useQualityReason() {
  const { t } = useI18n();
  return (q: ViewQuality): string => {
    switch (q.reason) {
      case 'skips': return t(q.n === 1 ? 'admin.cq_reason_skips_one' : 'admin.cq_reason_skips', { n: q.n ?? 0 });
      case 'behind': return t('admin.cq_reason_behind', { n: q.n ?? 0 });
      case 'rate': return t('admin.cq_reason_rate', { n: q.n ?? 0 });
      case 'segments': return t('admin.cq_reason_segments', { n: q.n ?? 0 });
      default: return t('admin.cq_reason_good');
    }
  };
}

/** The cell of the connection list: the verdict, and why. */
export function QualityCell({ q }: { q?: ViewQuality }) {
  const { t } = useI18n();
  const reason = useQualityReason();
  if (!q?.verdict) return <span className="text-muted" title={t('admin.cq_none_hint')}>–</span>;
  const why = reason(q);
  const facts = [
    q.need_kbps ? t('admin.cq_fact_rate', { sent: q.sent_kbps ?? 0, need: q.need_kbps }) : '',
    q.lag_s ? t('admin.cq_fact_lag', { n: q.lag_s }) : '',
    q.skips ? t('admin.cq_fact_skips', { n: q.skips }) : '',
    q.late || q.missed ? t('admin.cq_fact_segments', { late: q.late ?? 0, missed: q.missed ?? 0 }) : '',
  ].filter(Boolean).join(' · ');
  return (
    <div className="min-w-0" title={facts ? `${why} (${facts})` : why}>
      <Badge tone={tone[q.verdict]}>{t(`admin.cq_${q.verdict}`)}</Badge>
      {q.verdict !== 'good' && <div className="mt-0.5 line-clamp-3 text-xs text-muted">{why}</div>}
    </div>
  );
}

interface Group { server_id?: number; name: string; asn?: number; good: number; fair: number; poor: number; bad: boolean }
interface Summary { servers: Group[]; networks: Group[]; good: number; fair: number; poor: number; judged: boolean }

function Groups({ rows, empty, onPick }: { rows: Group[]; empty: string; onPick?: (g: Group) => void }) {
  const { t } = useI18n();
  if (rows.length === 0) return <p className="text-sm text-muted">{empty}</p>;
  return (
    <ul className="space-y-1">
      {rows.map((g) => (
        <li key={`${g.server_id ?? ''}|${g.asn ?? ''}|${g.name}`}>
          <button type="button" disabled={!onPick} onClick={() => onPick?.(g)} className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 rounded-md px-2 py-1.5 text-left text-sm enabled:hover:bg-surface-2">
            <span className="min-w-0 flex-1 truncate text-text" title={g.name}>{g.name}</span>
            {g.bad && <Badge tone="danger">{t('admin.cq_bad')}</Badge>}
            <span className="tabular shrink-0 text-xs text-text-2">{t('admin.cq_counts', { good: g.good, fair: g.fair, poor: g.poor })}</span>
          </button>
        </li>
      ))}
    </ul>
  );
}

/** The team's summary: per server and per viewer network. */
export function QualitySummaryCard({ live, onServer, onNetwork }: { live: boolean; onServer: (name: string) => void; onNetwork: (name: string) => void }) {
  const { t } = useI18n();
  const q = useQuery({ queryKey: ['connection-quality'], refetchInterval: live ? 10_000 : false, queryFn: () => api<Summary>('GET', '/api/admin/connections/quality') });
  const d = q.data;
  if (q.isError || !d) return null;
  const badServers = d.servers.filter((g) => g.bad), badNets = d.networks.filter((g) => g.bad);
  const total = d.good + d.fair + d.poor;
  return (
    <Card className="mb-5">
      <CardHeader icon={<Gauge />} title={t('admin.cq_title')} description={t('admin.cq_sub')} />
      <CardBody className="space-y-4">
        {total === 0 ? <p className="text-sm text-muted">{t(d.judged ? 'admin.cq_empty' : 'admin.cq_not_judged')}. {t('admin.cq_empty_sub')}</p> : (
          <>
            {badServers.length > 0 ? <Alert tone="danger">{t('admin.cq_verdict_server', { names: badServers.map((g) => g.name).join(', ') })}</Alert>
              : badNets.length > 0 ? <Alert tone="warning">{t('admin.cq_verdict_network', { names: badNets.map((g) => g.name).join(', ') })}</Alert>
                : d.poor > 0 ? <Alert tone="info">{t(d.poor === 1 ? 'admin.cq_verdict_viewers_one' : 'admin.cq_verdict_viewers', { n: d.poor, total })}</Alert>
                  : <Alert tone="success">{t('admin.cq_verdict_fine', { total })}</Alert>}
            <div className="grid gap-5 lg:grid-cols-2">
              <div>
                <p className="mb-2 flex items-center gap-1.5 text-xs font-medium text-muted"><Server className="size-3.5" />{t('admin.cq_by_server')}</p>
                <Groups rows={d.servers} empty={t('admin.cq_empty')} onPick={(g) => onServer(g.name)} />
              </div>
              <div>
                <p className="mb-2 flex items-center gap-1.5 text-xs font-medium text-muted"><Network className="size-3.5" />{t('admin.cq_by_network')}</p>
                <Groups rows={d.networks} empty={t('admin.cq_networks_fine')} onPick={(g) => onNetwork(g.name)} />
              </div>
            </div>
          </>
        )}
      </CardBody>
    </Card>
  );
}
