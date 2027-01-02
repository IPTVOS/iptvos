import { isResellerRole } from '../lib/types';
import { parseCredits } from '../lib/credits';
import { useMemo, useRef, useState } from 'react';
import { Link, useSearchParams } from 'react-router';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { Ban, Cable, CheckCircle2, Coins, Link2, Replace, Search, Trash2, Tv, Users, ListChecks } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { contains, useSelection } from '../lib/listState';
import { fmtDate, fmtRelative, isExpired } from '../lib/format';
import { fromFirstUse, waitingDays } from '../lib/lineStart';
import { useAccounts, useCategories, usePackages, useProviders, useStreams, useUsers } from '../lib/queries';
import type { Admin, Stream, User } from '../lib/types';
import { BulkActions } from './BulkActions';
import { useEngineLists, useEngineServers } from './ChannelEngineServers';
import { isCreated, Logo } from './ChannelsPage';
import {
  Alert, Badge, BulkBar, Button, Card, CardBody, CardGrid, CardHeader, Checkbox, DataTable, Field, Input, PageHeader, SearchInput, Select, Tabs, Toolbar,
  useConfirm, useToast, type Column,
} from '../components/ui';
import { MatchBar } from '../components/MatchBar';

type Tab = 'streams' | 'lines' | 'resellers' | 'replace' | 'links';

/** Mass edit: pick many streams, lines or resellers by filters and change them at once; plus tools. */
export function MassEditPage() {
  const { t } = useI18n();
  const { can } = useAuth();
  const [params, setParams] = useSearchParams();
  const items = [
    ...(can('channels', 'write') ? [{ value: 'streams' as Tab, label: t('admin.mass_streams'), icon: <Tv /> }] : []),
    ...(can('lines', 'write') ? [{ value: 'lines' as Tab, label: t('admin.nav_lines'), icon: <Cable /> }] : []),
    ...(can('accounts', 'write') ? [{ value: 'resellers' as Tab, label: t('admin.nav_resellers'), icon: <Users /> }] : []),
    ...(can('channels', 'write') ? [{ value: 'replace' as Tab, label: t('admin.mass_replace'), icon: <Replace /> }] : []),
    ...(can('lines', 'read') ? [{ value: 'links' as Tab, label: t('admin.mass_links'), icon: <Link2 /> }] : []),
  ];
  const tab = (items.find((i) => i.value === params.get('tab'))?.value ?? items[0]?.value) as Tab | undefined;
  return (
    <>
      <PageHeader title={t('admin.nav_mass_edit')} description={t('admin.mass_sub')} />
      <Tabs<Tab> value={tab ?? 'streams'} onChange={(v) => setParams({ tab: v }, { replace: true })} items={items} className="mb-4" />
      {tab === 'streams' && <StreamsTab />}
      {tab === 'lines' && <LinesTab />}
      {tab === 'resellers' && <ResellersTab />}
      {tab === 'replace' && <ReplaceTab />}
      {tab === 'links' && <LinksTab />}
    </>
  );
}


// ---- streams ---------------------------------------------------------------------------

