import { useEffect, useState, type ReactNode } from 'react';
import { Link, useNavigate, useSearchParams } from 'react-router';
import { keepPreviousData, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Cable, ChartLine, CircleCheck, HardDrive, History, Megaphone, Network, Radar, ScanSearch } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fmtRelative } from '../lib/format';
import { countryName, flag } from '../lib/countries';
import {
  networkName, reachShare, reachTone, verdictKey,
  type ReachChecks, type ReachFinding, type ReachHistory, type ReachNetwork, type ReachNetworks, type ReachOverview, type ReachServer, type ReachState,
} from '../lib/reach';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, DataTable, actionsColumn, EmptyState, Menu, Modal, PageHeader, SearchInput, Select, Toolbar, buttonClass, useToastError,
  type Column, type MenuItem,
} from '../components/ui';
import { StackedAreaChart } from '../components/charts/StackedAreaChart';
import { StatusNotes, type NoteSubject } from './ReachNotes';

// Monitor › Reach (internal/streamlink/reach*.go): which networks' viewers
// arrive at which stream servers, the networks that do not, and where the
// trouble is as far as the panel and the other servers can see it. The page
// only shows: nothing on it changes where viewers go.

const HOURS = [1, 24, 168, 720];
const OVERVIEW = ['reach-overview'];

/** "97 %" with the numbers on hover; "–" without lines. */
function Share({ arrived, sent }: { arrived: number; sent: number }) {
  const { t, lang } = useI18n();
  const p = reachShare(arrived, sent);
  return <span className="tabular" title={t('admin.re_others_item', { server: '', arrived: arrived.toLocaleString(lang), sent: sent.toLocaleString(lang) }).trim()}>{p === null ? '–' : `${p} %`}</span>;
}

function NetworkCell({ n }: { n: { asn: number; country: string; network: string } }) {
  const { t, lang } = useI18n();
  if (n.asn === 0 && !n.country) return <span className="text-text-2">{t('admin.re_other_nets')}</span>;
  return (
    <span className="inline-flex max-w-full min-w-0 items-center gap-1.5">
      {n.country && <span title={countryName(n.country, lang)}>{flag(n.country)}</span>}
      <span className="min-w-0">
        <span className="font-medium break-words text-text">{networkName(n)}</span>
        {n.network && <span className="text-[13px] text-muted"> · AS{n.asn}</span>}
      </span>
    </span>
  );
}

/** Where the trouble is, in one sentence, and what else the places saw. */
function Checks({ c, finding }: { c: ReachChecks; finding?: ReachFinding }) {
  const { t, lang } = useI18n();
  const address = c.address || t('admin.re_an_address');
  // "from n other places": the network is the one that does not arrive
  const text = t(verdictKey(c.verdict, finding?.state), { n: c.verdict === 'fine' ? c.fine : c.places.length, fine: c.fine, address, network: finding ? networkName(finding) : '' });
  const places = c.places.map((p) => (p.server === 0 && !p.name ? t('admin.re_panel') : p.name)).join(', ');
  return (
    <div className="space-y-1 text-sm">
      <p className="font-medium text-text">{text}</p>
      {c.differ && c.differ.length > 0 && <p className="break-words text-text-2">{t('admin.re_differ', { names: c.differ.join(', ') })}</p>}
      {c.unknown && c.unknown.length > 0 && <p className="break-words text-text-2">{t('admin.re_unknown_addr', { list: c.unknown.join(', ') })}</p>}
      {c.unused && c.unused.length > 0 && <p className="break-words text-text-2">{t('admin.re_unused', { list: c.unused.join(', ') })}</p>}
      <p className="text-xs text-muted">
        {places && t('admin.re_checked', { when: fmtRelative(c.at, lang), places })}
        {c.silent && c.silent.length > 0 && ` ${t('admin.re_silent', { list: c.silent.join(', ') })}`}
      </p>
    </div>
  );
}

