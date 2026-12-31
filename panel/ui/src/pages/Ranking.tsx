import { useState } from 'react';
import { fixed } from '../lib/format';
import { Link } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { ArrowRight, Trophy } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Alert, Badge, Card, CardBody, CardHeader, Segmented, Select, Skeleton, EmptyState } from '../components/ui';

type Kind = 'live' | 'playout' | 'movie' | 'series';
interface RankRow {
  id: number; name: string; logo: string; slug?: string; minutes: number; peak: number; starts: number;
  enabled: boolean; unique: number; daily: number[];
  minutes_daily?: number[]; // titles: watch minutes per day
}
interface Ranking { kind: Kind; days: number; since: string; rows: RankRow[] }

const isChannel = (k: Kind) => k === 'live' || k === 'playout';
const hours = (m: number, lang: string) => (m >= 600 ? Math.round(m / 60).toLocaleString(lang) : fixed(m / 60, 1));

/** Daily values as a small bar chart (oldest left); the title shows each day. */
function Spark({ values, since, unit }: { values: number[]; since: string; unit: (v: number) => string }) {
  const { t, lang } = useI18n();
  const top = Math.max(1, ...values);
  const w = Math.max(2, Math.floor(84 / Math.max(values.length, 1)) - 1);
  const start = new Date(since + 'T00:00:00');
  return (
    <svg width={values.length * (w + 1)} height={24} className="block" role="img" aria-label={t('admin.rank_per_day')}>
      {values.map((v, i) => {
        const h = v === 0 ? 1 : Math.max(2, Math.round((v / top) * 24));
        const day = new Date(start.getTime() + i * 86400000).toLocaleDateString(lang, { day: '2-digit', month: '2-digit' });
        return (
          <rect key={i} x={i * (w + 1)} y={24 - h} width={w} height={h} rx={1} fill={v === 0 ? 'var(--surface-3)' : 'var(--series-1)'}>
            <title>{`${day}: ${unit(v)}`}</title>
          </rect>
        );
      })}
    </svg>
  );
}