function StreamsTab() {
  const { t } = useI18n();
  const streams = useStreams();
  const cats = useCategories();
  const providers = useProviders();
  const [type, setType] = useState('all');
  const [cat, setCat] = useState(0);
  const [prov, setProv] = useState(0);
  const [state, setState] = useState('all');
  const [server, setServer] = useState(0); // a stream server's id; -1: channels without a server
  const engineServers = useEngineServers();
  const lists = useEngineLists();
  const [name, setName] = useState('');
  const [src, setSrc] = useState('');
  const { setSelected, selection, ids: selectedIds, clear: clearSelection, select, count } = useSelection();
  const catNames = useMemo(() => new Map((cats.data ?? []).map((c) => [c.id, c.name])), [cats.data]);
  // VOD streams split by their category: films (vod categories) and series (series categories)
  const catTypes = useMemo(() => new Map((cats.data ?? []).map((c) => [c.id, c.category_type])), [cats.data]);
  const vodKind = (s: Stream) => (s.category_ids.some((id) => catTypes.get(id) === 'series') ? 'vod_series' : 'vod_movie');
  const typeOf = (s: Stream) => (isCreated(s) ? 'created' : s.stream_type === 'vod' ? vodKind(s) : 'live');
  const rows = useMemo(() => (streams.data ?? []).filter((s) =>
    (type === 'all' || (type === 'vod' ? s.stream_type === 'vod' && !isCreated(s) : typeOf(s) === type)) &&
    (!cat || s.category_ids.includes(cat)) &&
    (!prov || (prov === -1 ? !s.provider_id : s.provider_id === prov)) &&
    (state === 'all' || (state === 'enabled') === s.enabled) &&
    // the servers of a channel's own list; only live channels have one
    (!server || !lists || (s.stream_type === 'live' && (server === -1 ? !lists.get(s.id)?.length : !!lists.get(s.id)?.includes(server)))) &&
    contains(`${s.name} ${s.stream_slug}`, name) && contains(s.source_url, src)), [streams.data, type, cat, prov, state, server, lists, name, src]);
  const columns: Column<Stream>[] = [
    { key: 'name', header: t('admin.col_name'), sortValue: (s) => s.name, cell: (s) => <span className="flex items-center gap-2"><Logo url={s.logo_url} size={22} /><span className="truncate">{s.name}</span></span> },
    { key: 'type', header: t('admin.col_type'), cell: (s) => <Badge>{isCreated(s) ? t('admin.created_channel') : s.stream_type === 'vod' ? t(vodKind(s) === 'vod_series' ? 'admin.me_type_vod_series' : 'admin.me_type_vod_movies') : t('admin.type_live')}</Badge> },
    { key: 'cat', header: t('admin.col_category'), hideBelow: 'md', cell: (s) => <span className="text-text-2">{catNames.get(s.category_ids[0]) ?? '–'}</span> },
    { key: 'state', header: t('admin.col_status'), cell: (s) => s.enabled ? <Badge tone="success" dot>{t('admin.enabled')}</Badge> : <Badge>{t('admin.disabled_flag')}</Badge> },
  ];
  return (
    <Card>
      <Toolbar>
        <Select value={type} onChange={(e) => { setType(e.target.value); setCat(0); }} className="w-40!" aria-label={t('admin.col_type')}>
          <option value="all">{t('admin.all_types')}</option>
          <option value="live">{t('admin.nav_streams')}</option>
          <option value="vod_movie">{t('admin.me_type_vod_movies')}</option>
          <option value="vod_series">{t('admin.me_type_vod_series')}</option>
          <option value="vod">{t('admin.nav_vod_streams')}</option>
          <option value="created">{t('admin.nav_playout')}</option>
        </Select>
        <Select value={cat} onChange={(e) => setCat(Number(e.target.value))} className="w-48!" aria-label={t('admin.col_category')}>
          <option value={0}>{t('admin.all_categories')}</option>
          {(cats.data ?? []).filter((c) => type === 'all' || type === 'created' ? true
            : type === 'live' ? c.category_type === 'live'
            : type === 'vod_movie' ? c.category_type === 'vod'
            : type === 'vod_series' ? c.category_type === 'series'
            : c.category_type !== 'live').map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
        </Select>
        <Select value={prov} onChange={(e) => setProv(Number(e.target.value))} className="w-44!" aria-label={t('admin.col_provider')}>
          <option value={0}>{t('admin.all_providers')}</option>
          <option value={-1}>{t('admin.own_sources')}</option>
          {(providers.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </Select>
        <Select value={state} onChange={(e) => setState(e.target.value)} className="w-36!" aria-label={t('admin.col_status')}>
          <option value="all">{t('admin.filter_all')}</option>
          <option value="enabled">{t('admin.enabled')}</option>
          <option value="disabled">{t('admin.disabled_flag')}</option>
        </Select>
        {lists && engineServers && engineServers.length > 0 && (
          <Select value={server} onChange={(e) => setServer(Number(e.target.value))} className="w-44!" aria-label={t('admin.col_server')} title={t('admin.mass_server_hint')}>
            <option value={0}>{t('admin.mass_all_servers')}</option>
            {engineServers.map((x) => <option key={x.id} value={x.id}>{x.name}</option>)}
            <option value={-1}>{t('admin.mass_no_server')}</option>
          </Select>
        )}
        <SearchInput value={name} onChange={setName} placeholder={t('admin.mass_name_contains')} />
        <SearchInput value={src} onChange={setSrc} placeholder={t('admin.mass_source_contains')} />
      </Toolbar>
      <MatchBar n={rows.length} selected={count} onAll={() => setSelected(new Set(rows.map((s) => s.id)))} onNone={clearSelection} />
      <DataTable rows={streams.data ? rows : undefined} columns={columns} rowKey={(s) => s.id} loading={streams.isLoading} selection={selection} />
      <BulkActions kind="streams" ids={selectedIds} onClear={clearSelection} onSelect={select}
        encoders={(streams.data ?? []).filter((s) => s.source_url.startsWith('ingest:') && selectedIds.includes(s.id)).length} />
    </Card>
  );
}

// ---- lines ------------------------------------------------------------------------------

function LinesTab() {
  const { t, lang } = useI18n();
  const lines = useUsers({ live: false });
  const packages = usePackages();
  const accounts = useAccounts();
  const [status, setStatus] = useState('all');
  const [kind, setKind] = useState('all');
  const [owner, setOwner] = useState('all');
  const [pkg, setPkg] = useState(0);
  const [days, setDays] = useState('');
  const [q, setQ] = useState('');
  const { setSelected, selection, ids: selectedIds, clear: clearSelection, select, count } = useSelection();
  const stateOf = (u: User) => (u.status !== 'active' ? u.status : isExpired(u.exp_date) ? 'expired' : 'active');
  const rows = useMemo(() => {
    const until = days ? Date.now() + Number(days) * 86_400_000 : 0;
    return (lines.data ?? []).filter((u) =>
      (status === 'all' || stateOf(u) === status) &&
      (kind === 'all' || u.kind === kind) &&
      (owner === 'all' || (owner === 'none' ? u.owner_id === null : String(u.owner_id) === owner)) &&
      (!pkg || u.package_id === pkg) &&
      (!until || (!!u.exp_date && !u.start_hours && new Date(u.exp_date).getTime() <= until && !isExpired(u.exp_date))) &&
      contains(`${u.username} ${u.notes} ${u.customer_email ?? ''} ${(u.macs ?? []).join(' ')}`, q));
  }, [lines.data, status, kind, owner, pkg, days, q]);
  const columns: Column<User>[] = [
    { key: 'user', header: t('admin.col_username'), sortValue: (u) => u.username, cell: (u) => <span className="flex items-center gap-2">{u.kind === 'mag' && <Badge tone="info">MAG</Badge>}<span className="font-medium">{u.username}</span></span> },
    { key: 'status', header: t('admin.col_status'), cell: (u) => <Badge tone={stateOf(u) === 'active' ? (u.start_hours ? 'info' : 'success') : stateOf(u) === 'expired' ? 'warning' : 'neutral'} dot>{t(u.start_hours && stateOf(u) === 'active' ? 'admin.status_unused' : `admin.status_${stateOf(u)}`)}</Badge> },
    { key: 'exp', header: t('admin.col_expires'), sortValue: (u) => u.exp_date ?? '', cell: (u) => u.start_hours && !isExpired(u.exp_date) ? fromFirstUse(waitingDays(u), t) : u.exp_date ? <span title={fmtRelative(u.exp_date, lang)}>{fmtDate(u.exp_date, lang)}</span> : '–' },
    { key: 'owner', header: t('admin.col_owner'), hideBelow: 'md', cell: (u) => <span className="text-text-2">{u.owner_id ? accounts.data?.find((a) => a.id === u.owner_id)?.username ?? '#' + u.owner_id : t('admin.operator')}</span> },
  ];
  return (
    <Card>
      <Toolbar>
        <Select value={status} onChange={(e) => setStatus(e.target.value)} className="w-36!" aria-label={t('admin.col_status')}>
          <option value="all">{t('admin.filter_all')}</option>
          {['active', 'expired', 'disabled', 'banned'].map((s) => <option key={s} value={s}>{t(`admin.status_${s}`)}</option>)}
        </Select>
        <Select value={kind} onChange={(e) => setKind(e.target.value)} className="w-32!" aria-label={t('admin.col_type')}>
          <option value="all">{t('admin.kind_all')}</option>
          <option value="line">{t('admin.kind_line')}</option>
          <option value="mag">MAG</option>
        </Select>
        <Select value={owner} onChange={(e) => setOwner(e.target.value)} className="w-44!" aria-label={t('admin.col_owner')}>
          <option value="all">{t('admin.all_owners')}</option>
          <option value="none">{t('admin.operator')}</option>
          {(accounts.data ?? []).filter((a) => isResellerRole(a.role)).map((a) => <option key={a.id} value={a.id}>{a.username}</option>)}
        </Select>
        <Select value={pkg} onChange={(e) => setPkg(Number(e.target.value))} className="w-44!" aria-label={t('admin.col_package')}>
          <option value={0}>{t('admin.all_packages')}</option>
          {(packages.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </Select>
        <Select value={days} onChange={(e) => setDays(e.target.value)} className="w-48!" aria-label={t('admin.col_expires')}>
          <option value="">{t('admin.mass_any_expiry')}</option>
          {[1, 3, 7, 14, 30].map((d) => <option key={d} value={d}>{t('admin.mass_expires_within', { n: d })}</option>)}
        </Select>
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />
      </Toolbar>
      <MatchBar n={rows.length} selected={count} onAll={() => setSelected(new Set(rows.map((u) => u.id)))} onNone={clearSelection} />
      <DataTable rows={lines.data ? rows : undefined} columns={columns} rowKey={(u) => u.id} loading={lines.isLoading} selection={selection} />
      <BulkActions kind="lines" ids={selectedIds} onClear={clearSelection} onSelect={select} />
    </Card>
  );
}

// ---- resellers ------------------------------------------------------------------------------

function ResellersTab() {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const accounts = useAccounts();
  const [group, setGroup] = useState('all'); // a reseller group's id, or all
  const [state, setState] = useState('all');
  const [q, setQ] = useState('');
  const [credits, setCredits] = useState('10');
  const { selected, setSelected, selection } = useSelection();
  const [busy, setBusy] = useState(false);
  const rows = useMemo(() => (accounts.data ?? []).filter((a) =>
    isResellerRole(a.role) && (group === 'all' || String(a.group_id) === group) &&
    (state === 'all' || (state === 'disabled') === a.disabled) && contains(`${a.username} ${a.email} ${a.company}`, q)), [accounts.data, group, state, q]);
  const groups = useMemo(() => {
    const seen = new Map<number, string>();
    for (const a of accounts.data ?? []) if (isResellerRole(a.role) && a.group_id) seen.set(a.group_id, a.group_name ?? '');
    return [...seen].sort((x, y) => x[1].localeCompare(y[1]));
  }, [accounts.data]);
  // One request per account: the same checks and audit entries as single changes.
  const run = async (label: string, call: (a: Admin) => Promise<unknown>, danger = false) => {
    const list = rows.filter((a) => selected.has(a.id));
    if (!(await confirm({ title: label, description: t('admin.mass_confirm', { n: list.length }), confirmLabel: label, cancelLabel: t('admin.cancel'), danger }))) return;
    setBusy(true);
    let ok = 0;
    const failed: string[] = [];
    const left = new Set<string | number>();
    for (const a of list) {
      try { await call(a); ok++; } catch (e) { failed.push(`${a.username}: ${(e as Error).message}`); left.add(a.id); }
    }
    setBusy(false);
    qc.invalidateQueries({ queryKey: ['accounts'] });
    if (failed.length) toast(`${t('admin.bulk_partial', { ok, failed: failed.length })} – ${failed[0]}`, 'error');
    else toast(t('admin.bulk_done', { n: ok }));
    setSelected(left); // the ones that failed stay selected for another try
  };
  const columns: Column<Admin>[] = [
    { key: 'name', header: t('admin.col_username'), sortValue: (a) => a.username, cell: (a) => <span><span className="font-medium">{a.username}</span><span className="ml-2 text-xs text-muted">{a.email}</span></span> },
    { key: 'role', header: t('admin.reseller_group'), cell: (a) => <Badge>{a.group_name || t(`admin.role_${a.role}`)}</Badge> },
    { key: 'credits', header: t('admin.col_credits'), align: 'right', sortValue: (a) => a.credits, cell: (a) => a.credits.toLocaleString(lang) },
    { key: 'state', header: t('admin.col_status'), cell: (a) => a.disabled ? <Badge tone="danger">{t('admin.status_disabled')}</Badge> : <Badge tone="success" dot>{t('admin.status_active')}</Badge> },
  ];
  const amount = parseCredits(credits) ?? 0; // one decimal place
  const count = rows.filter((a) => selected.has(a.id)).length; // the filter may hide some: only the shown ones are changed
  return (
    <Card>
      <Toolbar>
        <Select value={group} onChange={(e) => setGroup(e.target.value)} className="w-40!" aria-label={t('admin.reseller_group')}>
          <option value="all">{t('admin.filter_all')}</option>
          {groups.map(([id, name]) => <option key={id} value={String(id)}>{name}</option>)}
        </Select>
        <Select value={state} onChange={(e) => setState(e.target.value)} className="w-36!" aria-label={t('admin.col_status')}>
          <option value="all">{t('admin.filter_all')}</option>
          <option value="active">{t('admin.status_active')}</option>
          <option value="disabled">{t('admin.status_disabled')}</option>
        </Select>
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />
      </Toolbar>
      <MatchBar n={rows.length} selected={count} onAll={() => setSelected(new Set(rows.map((a) => a.id)))} onNone={() => setSelected(new Set())} />
      <DataTable rows={accounts.data ? rows : undefined} columns={columns} rowKey={(a) => a.id} loading={accounts.isLoading} selection={selection} />
      {count > 0 && (
        <BulkBar count={count} label={t('admin.bulk_selected', { n: count })} onClear={() => setSelected(new Set())} clearLabel={t('admin.bulk_clear')}>
          <Button size="sm" icon={<CheckCircle2 />} loading={busy} onClick={() => run(t('admin.bulk_activate'), (a) => api('PATCH', `/api/admin/accounts/${a.id}`, { disabled: false }))}>{t('admin.bulk_activate')}</Button>
          <Button size="sm" icon={<Ban />} loading={busy} onClick={() => run(t('admin.bulk_deactivate'), (a) => api('PATCH', `/api/admin/accounts/${a.id}`, { disabled: true }))}>{t('admin.bulk_deactivate')}</Button>
          <span className="flex items-center gap-1">
            <Input value={credits} inputMode="decimal" onChange={(e) => setCredits(e.target.value.replace(/[^0-9.,-]/g, ''))} className="w-20!" aria-label={t('admin.col_credits')} />
            <Button size="sm" icon={<Coins />} loading={busy} disabled={!amount}
              onClick={() => run(t('admin.mass_credits', { n: amount }), (a) => api('POST', `/api/admin/accounts/${a.id}/credits`, { amount, note: t('admin.mass_credits_note') }))}>{t('admin.mass_credits', { n: amount })}</Button>
          </span>
          <Button size="sm" variant="danger" icon={<Trash2 />} loading={busy} onClick={() => run(t('admin.delete'), (a) => api('DELETE', `/api/admin/accounts/${a.id}`), true)}>{t('admin.delete')}</Button>
        </BulkBar>
      )}
    </Card>
  );
}

// ---- replace source URLs -------------------------------------------------------------------

interface ReplaceRequest { find: string; replace: string; stream_type: string; category_id: number; backups: boolean; ignore_case: boolean; provider_id?: number }
interface ReplaceResult { streams: number; backups: number; applied: boolean; restarted: number; samples: { stream_id: number; name: string; before: string; after: string; backup: boolean }[] }

function ReplaceTab() {
  const { t } = useI18n();
  const toast = useToast();
  const confirm = useConfirm();
  const qc = useQueryClient();
  const providers = useProviders();
  const cats = useCategories();
  const [f, setF] = useState({ find: '', replace: '', provider: '', type: '', category: 0, backups: true, ignoreCase: false, restart: false });
  const [result, setResult] = useState<ReplaceResult | null>(null);
  // What the preview was asked for: that is what is applied. A change of the form takes it back, and a preview still on its way with it.
  const asked = useRef<ReplaceRequest | null>(null);
  const run = useMutation({
    mutationFn: ({ req, apply }: { req: ReplaceRequest; apply: boolean }) => api<ReplaceResult>('POST', '/api/admin/streams/replace-url', { ...req, apply, restart: apply && f.restart }),
    onSuccess: (r, { req }) => {
      if (r.applied || asked.current === req) setResult(r);
      if (r.applied) { qc.invalidateQueries({ queryKey: ['streams'] }); toast(t('admin.replace_done', { n: r.streams + r.backups })); }
    },
  });
  const preview = () => {
    const req = {
      find: f.find, replace: f.replace, stream_type: f.type, category_id: f.category, backups: f.backups, ignore_case: f.ignoreCase,
      ...(f.provider !== '' ? { provider_id: Number(f.provider) } : {}),
    };
    asked.current = req;
    run.mutate({ req, apply: false });
  };
  const apply = async () => {
    const req = asked.current;
    if (!result || !req) return;
    if (await confirm({ title: t('admin.replace_confirm_title'), description: t('admin.replace_confirm', { n: result.streams + result.backups, find: req.find, replace: req.replace }), confirmLabel: t('admin.replace_apply'), cancelLabel: t('admin.cancel'), danger: true })) run.mutate({ req, apply: true });
  };
  const set = <K extends keyof typeof f>(k: K, v: (typeof f)[K]) => { setF((x) => ({ ...x, [k]: v })); setResult(null); asked.current = null; };
  return (
    <CardGrid>
      <Card>
        <CardHeader icon={<Replace />} title={t('admin.mass_replace')} description={t('admin.replace_sub')} />
        <CardBody className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.replace_find')}>{(id) => <Input id={id} value={f.find} onChange={(e) => set('find', e.target.value)} placeholder="olddomain.com" className="font-mono" />}</Field>
            <Field label={t('admin.replace_with')}>{(id) => <Input id={id} value={f.replace} onChange={(e) => set('replace', e.target.value)} placeholder="newdomain.com" className="font-mono" />}</Field>
          </div>
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('admin.col_provider')}>
              {(id) => <Select id={id} value={f.provider} onChange={(e) => set('provider', e.target.value)}>
                <option value="">{t('admin.all_providers')}</option>
                <option value="0">{t('admin.own_sources')}</option>
                {(providers.data ?? []).map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
              </Select>}
            </Field>
            <Field label={t('admin.col_type')}>
              {(id) => <Select id={id} value={f.type} onChange={(e) => set('type', e.target.value)}>
                <option value="">{t('admin.all_types')}</option>
                <option value="live">{t('admin.nav_streams')}</option>
                <option value="vod">{t('admin.nav_vod_streams')}</option>
              </Select>}
            </Field>
            <Field label={t('admin.col_category')}>
              {(id) => <Select id={id} value={f.category} onChange={(e) => set('category', Number(e.target.value))}>
                <option value={0}>{t('admin.all_categories')}</option>
                {(cats.data ?? []).filter((c) => c.category_type !== 'series' && (!f.type || c.category_type === f.type)).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </Select>}
            </Field>
          </div>
          <div className="flex flex-wrap gap-5">
            <Checkbox checked={f.backups} onChange={(v) => set('backups', v)} label={t('admin.replace_backups')} />
            <Checkbox checked={f.ignoreCase} onChange={(v) => set('ignoreCase', v)} label={t('admin.replace_ignore_case')} />
            <Checkbox checked={f.restart} onChange={(v) => setF((x) => ({ ...x, restart: v }))} label={t('admin.replace_restart')} />
          </div>
          {run.error && <Alert tone="danger">{(run.error as Error).message}</Alert>}
          <div className="flex flex-wrap gap-2">
            <Button icon={<Search />} loading={run.isPending && !result} disabled={!f.find} onClick={preview}>{t('admin.replace_preview')}</Button>
            <Button variant="primary" icon={<Replace />} loading={run.isPending && !!result} disabled={!result || result.applied || result.streams + result.backups === 0} onClick={apply}>{t('admin.replace_apply')}</Button>
          </div>
        </CardBody>
      </Card>
      {result && (
        <Card>
          <CardHeader icon={<ListChecks />} title={result.applied ? t('admin.replace_result_done') : t('admin.replace_result_preview')}
            description={t('admin.replace_counts', { streams: result.streams, backups: result.backups }) + (result.applied && result.restarted ? ` · ${t('admin.replace_restarted', { n: result.restarted })}` : '')} />
          {result.samples.length > 0 && (
            <div className="relative overflow-x-auto">
              <table className="w-full text-[13px]">
                <tbody>
                  {result.samples.map((s, i) => (
                    <tr key={i} className="border-b border-border last:border-0 align-top">
                      <td className="w-48 px-4 py-2 font-medium">{s.name}{s.backup && <Badge className="ml-1">{t('admin.backup_source')}</Badge>}</td>
                      <td className="px-4 py-2 font-mono text-xs"><div className="text-danger line-through decoration-danger/50">{s.before}</div><div className="text-success">{s.after}</div></td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </Card>
      )}
    </CardGrid>
  );
}

// ---- decode stream links -------------------------------------------------------------------

interface LinkInfo { format: 'play' | 'legacy'; valid: boolean; reason?: string; line_id?: number; username?: string; kind?: string; stream_id?: number; stream_name?: string }

function LinksTab() {
  const { t } = useI18n();
  const [link, setLink] = useState('');
  const decode = useMutation({ mutationFn: () => api<LinkInfo>('POST', '/api/admin/lines/decode-link', { link }) });
  const d = decode.data;
  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<Link2 />} title={t('admin.mass_links')} description={t('admin.links_sub')} />
        <CardBody className="space-y-4">
          <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); decode.mutate(); }}>
            <div className="flex-1"><Input value={link} onChange={(e) => setLink(e.target.value)} placeholder="http://…/play/…/m3u8" className="font-mono text-[13px]" aria-label={t('admin.mass_links')} /></div>
            <Button type="submit" variant="primary" icon={<Search />} loading={decode.isPending} disabled={!link.trim()}>{t('admin.links_decode')}</Button>
          </form>
          {decode.error && <Alert tone="danger">{(decode.error as Error).message}</Alert>}
          {d && (
            <div className="space-y-3">
              <Alert tone={d.valid ? 'success' : 'warning'} title={t(d.valid ? 'admin.links_valid' : 'admin.links_invalid')}>
                {!d.valid && d.reason && t(`admin.links_reason_${d.reason}`)}
              </Alert>
              <dl className="grid grid-cols-[140px_1fr] gap-y-2 text-sm">
                <dt className="text-muted">{t('admin.links_format')}</dt><dd>{t(`admin.links_format_${d.format}`)}</dd>
                {d.username && <><dt className="text-muted">{t('admin.nav_lines')}</dt><dd><Link className="font-medium text-primary hover:underline" to={`/lines/${d.line_id}/edit`}>{d.username}</Link></dd></>}
                {d.kind && <><dt className="text-muted">{t('admin.col_type')}</dt><dd>{d.kind}</dd></>}
                {d.stream_id !== undefined && <><dt className="text-muted">{t('admin.col_channel')}</dt><dd>{d.stream_name ?? '–'} <span className="text-muted">#{d.stream_id}</span></dd></>}
              </dl>
            </div>
          )}
        </CardBody>
      </Card>
    </div>
  );
}