export function ReachPage() {
  const { t, lang } = useI18n();
  const { can } = useAuth();
  const nav = useNavigate();
  const qc = useQueryClient();
  const write = can('servers', 'write');
  const q = useQuery({ queryKey: OVERVIEW, queryFn: () => api<ReachOverview>('GET', '/api/admin/engine/reach/overview'), refetchInterval: 30_000 });
  const d = q.data;
  const [history, setHistory] = useState<HistoryOf | null>(null);
  const [checking, setChecking] = useState<{ id: number; name: string } | null>(null);
  const [note, setNote] = useState<NoteSubject | null>(null);
  const open = (d?.findings ?? []).filter((f) => !f.ended_at);
  const ended = (d?.findings ?? []).filter((f) => f.ended_at);
  const missing = (d?.servers ?? []).filter((s) => !s.follows).map((s) => s.name);
  const seesLines = can('lines', 'read');
  const linesOf = (f: ReachFinding) => `/lines?reach=${f.id}`;

  const servers: Column<ReachServer>[] = [
    { key: 'name', header: t('admin.re_col_server'), cell: (s) => <Link to={`/servers/${s.id}`} className="font-medium text-primary hover:underline">{s.name}</Link> },
    { key: 'sent', header: t('admin.re_col_sent'), align: 'right', cell: (s) => <span className="tabular">{s.sent.toLocaleString(lang)}</span> },
    { key: 'arrived', header: t('admin.re_col_arrived'), align: 'right', cell: (s) => <Share arrived={s.arrived} sent={s.sent} /> },
    { key: 'usual', header: t('admin.re_col_usual'), align: 'right', cell: (s) => <Share arrived={s.usual_arrived} sent={s.usual_sent} /> },
    { key: 'state', header: t('admin.re_col_state'), cell: (s) => (s.follows ? <StateBadge s={s.state} /> : <span className="text-[13px] text-muted">{t('admin.re_state_off')}</span>) },
    actionsColumn(t('admin.actions'), (s) => write && <Menu label={t('admin.actions')} items={[{ label: t('admin.re_check'), icon: <ScanSearch />, onSelect: () => setChecking(s) }]} />),
  ];
  const earlier: Column<ReachFinding>[] = [
    { key: 'net', header: t('admin.re_col_network'), cell: (f) => <NetworkCell n={f} /> },
    { key: 'server', header: t('admin.re_col_server'), cell: (f) => f.server },
    { key: 'time', header: t('admin.re_col_time'), cell: (f) => <span className="text-[13px] text-text-2">{dateTime(f.since)} – {dateTime(f.ended_at)}</span> },
    { key: 'end', header: t('admin.re_col_end'), cell: (f) => t(`admin.re_end_${f.ended_why}`) },
    actionsColumn(t('admin.actions'), (f) => <Menu label={t('admin.actions')} items={[{ label: t('admin.re_history'), icon: <ChartLine />, onSelect: () => setHistory(f) }]} />),
  ];

  return (
    <>
      <PageHeader title={t('admin.nav_reach')} description={t('admin.re_sub')} help={t('admin.re_help')} helpLabel={t('admin.oi_how')} />
      <div className="space-y-5">
        {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
        {d && !d.on && <Alert tone="info" title={t('admin.re_off_title')} action={can('settings', 'read') && <Link to="/settings#streaming" className={buttonClass({ size: 'sm' })}>{t('admin.re_settings')}</Link>}>{t('admin.re_off')}</Alert>}
        {d && !d.networks_known && <Alert tone="warning">{t('admin.re_no_geo')}</Alert>}
        {missing.length > 0 && <Alert tone="info">{t('admin.re_not_counted', { servers: missing.join(', ') })}</Alert>}

        <Card>
          <CardHeader icon={<Radar />} title={t('admin.re_now')} description={t('admin.re_now_sub')}
            actions={can('settings', 'read') && <Link to="/events?view=alerts" className="text-[13px] font-medium text-primary hover:underline">{t('admin.ev_tab_alerts')}</Link>} />
          {open.length === 0 ? <EmptyState icon={<CircleCheck />} title={t('admin.re_none')} description={d ? t('admin.re_none_sub', { n: d.judged_from }) : undefined} /> : (
            <ul className="divide-y divide-border">
              {open.map((f) => (
                <li key={f.id} className="space-y-3 px-5 py-4">
                  <div className="flex flex-wrap items-center gap-2">
                    <NetworkCell n={f} />
                    <span className="text-sm text-text-2">{t('admin.re_at', { server: f.server })}</span>
                    <StateBadge s={f.state} />
                  </div>
                  <div className="space-y-1 text-sm text-text-2">
                    <p>
                      <span className="font-medium text-text" title={fmtRelative(f.since, lang)}>{t('admin.re_since', { when: dateTime(f.since) })}</span>{'. '}
                      {t('admin.re_numbers', { arrived: f.arrived, sent: f.sent })}{' '}
                      {t('admin.re_lines', { n: f.more ? t('admin.re_lines_more', { n: f.lines.toLocaleString(lang) }) : f.lines })}
                    </p>
                    <p>{f.others.length > 0 ? t('admin.re_others', { list: f.others.map((o) => t('admin.re_others_item', { server: o.name, arrived: o.arrived, sent: o.sent })).join(', ') }) : t('admin.re_others_none')}</p>
                  </div>
                  {f.checks ? <Checks c={f.checks} finding={f} /> : <p className="text-sm text-muted">{t('admin.re_checking')}</p>}
                  <div className="flex flex-wrap gap-2">
                    {seesLines && f.lines > 0 && <Button size="sm" icon={<Cable />} onClick={() => nav(linesOf(f))}>{t('admin.re_show_lines')}</Button>}
                    <Button size="sm" icon={<ChartLine />} onClick={() => setHistory(f)}>{t('admin.re_history')}</Button>
                    {write && <Button size="sm" icon={<ScanSearch />} onClick={() => setChecking({ id: f.server_id, name: f.server })}>{t('admin.re_check')}</Button>}
                    {write && <Button size="sm" icon={<Megaphone />} onClick={() => setNote({ ...f, finding_id: f.id })}>{t('admin.re_note')}</Button>}
                  </div>
                </li>
              ))}
            </ul>
          )}
        </Card>

        <Card>
          <CardHeader icon={<HardDrive />} title={t('admin.re_servers')} description={t('admin.re_servers_sub')} />
          <DataTable rows={d?.servers} loading={q.isLoading} columns={servers} rowKey={(s) => s.id} empty={<EmptyState icon={<HardDrive />} title={t('admin.re_servers_none')} />} />
        </Card>

        <Networks servers={d?.servers ?? []} write={write} onHistory={setHistory} onNote={setNote} />

        <StatusNotes edit={note} onEdit={setNote} write={write} />

        <Card>
          <CardHeader icon={<History />} title={t('admin.re_ended')} description={t('admin.re_ended_sub')} />
          <DataTable rows={d ? ended : undefined} loading={q.isLoading} columns={earlier} rowKey={(f) => f.id} pageSize={10} empty={<EmptyState icon={<History />} title={t('admin.re_ended_none')} />} />
        </Card>
      </div>
      {history && <HistoryModal of={history} onClose={() => setHistory(null)} />}
      {checking && <CheckModal server={checking} onClose={() => { setChecking(null); qc.invalidateQueries({ queryKey: OVERVIEW }); }} />}
    </>
  );
}

function StateBadge({ s }: { s: ReachState }) {
  const { t } = useI18n();
  return s ? <Badge tone={reachTone(s)} dot>{t(`admin.re_state_${s}`)}</Badge> : <span className="text-[13px] text-muted">{t('admin.re_state_few')}</span>;
}

type HistoryOf = { server_id: number; server: string; asn: number; country: string; network: string };

/** The table network × server, with its filters in the address. */
function Networks({ servers, write, onHistory, onNote }: { servers: ReachServer[]; write: boolean; onHistory: (n: HistoryOf) => void; onNote: (n: NoteSubject) => void }) {
  const { t, lang } = useI18n();
  const [sp, setSp] = useSearchParams();
  const hours = HOURS.includes(Number(sp.get('hours'))) ? Number(sp.get('hours')) : 24;
  const server = sp.get('server') ?? '', country = sp.get('country') ?? '', text = sp.get('q') ?? '';
  const set = (k: string, v: string) => setSp((cur) => { const n = new URLSearchParams(cur); if (v) n.set(k, v); else n.delete(k); return n; }, { replace: true });
  const [typed, setTyped] = useState(text);
  useEffect(() => { const h = setTimeout(() => { if (typed !== text) set('q', typed); }, 300); return () => clearTimeout(h); }, [typed]); // eslint-disable-line react-hooks/exhaustive-deps
  const q = useQuery({
    queryKey: ['reach-networks', hours, server, country, text], placeholderData: keepPreviousData, refetchInterval: 60_000,
    queryFn: () => api<ReachNetworks>('GET', `/api/admin/engine/reach/networks?${new URLSearchParams({ hours: String(hours), server, country, q: text })}`),
  });
  const d = q.data;
  const countries = d?.countries ?? [];
  const named = (n: ReachNetwork) => n.asn !== 0;
  const columns: Column<ReachNetwork>[] = [
    { key: 'net', header: t('admin.re_col_network'), cell: (n) => <NetworkCell n={n} /> },
    { key: 'server', header: t('admin.re_col_server'), cell: (n) => n.server },
    { key: 'sent', header: t('admin.re_col_sent'), align: 'right', cell: (n) => <span className="tabular">{n.sent.toLocaleString(lang)}</span> },
    { key: 'arrived', header: t('admin.re_col_arrived'), align: 'right', cell: (n) => <Share arrived={n.arrived} sent={n.sent} /> },
    { key: 'usual', header: t('admin.re_col_usual'), align: 'right', hideBelow: 'md', cell: (n) => <Share arrived={n.usual_arrived} sent={n.usual_sent} /> },
    { key: 'delay', header: t('admin.re_col_delay'), align: 'right', hideBelow: 'lg', cell: (n) => <span className="tabular">{n.arrived > 0 && n.delay_ms > 0 ? `${(n.delay_ms / 1000).toLocaleString(lang, { maximumFractionDigits: 1 })} s` : '–'}</span> },
    { key: 'state', header: t('admin.re_col_state'), cell: (n) => (n.state ? <StateBadge s={n.state} /> : <span className="text-muted">–</span>) },
    actionsColumn(t('admin.actions'), (n) => {
      const items: MenuItem[] = [
        { label: t('admin.re_history'), icon: <ChartLine />, onSelect: () => onHistory(n) },
        ...(write && named(n) ? [{ label: t('admin.re_note'), icon: <Megaphone />, onSelect: () => onNote({ ...n, finding_id: null }) }] : []),
      ];
      return <Menu label={t('admin.actions')} items={items} />;
    }),
  ];
  return (
    <Card>
      <CardHeader icon={<Network />} title={t('admin.re_networks')} description={t('admin.re_networks_sub')} />
      <Toolbar>
        <SearchInput value={typed} onChange={setTyped} placeholder={t('admin.re_search')} className="w-full sm:w-64" />
        <Select value={server} onChange={(e) => set('server', e.target.value)} aria-label={t('admin.re_col_server')} className="w-full sm:w-48">
          <option value="">{t('admin.re_all_servers')}</option>
          {servers.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
        </Select>
        <Select value={country} onChange={(e) => set('country', e.target.value)} aria-label={t('admin.re_all_countries')} className="w-full sm:w-48">
          <option value="">{t('admin.re_all_countries')}</option>
          {[...new Set([...countries, ...(country ? [country] : [])])].map((c) => <option key={c} value={c}>{countryName(c, lang)}</option>)}
        </Select>
        <Select value={hours} onChange={(e) => set('hours', e.target.value === '24' ? '' : e.target.value)} aria-label={t('admin.rf_time')} className="w-full sm:w-44">
          {HOURS.map((h) => <option key={h} value={h}>{t(`admin.rf_hours_${h}`)}</option>)}
        </Select>
      </Toolbar>
      {q.isError && <CardBody><Alert tone="danger">{(q.error as Error).message}</Alert></CardBody>}
      <DataTable rows={d?.rows} loading={q.isLoading} columns={columns} rowKey={(n) => `${n.server_id}|${n.asn}|${n.country}`} empty={<EmptyState icon={<Network />} title={t('admin.re_empty')} />} />
      {d?.more && <p className="border-t border-border px-5 py-3 text-xs text-muted">{t('admin.re_more', { n: d.rows.length })}</p>}
    </Card>
  );
}

/** How a network arrived at a server over time. */
function HistoryModal({ of, onClose }: { of: HistoryOf; onClose: () => void }) {
  const { t, lang } = useI18n();
  const [hours, setHours] = useState(24);
  const q = useQuery({
    queryKey: ['reach-history', of.server_id, of.asn, of.country, hours], placeholderData: keepPreviousData,
    queryFn: () => api<ReachHistory>('GET', `/api/admin/engine/reach/history?${new URLSearchParams({ hours: String(hours), server: String(of.server_id), asn: String(of.asn), country: of.country })}`),
  });
  const name = of.asn === 0 && !of.country ? t('admin.re_other_nets') : networkName(of);
  const points = q.data?.points ?? [];
  const drawn = points.some((p) => p.sent > 0);
  const num = (v: number) => Math.round(v).toLocaleString(lang);
  const when = (ts: number, exact?: boolean) => new Date(ts).toLocaleString(lang, hours <= 24 && !exact ? { hour: '2-digit', minute: '2-digit' } : hours <= 24 || exact ? { day: 'numeric', month: 'short', hour: '2-digit', minute: '2-digit' } : { day: 'numeric', month: 'short' });
  return (
    <Modal open onClose={onClose} width={760} title={name} description={t('admin.re_at', { server: of.server })}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      <div className="space-y-4">
        <Select value={hours} onChange={(e) => setHours(Number(e.target.value))} aria-label={t('admin.rf_time')} className="w-full sm:w-48">
          {HOURS.filter((h) => h > 1).map((h) => <option key={h} value={h}>{t(`admin.rf_hours_${h}`)}</option>)}
        </Select>
        {q.isError ? <Alert tone="danger">{(q.error as Error).message}</Alert> : (
          <StackedAreaChart data={drawn ? points.map((p) => ({ t: new Date(p.t).getTime(), values: { arrived: p.arrived, lost: p.sent - p.arrived } })) : []}
            series={[{ key: 'arrived', label: t('admin.re_col_arrived'), color: 'var(--success)' }, { key: 'lost', label: t('admin.re_hist_lost'), color: 'var(--danger)' }]}
            format={num} axisFormat={(v) => v.toLocaleString(lang, { maximumFractionDigits: 1 })} formatTime={when} totalLabel={t('admin.re_col_sent')}
            ariaLabel={`${name}: ${t('admin.re_col_arrived')}, ${t('admin.re_hist_lost')}`} emptyLabel={q.isLoading ? '' : t('admin.re_hist_few')} />
        )}
      </div>
    </Modal>
  );
}

/** A look at a server's play addresses, asked for by hand. */
function CheckModal({ server, onClose }: { server: { id: number; name: string }; onClose: () => void }) {
  const { t } = useI18n();
  const toastError = useToastError();
  const run = useMutation({ mutationFn: () => api<ReachChecks>('POST', `/api/admin/engine/reach/servers/${server.id}/check`), onError: toastError });
  useEffect(() => { run.mutate(); }, [server.id]); // eslint-disable-line react-hooks/exhaustive-deps
  let body: ReactNode = <p className="text-sm text-muted">{t('admin.re_checking')}</p>;
  if (run.data) body = <Checks c={run.data} />;
  else if (run.isError) body = <Alert tone="danger">{(run.error as Error).message}</Alert>;
  return (
    <Modal open onClose={onClose} title={t('admin.re_check_title', { server: server.name })} footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      {body}
    </Modal>
  );
}