/** Statistics: the most / least watched channels, 24/7 channels, movies and series (titles by plays or by watch time). */
export function ViewingRanking() {
  const { t, lang } = useI18n();
  const [kind, setKind] = useState<Kind>('live');
  const [days, setDays] = useState(7);
  const [order, setOrder] = useState<'top' | 'bottom'>('top');
  const [by, setBy] = useState<'plays' | 'time'>('plays');
  const channel = isChannel(kind);
  const byTime = channel || by === 'time';
  const key = ['statistics-ranking', kind, days, order, channel ? '' : by];
  const q = useQuery({ queryKey: key, queryFn: () => api<Ranking>('GET', `/api/admin/statistics/ranking?kind=${kind}&days=${days}&order=${order}&by=${by}&limit=50`) });
  const rows = q.data?.rows ?? [];
  const valueOf = (r: RankRow) => (byTime ? r.minutes : r.starts);
  const best = Math.max(1, ...rows.map(valueOf));
  const link = (r: RankRow) => (kind === 'playout' ? `/playout/${r.id}` : kind === 'live' ? `/channels/${r.id}` : undefined);
  // The channel's start mode is changed in its editor (Source › on demand).
  return (
    <Card>
      <CardHeader icon={<Trophy />} title={t('admin.rank_title')} description={t(channel ? 'admin.rank_sub_channels' : 'admin.rank_sub_titles')} />
      <CardBody className="space-y-3 border-b border-border">
        <div className="flex flex-wrap items-center gap-2">
          <Segmented<Kind> value={kind} onChange={setKind} options={[
            { value: 'live', label: t('admin.rank_live') }, { value: 'playout', label: t('admin.rank_playout') },
            { value: 'movie', label: t('admin.rank_movies') }, { value: 'series', label: t('admin.rank_series') },
          ]} />
          <Segmented<'top' | 'bottom'> value={order} onChange={setOrder} options={[
            { value: 'top', label: t('admin.rank_most') }, { value: 'bottom', label: t('admin.rank_least') },
          ]} />
          {!channel && (
            <Segmented<'plays' | 'time'> value={by} onChange={setBy} options={[
              { value: 'plays', label: t('admin.rank_by_plays') }, { value: 'time', label: t('admin.rank_by_time') },
            ]} />
          )}
          <Select value={days} onChange={(e) => setDays(Number(e.target.value))} className="w-36!" aria-label={t('admin.rank_period')}>
            {[7, 30, 90].map((d) => <option key={d} value={d}>{t('admin.rank_days', { n: d })}</option>)}
          </Select>
        </div>
        {order === 'bottom' && <p className="text-[13px] text-muted">{t('admin.rank_least_hint')}</p>}
      </CardBody>
      <CardBody className="relative overflow-x-auto p-0">
        {q.isError ? <Alert tone="danger" className="m-5">{(q.error as Error).message}</Alert> : q.isLoading ? <Skeleton className="m-5 h-40" />
          : rows.length === 0 ? <EmptyState title={t('admin.stats_no_viewing')} /> : (
          <table className="w-full min-w-[640px] text-[13px]">
            <thead><tr className="border-b border-border text-left text-xs text-muted">
              <th className="w-10 py-2 pl-5 font-medium">#</th>
              <th className="py-2 font-medium">{t(channel ? 'admin.col_channel' : 'admin.rank_title_col')}</th>
              <th className="py-2 pr-3 text-right font-medium">{t('admin.stats_watch_hours')}</th>
              <th className="py-2 pr-3 text-right font-medium">{t('admin.stats_peak')}</th>
              <th className="py-2 pr-3 text-right font-medium">{t(channel ? 'admin.rank_starts' : 'admin.rank_plays')}</th>
              <th className="py-2 pr-3 text-right font-medium">{t('admin.rank_unique')}</th>
              <th className="py-2 pr-3 font-medium">{t('admin.rank_per_day')}</th>
            </tr></thead>
            <tbody>
              {rows.map((r, i) => {
                const value = valueOf(r);
                const to = link(r);
                const name = <span className={r.enabled ? 'text-text' : 'text-muted line-through'}>{r.name}</span>;
                return (
                  <tr key={r.id} className="border-b border-border last:border-0">
                    <td className="py-2 pl-5 text-muted tabular">{i + 1}</td>
                    <td className="py-2">
                      <div className="flex items-center gap-2.5">
                        <span className={`flex shrink-0 items-center justify-center overflow-hidden rounded bg-surface-2 ${channel ? 'size-7' : 'h-9 w-6'}`}>{r.logo && <img src={r.logo} alt="" className={`size-full ${channel ? 'object-contain' : 'object-cover'}`} loading="lazy" />}</span>
                        <div className="min-w-0 flex-1">
                          <div className="truncate font-medium">{to ? <Link to={to} className="hover:underline">{name}</Link> : name}</div>
                          <div className="mt-1 h-1 rounded-full bg-surface-3"><div className="h-full rounded-full" style={{ width: `${(value / best) * 100}%`, background: 'var(--series-1)' }} /></div>
                        </div>
                      </div>
                    </td>
                    <td className={`py-2 pr-3 text-right tabular ${byTime ? 'text-text' : 'text-text-2'}`}>{`${hours(r.minutes, lang)} h`}</td>
                    <td className="py-2 pr-3 text-right tabular text-text-2">{r.peak}</td>
                    <td className={`py-2 pr-3 text-right tabular ${byTime ? 'text-text-2' : 'text-text'}`}>{r.starts.toLocaleString(lang)}</td>
                    <td className="py-2 pr-3 text-right tabular text-text-2">{r.unique.toLocaleString(lang)}</td>
                    <td className="py-2 pr-3"><Spark values={channel ? r.daily : byTime ? (r.minutes_daily ?? r.daily.map(() => 0)) : r.daily} since={q.data!.since}
                      unit={(v) => (byTime ? `${hours(v, lang)} h` : `${v}×`)} /></td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </CardBody>
    </Card>
  );
}

type Group = 'live' | 'playout' | 'vod';

/** Dashboard: the most watched streams of the last 7 days – Live | Custom Channels | VOD
 *  (movies and series together). Groups without content are left out. */
export function MostWatched({ hasPlayout, hasVOD }: { hasPlayout: boolean; hasVOD: boolean }) {
  const { t, lang } = useI18n();
  const [pick, setPick] = useState<Group>('live');
  const groups: { value: Group; label: string }[] = [{ value: 'live', label: t('admin.rank_live') }];
  if (hasPlayout) groups.push({ value: 'playout', label: t('admin.nav_playout') });
  if (hasVOD) groups.push({ value: 'vod', label: 'VOD' });
  const group = groups.some((g) => g.value === pick) ? pick : 'live';
  const fetch = (kind: Kind) => api<Ranking>('GET', `/api/admin/statistics/ranking?kind=${kind}&days=7&order=top&limit=10`);
  const q = useQuery({
    queryKey: ['dashboard-most-watched', group],
    queryFn: async () => {
      if (group !== 'vod') return fetch(group);
      const [m, s] = await Promise.all([fetch('movie'), fetch('series')]);
      const rows = [...m.rows.map((r) => ({ ...r, vodKind: 'movie' as const })), ...s.rows.map((r) => ({ ...r, vodKind: 'series' as const }))]
        .sort((a, b) => b.starts - a.starts).slice(0, 10);
      return { ...m, rows } as Ranking;
    },
    refetchInterval: 60000,
  });
  const rows = (q.data?.rows ?? []) as (RankRow & { vodKind?: 'movie' | 'series' })[];
  const channel = group !== 'vod';
  const best = Math.max(1, ...rows.map((r) => (channel ? r.minutes : r.starts)));
  const link = (r: RankRow) => (group === 'playout' ? `/playout/${r.id}` : group === 'live' ? `/channels/${r.id}` : `/vod/${r.id}`);
  return (
    <Card>
      <CardHeader icon={<Trophy />} title={t('admin.most_watched_streams')} description={t('admin.rank_days', { n: 7 })}
        actions={<Link to="/statistics" className="inline-flex items-center gap-1 text-[13px] font-medium text-primary hover:underline">{t('admin.view_all')}<ArrowRight className="size-3.5" /></Link>} />
      {groups.length > 1 && (
        <CardBody className="border-b border-border py-3">
          <Segmented<Group> value={group} onChange={setPick} size="sm" options={groups} />
        </CardBody>
      )}
      <CardBody className="p-0">
        {q.isError ? <Alert tone="danger" className="m-5">{(q.error as Error).message}</Alert> : q.isLoading ? <Skeleton className="m-5 h-40" />
          : rows.length === 0 ? <EmptyState title={t('admin.stats_no_viewing')} /> : (
          <table className="w-full text-[13px]">
            <thead><tr className="border-b border-border text-left text-xs text-muted">
              <th className="w-8 py-2 pl-5 font-medium">#</th>
              <th className="py-2 font-medium">{t(channel ? 'admin.col_channel' : 'admin.rank_title_col')}</th>
              <th className="py-2 pr-3 text-right font-medium">{t(channel ? 'admin.stats_watch_hours' : 'admin.rank_plays')}</th>
              <th className="hidden py-2 pr-3 text-right font-medium sm:table-cell">{t('admin.rank_unique')}</th>
              <th className="hidden py-2 pr-5 font-medium md:table-cell">{t('admin.rank_per_day')}</th>
            </tr></thead>
            <tbody>
              {rows.map((r, i) => {
                const value = channel ? r.minutes : r.starts;
                return (
                  <tr key={`${r.vodKind ?? group}-${r.id}`} className="border-b border-border last:border-0">
                    <td className="py-2 pl-5 text-muted tabular">{i + 1}</td>
                    <td className="py-2">
                      <div className="flex items-center gap-2.5">
                        <span className={`flex shrink-0 items-center justify-center overflow-hidden rounded bg-surface-2 ${channel ? 'size-7' : 'h-9 w-6'}`}>{r.logo && <img src={r.logo} alt="" className={`size-full ${channel ? 'object-contain' : 'object-cover'}`} loading="lazy" />}</span>
                        <div className="min-w-0 flex-1">
                          <div className="flex items-center gap-2">
                            <Link to={link(r)} className={`truncate font-medium hover:underline ${r.enabled ? 'text-text' : 'text-muted line-through'}`}>{r.name}</Link>
                            {r.vodKind && <Badge>{t(r.vodKind === 'movie' ? 'admin.rank_movies' : 'admin.rank_series')}</Badge>}
                          </div>
                          <div className="mt-1 h-1 rounded-full bg-surface-3"><div className="h-full rounded-full" style={{ width: `${(value / best) * 100}%`, background: 'var(--series-1)' }} /></div>
                        </div>
                      </div>
                    </td>
                    <td className="py-2 pr-3 text-right tabular text-text">{channel ? `${hours(r.minutes, lang)} h` : r.starts.toLocaleString(lang)}</td>
                    <td className="hidden py-2 pr-3 text-right tabular text-text-2 sm:table-cell">{r.unique.toLocaleString(lang)}</td>
                    <td className="hidden py-2 pr-5 md:table-cell"><Spark values={r.daily} since={q.data!.since} unit={(v) => (channel ? `${hours(v, lang)} h` : `${v}×`)} /></td>
                  </tr>
                );
              })}
            </tbody>
          </table>
        )}
      </CardBody>
    </Card>
  );
}
