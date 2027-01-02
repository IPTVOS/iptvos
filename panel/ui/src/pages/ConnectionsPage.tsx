import { lazy, Suspense, useMemo, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { Activity, Clapperboard, Fingerprint, Globe, Network, Radio, Server, Tv, Unplug, Users, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { contains } from '../lib/listState';
import { useAuth } from '../lib/auth';
import { StreamViewers } from './StreamViewers';
import { LiveControl } from './ServerVitals';
import { QualityCell, QualitySummaryCard } from './ConnectionQuality';
import { useConnections, useKick, useStreams } from '../lib/queries';
import { fmtBytes, fmtRelative, shortUA, dateTime } from '../lib/format';
import { countryName, flag } from '../lib/countries';
import type { Connection } from '../lib/types';
import { Badge, Button, Card, CardBody, CardHeader, DataTable, EmptyState, PageHeader, SearchInput, Segmented, ShareBar, StatCard, Toolbar, useConfirm, useToast, type Column } from '../components/ui';
import { NotPreferred } from './LineDelivery';

// The map (country outlines) loads with the page, not with the panel.
const ViewerMap = lazy(() => import('./ViewerMap'));

type KindFilter = 'all' | 'live' | 'movie' | 'episode';
const kindOf = (c: Connection) => c.kind ?? 'live';
/** A channel connection's name (the slug when the channel is gone). */
const channelName = (c: Connection) => c.stream_name || c.stream;

/**
 * What a viewer watches: a channel (its name, the slug as its tooltip) or a library title with its kind (linked for the team).
 * For the team a channel opens who watches it – the place to fingerprint the channel.
 */
function Watching({ c, link, onChannel }: { c: Connection; link: boolean; onChannel?: () => void }) {
  const { t } = useI18n();
  const kind = kindOf(c);
  if (kind === 'live') return (
    <span className="inline-flex items-center gap-1.5">
      <Radio className="size-3.5 shrink-0 text-muted" aria-label={t('admin.conn_kind_live')} />
      {onChannel ? <button type="button" onClick={onChannel} title={`${channelName(c)} (${c.stream}) · ${t('admin.viewers_show')}`} className="max-w-72 truncate rounded text-left text-text-2 underline-offset-2 hover:text-primary hover:underline">{channelName(c)}</button>
        : <span className="max-w-72 truncate text-text-2" title={`${channelName(c)} (${c.stream})`}>{channelName(c)}</span>}
      {c.picture && <span className="shrink-0" title={t('admin.conn_picture_hint')}><Badge tone="neutral">{c.picture}</Badge></span>}
    </span>
  );
  const name = c.stream || `#${c.item_id ?? ''}`;
  return (
    <span className="inline-flex min-w-0 items-center gap-1.5">
      <Badge tone={kind === 'movie' ? 'info' : 'neutral'}>
        {kind === 'movie' ? <Clapperboard className="size-3" /> : <Tv className="size-3" />}{t(kind === 'movie' ? 'admin.conn_kind_movie' : 'admin.conn_kind_episode')}
      </Badge>
      {link && c.item_id ? <Link to={`/vod/${c.item_id}`} className="max-w-72 truncate text-text-2 hover:text-primary hover:underline" title={name}>{name}</Link>
        : <span className="max-w-72 truncate text-text-2" title={name}>{name}</span>}
    </span>
  );
}

type GroupBy = 'none' | 'line' | 'channel' | 'server';
type TopBy = 'channel' | 'server' | 'isp';
/** One row of a grouped view: a line, a channel or title, a server – with its viewers. */
interface Group { key: string; label: string; kind?: Connection['kind']; n: number; ips: number; countries: number; bytes: number }
/** The URL keys of the list's filters (a filtered view can be shared and survives a reload). */
const FILTERS = ['country', 'stream', 'server', 'user', 'isp'] as const;
type FilterKey = (typeof FILTERS)[number];
const PAGE_SIZES = [25, 50, 100, 250] as const;
const serverKey = (c: Connection) => c.server || '';
const lineKey = (c: Connection) => (c.preview ? 'preview' : String(c.user_id));

/** Connections grouped by `by` (most viewers first, then by name: the order holds while the figures move). */
function groupRows(rows: Connection[], by: Exclude<GroupBy, 'none'> | 'isp', label: (c: Connection) => string): Group[] {
  const m = new Map<string, Group & { ipSet: Set<string>; cSet: Set<string> }>();
  for (const c of rows) {
    const key = by === 'line' ? lineKey(c) : by === 'channel' ? `${kindOf(c)}:${c.stream}` : by === 'server' ? serverKey(c) : c.isp || '';
    let g = m.get(key);
    if (!g) { g = { key, label: label(c), kind: kindOf(c), n: 0, ips: 0, countries: 0, bytes: 0, ipSet: new Set(), cSet: new Set() }; m.set(key, g); }
    g.n++; g.bytes += c.bytes || 0; g.ipSet.add(c.ip); if (c.country) g.cSet.add(c.country);
  }
  return [...m.values()].map(({ ipSet, cSet, ...g }) => ({ ...g, ips: ipSet.size, countries: cSet.size }))
    .sort((a, b) => b.n - a.n || a.label.localeCompare(b.label));
}

export function ConnectionsPage() {
  const { t, lang } = useI18n();
  const [live, setLive] = useState(true);
  const conns = useConnections(live);
  const kick = useKick();
  const confirm = useConfirm();
  const toast = useToast();
  const { isStaff, canWrite } = useAuth();
  const [sp, setSp] = useSearchParams();
  const set = (patch: Record<string, string>) => setSp((cur) => {
    const n = new URLSearchParams(cur);
    for (const [k, v] of Object.entries(patch)) { if (v) n.set(k, v); else n.delete(k); }
    return n;
  }, { replace: true });
  const q = sp.get('q') ?? '';
  const kind = (['live', 'movie', 'episode'].includes(sp.get('kind') ?? '') ? sp.get('kind') : 'all') as KindFilter;
  const group = (['line', 'channel', 'server'].includes(sp.get('group') ?? '') ? sp.get('group') : 'none') as GroupBy;
  const filters = Object.fromEntries(FILTERS.map((k) => [k, sp.get(k) ?? ''])) as Record<FilterKey, string>;
  const per = PAGE_SIZES.includes(Number(sp.get('per')) as (typeof PAGE_SIZES)[number]) ? Number(sp.get('per')) : 50;
  const [topBy, setTopBy] = useState<TopBy>('channel');
  const [viewersOf, setViewersOf] = useState<{ id: number; name: string; stream_slug: string } | null>(null);
  const streams = useStreams(isStaff); // channel links: the channel list is the team's
  const bySlug = useMemo(() => new Map((streams.data ?? []).map((s) => [s.stream_slug, s])), [streams.data]);

  const all = useMemo(() => conns.data ?? [], [conns.data]);
  const viewers = useMemo(() => all.filter((c) => !c.preview), [all]); // admin previews are not viewers
  const serverName = (c: Connection) => c.server || t('admin.servers_main_short');
  const watchName = (c: Connection) => (kindOf(c) === 'live' ? channelName(c) : c.stream || `#${c.item_id ?? ''}`);
  const userName = (c: Connection) => c.username || (c.preview ? t('admin.preview') : t('admin.unknown_user'));

  const rows = useMemo(() => all.filter((c) => (kind === 'all' || kindOf(c) === kind) &&
    (!filters.country || c.country === filters.country) && (!filters.stream || c.stream === filters.stream) &&
    (!filters.server || serverKey(c) === (filters.server === '-' ? '' : filters.server)) && (!filters.user || lineKey(c) === filters.user) &&
    (!filters.isp || (c.isp || '') === filters.isp) &&
    contains(`${c.username} ${c.stream} ${c.stream_name ?? ''} ${c.ip} ${c.isp ?? ''} ${c.server ?? ''}`, q)),
  // eslint-disable-next-line react-hooks/exhaustive-deps
  [all, q, kind, filters.country, filters.stream, filters.server, filters.user, filters.isp]);
  const narrowed = !!q || kind !== 'all' || FILTERS.some((k) => filters[k]);

  const kindCounts = useMemo(() => {
    const m: Record<KindFilter, number> = { all: 0, live: 0, movie: 0, episode: 0 };
    for (const c of all) { m.all++; m[kindOf(c)]++; }
    return m;
  }, [all]);
  // the summary: viewers, lines, what they watch, where they are
  const sum = useMemo(() => {
    const lines = groupRows(viewers.filter((c) => c.user_id > 0), 'line', () => '');
    const watched = groupRows(viewers, 'channel', watchName);
    const countries = new Map<string, number>();
    for (const c of viewers) if (c.country) countries.set(c.country, (countries.get(c.country) ?? 0) + 1);
    const topCountry = [...countries.entries()].sort((a, b) => b[1] - a[1])[0];
    return { lines: lines.length, multi: lines.filter((l) => l.n > 1).length, watched: watched.length, topWatched: watched[0], countries: countries.size, topCountry, live: viewers.filter((c) => kindOf(c) === 'live').length };
  // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [viewers]);
  const perCountry = useMemo(() => {
    const m = new Map<string, number>();
    for (const c of viewers) if (c.country) m.set(c.country, (m.get(c.country) ?? 0) + 1);
    return m;
  }, [viewers]);
  const noCountry = useMemo(() => viewers.filter((c) => !c.country).length, [viewers]);
  const top = useMemo(() => groupRows(viewers, topBy === 'channel' ? 'channel' : topBy === 'server' ? 'server' : 'isp',
    topBy === 'channel' ? watchName : topBy === 'server' ? serverName : (c) => c.isp || t('admin.conn_isp_unknown')).slice(0, 8),
  // eslint-disable-next-line react-hooks/exhaustive-deps
  [viewers, topBy, lang]);
  const pickTop = (g: Group) => {
    if (topBy === 'channel') set({ stream: g.key.slice(g.key.indexOf(':') + 1), group: '' });
    else if (topBy === 'server') set({ server: g.key || '-', group: '' });
    else set({ isp: g.key, group: '' });
  };
  const groups = useMemo(() => (group === 'none' ? [] : groupRows(rows, group, group === 'line' ? userName : group === 'channel' ? watchName : serverName)),
  // eslint-disable-next-line react-hooks/exhaustive-deps
  [rows, group, lang]);
  const openGroup = (g: Group) => {
    if (group === 'line') set({ user: g.key, group: '' });
    else if (group === 'channel') set({ stream: g.key.slice(g.key.indexOf(':') + 1), group: '' });
    else set({ server: g.key || '-', group: '' });
  };

  const disconnect = async (c: Connection) => {
    const ok = await confirm({
      title: t('admin.kick'),
      description: t('admin.confirm_kick', { user: userName(c), channel: watchName(c) }),
      confirmLabel: t('admin.kick'), cancelLabel: t('admin.cancel'), danger: true,
    });
    if (!ok) return;
    try { await kick.mutateAsync(c.id); toast(t('admin.kicked')); } catch (e) { toast((e as Error).message, 'error'); }
  };

  // fixed widths: a refresh, a search or a filter never moves a column (docs/design.md › Tables)
  const columns: Column<Connection>[] = [
    { key: 'user', header: t('admin.col_user'), width: 'w-[14%]', sortValue: (c) => c.username, cell: (c) => (
      <span className="flex min-w-0 items-center gap-1.5 font-medium text-text">
        {c.user_id > 0 && !filters.user ? <button type="button" className="truncate text-left hover:text-primary hover:underline" title={t('admin.conn_only_line')} onClick={() => set({ user: lineKey(c) })}>{userName(c)}</button>
          : <span className="truncate">{userName(c)}</span>}
        {c.fingerprint && <Badge tone="warning"><Fingerprint className="size-3" />{t('admin.fp_badge')}</Badge>}
      </span>
    ) },
    { key: 'channel', header: t('admin.conn_col_watching'), width: 'w-[17%]', sortValue: (c) => `${kindOf(c)} ${watchName(c)}`, cell: (c) => { const s = kindOf(c) === 'live' ? bySlug.get(c.stream) : undefined; return <Watching c={c} link={isStaff} onChannel={s ? () => setViewersOf(s) : undefined} />; } },
    { key: 'server', header: t('admin.col_server'), width: 'w-[10%]', hideBelow: 'md', sortValue: (c) => c.server ?? '', cell: (c) => <><span className="block truncate text-text-2" title={serverName(c)}>{serverName(c)}</span><NotPreferred why={c.not_preferred} /></> },
    { key: 'ip', header: t('admin.col_ip'), width: 'w-[16%]', sortValue: (c) => c.ip, cell: (c) => (
      <div className="min-w-0">
        <div className="tabular truncate text-text-2">{c.country && <span title={countryName(c.country, lang)} className="mr-1.5">{flag(c.country)}</span>}{c.ip}</div>
        {c.isp && <div className="truncate text-xs text-muted" title={c.isp}>{c.isp}</div>}
      </div>
    ) },
    { key: 'client', header: t('admin.col_client'), width: 'w-[9%]', hideBelow: 'lg', cell: (c) => <span className="block truncate text-text-2" title={c.user_agent}>{shortUA(c.user_agent)}</span> },
    { key: 'since', header: t('admin.col_since'), width: 'w-[9%]', hideBelow: 'sm', sortValue: (c) => c.created, cell: (c) => <span className="block truncate text-text-2" title={dateTime(c.created)}>{fmtRelative(c.created, lang)}</span> },
    // how well the viewer's connection keeps up, with the reason in words (poor first when sorted)
    { key: 'quality', header: t('admin.cq_col'), width: 'w-[15%]', sortValue: (c) => (c.quality ? { poor: 0, fair: 1, good: 2 }[c.quality.verdict] : 3), cell: (c) => <QualityCell q={c.quality} /> },
    { key: 'bytes', header: t('admin.col_data'), width: 'w-[9%]', align: 'right', sortValue: (c) => c.bytes, cell: (c) => (
      <div className="min-w-0">
        <div className="tabular">{fmtBytes(c.bytes)}</div>
        {!!c.skips && <div className="tabular truncate text-xs text-warning" title={t('admin.conn_skips_hint', { n: c.skips })}>{t('admin.conn_skips', { n: c.skips })}</div>}
      </div>
    ) },
    {
      key: 'actions', header: <span className="sr-only">{t('admin.actions')}</span>, align: 'right', width: 'w-14',
      cell: (c) => canWrite && <Button size="icon-sm" variant="danger-ghost" icon={<Unplug />} aria-label={`${t('admin.kick')}: ${userName(c)}`} title={t('admin.kick')} onClick={() => disconnect(c)} />,
    },
  ];
  const groupLabel = group === 'line' ? t('admin.col_line') : group === 'channel' ? t('admin.conn_col_watching') : t('admin.col_server');
  const groupColumns: Column<Group>[] = [
    { key: 'name', header: groupLabel, width: 'w-[38%]', sortValue: (g) => g.label, cell: (g) => (
      <span className="flex min-w-0 items-center gap-1.5 font-medium text-text">
        {group === 'channel' && (g.kind === 'live' ? <Radio className="size-3.5 shrink-0 text-muted" /> : g.kind === 'movie' ? <Clapperboard className="size-3.5 shrink-0 text-muted" /> : <Tv className="size-3.5 shrink-0 text-muted" />)}
        <span className="truncate" title={g.label}>{g.label}</span>
      </span>
    ) },
    { key: 'n', header: t('admin.col_viewers'), width: 'w-[24%]', sortValue: (g) => g.n, cell: (g) => (
      <div className="flex items-center gap-3"><span className="tabular w-10 shrink-0 text-right font-medium">{g.n}</span><ShareBar value={g.n} total={rows.length} label={t('admin.conn_share', { name: g.label })} /></div>
    ) },
    { key: 'ips', header: t('admin.conn_col_ips'), width: 'w-[12%]', align: 'right', sortValue: (g) => g.ips, cell: (g) => <span className="tabular">{g.ips}</span> },
    { key: 'countries', header: t('admin.conn_col_countries'), width: 'w-[12%]', align: 'right', hideBelow: 'sm', sortValue: (g) => g.countries, cell: (g) => <span className="tabular">{g.countries}</span> },
    { key: 'bytes', header: t('admin.col_data'), width: 'w-[14%]', align: 'right', hideBelow: 'md', sortValue: (g) => g.bytes, cell: (g) => <span className="tabular">{fmtBytes(g.bytes)}</span> },
  ];
  const chip = (k: FilterKey) => {
    const v = filters[k];
    if (!v) return null;
    const sample = all.find((c) => (k === 'stream' ? c.stream === v : k === 'user' ? lineKey(c) === v : false));
    const text = k === 'country' ? `${flag(v)} ${countryName(v, lang)}` : k === 'server' ? (v === '-' ? t('admin.servers_main_short') : v)
      : k === 'isp' ? v : sample ? (k === 'user' ? userName(sample) : watchName(sample)) : v;
    return <Button key={k} size="sm" variant="ghost" icon={<X />} onClick={() => set({ [k]: '' })} title={t('ui.clear')}>{text}</Button>;
  };

  return (
    <>
      <PageHeader title={t('admin.nav_connections')} description={t('admin.connections_sub')}
        actions={<LiveControl live={live} onToggle={() => setLive((v) => !v)} at={conns.dataUpdatedAt} />} />
      <div className="mb-5 grid grid-cols-2 items-stretch gap-3 sm:gap-5 xl:grid-cols-4">
        <StatCard icon={<Activity />} label={t('admin.col_viewers')} loading={conns.isLoading} value={<span className="tabular">{viewers.length}</span>}
          sub={t('admin.conn_tile_viewers_sub', { live: sum.live, vod: viewers.length - sum.live })} />
        <StatCard icon={<Users />} label={t('admin.conn_tile_lines')} loading={conns.isLoading} value={<span className="tabular">{sum.lines}</span>}
          sub={t('admin.conn_tile_lines_sub', { n: sum.multi })} />
        <StatCard icon={<Radio />} label={t('admin.conn_tile_watched')} loading={conns.isLoading} value={<span className="tabular">{sum.watched}</span>}
          sub={sum.topWatched ? t('admin.conn_tile_top', { name: sum.topWatched.label, n: sum.topWatched.n }) : '–'} />
        <StatCard icon={<Globe />} label={t('admin.conn_tile_countries')} loading={conns.isLoading} value={<span className="tabular">{sum.countries}</span>}
          sub={sum.topCountry ? t('admin.conn_tile_top', { name: countryName(sum.topCountry[0], lang), n: sum.topCountry[1] }) : '–'} />
      </div>
      <div className="mb-5 grid items-stretch gap-5 xl:grid-cols-3">
        <Card className="h-full xl:col-span-2">
          <CardHeader icon={<Globe />} title={t('admin.map_title')} description={t('admin.map_sub')} />
          <CardBody>
            <Suspense fallback={<div className="h-64" />}><ViewerMap counts={perCountry} noCountry={noCountry} selected={filters.country} onSelect={(c) => set({ country: c })} /></Suspense>
          </CardBody>
        </Card>
        <Card className="flex h-full flex-col">
          <CardHeader icon={topBy === 'server' ? <Server /> : topBy === 'isp' ? <Network /> : <Radio />} title={t('admin.conn_top_title')} description={t('admin.conn_top_sub')} />
          <CardBody className="flex flex-1 flex-col gap-4">
            <Segmented<TopBy> size="sm" value={topBy} onChange={setTopBy} options={[
              { value: 'channel', label: t('admin.conn_col_watching') },
              { value: 'server', label: t('admin.col_server') },
              { value: 'isp', label: t('admin.conn_top_networks') },
            ]} />
            {top.length === 0 ? <EmptyState title={t('admin.empty_connections')} /> : (
              <ul className="space-y-1">
                {top.map((g) => (
                  <li key={g.key}>
                    <button type="button" onClick={() => pickTop(g)} className="w-full rounded-md px-2 py-1.5 text-left hover:bg-surface-2" title={t('admin.conn_only_this')}>
                      <span className="flex items-center gap-2 text-sm">
                        <span className="min-w-0 flex-1 truncate text-text" title={g.label}>{g.label}</span>
                        <span className="tabular shrink-0 font-medium text-text">{g.n}</span>
                      </span>
                      <ShareBar className="mt-1" value={g.n} total={viewers.length} label={t('admin.conn_share', { name: g.label })} />
                    </button>
                  </li>
                ))}
              </ul>
            )}
          </CardBody>
        </Card>
      </div>
      {isStaff && <QualitySummaryCard live={live} onServer={(name) => set({ server: all.some((c) => c.server === name) ? name : '-', group: '' })} onNetwork={(name) => set({ isp: name, group: '' })} />}
      <Card>
        <Toolbar>
          <span className="tabular text-sm text-muted">{t('admin.n_viewers', { n: narrowed ? rows.length : all.length })}</span>
          {(kindCounts.movie > 0 || kindCounts.episode > 0 || kind !== 'all') && (
            <Segmented<KindFilter> size="sm" value={kind} onChange={(v) => set({ kind: v === 'all' ? '' : v })} options={[
              { value: 'all', label: t('admin.filter_all'), count: kindCounts.all },
              { value: 'live', label: t('admin.rank_live'), count: kindCounts.live },
              { value: 'movie', label: t('admin.rank_movies'), count: kindCounts.movie },
              { value: 'episode', label: t('admin.rank_series'), count: kindCounts.episode },
            ]} />
          )}
          <Segmented<GroupBy> size="sm" value={group} onChange={(v) => set({ group: v === 'none' ? '' : v })} options={[
            { value: 'none', label: t('admin.conn_group_none') },
            { value: 'line', label: t('admin.conn_group_line') },
            { value: 'channel', label: t('admin.conn_group_channel') },
            { value: 'server', label: t('admin.conn_group_server') },
          ]} />
          {FILTERS.map(chip)}
          {narrowed && <Button size="sm" variant="ghost" onClick={() => setSp(new URLSearchParams(group === 'none' ? [] : [['group', group]]), { replace: true })}>{t('ui.an_filters_clear')}</Button>}
          <div className="flex-1" />
          <SearchInput value={q} onChange={(v) => set({ q: v })} placeholder={t('admin.search')} />
        </Toolbar>
        {group === 'none' ? (
          <DataTable
            rows={conns.data ? rows : undefined}
            columns={columns}
            rowKey={(c) => c.id}
            loading={conns.isLoading}
            fixed stickyHeader dense={all.length > 100}
            pageSize={per} pageSizes={PAGE_SIZES} onPageSize={(n) => set({ per: n === 50 ? '' : String(n) })}
            defaultSort={{ key: 'since', dir: 'desc' }}
            empty={<EmptyState icon={<Activity />} title={narrowed ? t('admin.no_results') : t('admin.empty_connections')} />}
          />
        ) : (
          <DataTable
            rows={conns.data ? groups : undefined}
            columns={groupColumns}
            rowKey={(g) => g.key}
            loading={conns.isLoading}
            fixed stickyHeader
            pageSize={per} pageSizes={PAGE_SIZES} onPageSize={(n) => set({ per: n === 50 ? '' : String(n) })}
            onRowClick={openGroup}
            empty={<EmptyState icon={<Activity />} title={narrowed ? t('admin.no_results') : t('admin.empty_connections')} />}
          />
        )}
      </Card>
      {viewersOf && <StreamViewers stream={viewersOf} onClose={() => setViewersOf(null)} />}
    </>
  );
}
