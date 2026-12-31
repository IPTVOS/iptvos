import { useEffect, useMemo, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { ArrowDown, ArrowUp, Globe, Plus, RefreshCw, Save, Shield, Trash2, Waypoints } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fmtBytes, fmtRelative, formatLocale } from '../lib/format';
import { useAccounts } from '../lib/queries';
import { isResellerRole } from '../lib/types';
import {
  addrTone, addressesBody, move, newRow, parseCountries, parseNames, toRow, type AddrDistribution, type AddrRow, type AddrScope,
  type PlayAddress, type ProxiesView,
} from '../lib/playAddresses';
import { ENGINE_KEY, useEngineOverview, type EngineServer } from './EngineSettings';
import {
  Alert, Badge, Button, Card, CardBody, CardFooter, CardHeader, CopyField, DataTable, EmptyState, Field, Input, Segmented, Select,
  StatCard, Switch, Textarea, useToast, useToastError, type Column,
} from '../components/ui';

// The server page's Addresses tab (#190, #191): a stream server's play addresses (in order; each for
// everyone, one reseller's lines or viewers from some countries; enabled; with a certificate or HTTP
// only; its check and its certificate; many at once with "Add domains", as in XUI), a stream server's
// proxy servers, and what a proxy server stands in front of. Main has the same list (owner, 19 Dec
// 2026): Caddy answers for its names over HTTP always and over HTTPS once it holds a certificate, and
// a Main name may serve the panels as well.

const SCOPES: AddrScope[] = ['all', 'reseller', 'country'];

function useRefresh(id: number) {
  const qc = useQueryClient();
  return async () => {
    await qc.invalidateQueries({ queryKey: ['engine-server', String(id)] });
    await qc.invalidateQueries({ queryKey: ENGINE_KEY });
  };
}

/** An address's check as one badge, its error and its certificate below. */
export function AddressHealth({ a }: { a: Pick<PlayAddress, 'enabled' | 'state' | 'failed_step' | 'last_error' | 'checked_at' | 'cert'> }) {
  const { t, lang } = useI18n();
  const word = !a.enabled ? t('admin.pa_off') : a.state === 'ok' ? t('admin.pa_ok') : a.state === 'failed' ? t(`admin.pa_failed_${a.failed_step || 'dns'}`) : t('admin.pa_pending');
  const cert = a.cert;
  return (
    <div className="min-w-0 space-y-1">
      <Badge tone={addrTone(a)} dot={a.enabled && a.state === 'ok'}>{word}</Badge>
      {a.enabled && a.state === 'failed' && a.last_error && <p className="text-xs text-danger [overflow-wrap:anywhere]">{a.last_error}</p>}
      {a.enabled && a.state === 'ok' && a.last_error && <p className="text-xs text-muted [overflow-wrap:anywhere]">{a.last_error}</p>}
      {cert && cert.state !== 'off' && <p className={cert.state === 'failed' ? 'text-xs text-danger' : 'text-xs text-muted'}>{cert.state === 'play' ? t('admin.pa_cert_play')
        : cert.state === 'ok' && cert.not_after ? t('admin.pa_cert_ok', { date: dateTime(cert.not_after) })
          : cert.state === 'failed' ? t('admin.pa_cert_failed') : t('admin.pa_cert_waiting')}</p>}
      {a.checked_at && <p className="text-xs text-muted" title={dateTime(a.checked_at)}>{t('admin.pa_checked', { when: fmtRelative(a.checked_at, lang) })}</p>}
    </div>
  );
}

/** The play addresses' editor. */
function AddressesCard({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const toastError = useToastError();
  const refresh = useRefresh(s.id);
  const accounts = useAccounts(canWrite);
  const resellers = (accounts.data ?? []).filter((a) => isResellerRole(a.role));
  const main = s.role === 'main';
  const stored = s.detail?.addresses ?? [];
  const byID = useMemo(() => new Map(stored.map((a) => [a.id, a])), [stored]);
  const init = () => ({ dist: (s.detail?.address_distribution ?? 'failover') as AddrDistribution, rows: stored.map((a) => toRow(a, main)) });
  const [f, setF] = useState(init);
  const [busy, setBusy] = useState(false);
  const [checking, setChecking] = useState(false);
  const [bulk, setBulk] = useState('');
  const [bulkBad, setBulkBad] = useState<string[]>([]);
  const key = JSON.stringify(init());
  const dirty = JSON.stringify(f) !== key;
  // the 5-second refresh brings the checks; the form keeps what is being edited
  useEffect(() => { if (!dirty) setF(init()); }, [key]); // eslint-disable-line react-hooks/exhaustive-deps
  const body = addressesBody(f.rows, main);
  // "Add domains": several names at once, each a new row with its certificate on
  const addBulk = () => {
    const { names, bad: wrong } = parseNames(bulk, f.rows, main);
    if (names.length) setF({ ...f, rows: [...f.rows, ...names.map((n) => newRow(n))] });
    setBulkBad(wrong);
    setBulk(wrong.join(' '));
  };
  const bad = 'bad' in body ? body.bad : -1;
  const ro = !canWrite || s.status === 'cancelled';
  const setRow = (i: number, p: Partial<AddrRow>) => setF({ ...f, rows: f.rows.map((r, j) => (j === i ? { ...r, ...p } : r)) });
  const save = async () => {
    if ('bad' in body) return;
    setBusy(true);
    try {
      await api('PUT', `/api/admin/engine/servers/${s.id}/addresses`, { distribution: f.dist, addresses: body.addresses });
      await refresh();
      toast(t('admin.pa_saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  const check = async () => {
    setChecking(true);
    try {
      await api('POST', `/api/admin/engine/servers/${s.id}/addresses/check`);
      toast(t('admin.pa_checking'));
    } catch (e) { toastError(e); } finally { setChecking(false); }
  };
  return (
    <Card className="h-full">
      <form onSubmit={(e) => { e.preventDefault(); if (dirty && bad < 0) void save(); }}>
        <CardHeader icon={<Globe />} accent="blue" title={t('admin.pa_title')} description={t(main ? 'admin.pa_main_desc' : 'admin.pa_desc')}
          actions={!ro && <Button size="sm" icon={<RefreshCw />} loading={checking} onClick={() => void check()}>{t('admin.pa_check')}</Button>} />
        <CardBody className="space-y-5">
          <Field label={t('admin.pa_distribution')} hint={t(f.dist === 'failover' ? 'admin.pa_dist_failover_hint' : 'admin.pa_dist_rr_hint')}>
            {() => <Segmented<AddrDistribution> value={f.dist} onChange={(v) => !ro && setF({ ...f, dist: v })} options={[
              { value: 'failover', label: t('admin.pa_dist_failover') }, { value: 'round_robin', label: t('admin.pa_dist_rr') }]} />}
          </Field>
          {!ro && <Field label={t('admin.pa_bulk')} hint={t('admin.pa_bulk_hint')}
            error={bulkBad.length ? t('admin.pa_bulk_bad', { names: bulkBad.join(', ') }) : null}>
            {(id) => <div className="flex flex-col gap-2 sm:flex-row sm:items-start">
              <Textarea id={id} rows={3} value={bulk} className="font-mono text-[13px]" placeholder={'tv1.example.com, tv2.example.com\ntv3.example.com'}
                onChange={(e) => { setBulk(e.target.value); setBulkBad([]); }}
                onKeyDown={(e) => { if (e.key === 'Enter' && (e.metaKey || e.ctrlKey)) { e.preventDefault(); addBulk(); } }} />
              <Button type="button" icon={<Plus />} disabled={!bulk.trim()} onClick={addBulk}>{t('admin.pa_bulk_add')}</Button>
            </div>}
          </Field>}
          {f.rows.length === 0 && <EmptyState icon={<Globe />} title={t('admin.pa_main_empty')}
            description={t('admin.pa_main_empty_desc', { url: s.detail?.default || s.detail?.panel_url || '–' })} />}
          <ol className="space-y-4">
            {f.rows.map((r, i) => {
              const a = r.id ? byID.get(r.id) : undefined;
              const countriesBad = r.scope === 'country' && (!parseCountries(r.countries) || parseCountries(r.countries)!.length === 0);
              return (
                <li key={r.id ?? `new-${i}`} className="rounded-lg border border-border p-4">
                  <div className="grid items-start gap-4 sm:grid-cols-[2rem_minmax(0,1fr)_minmax(0,1fr)]">
                    <span className="pt-2 text-sm font-semibold tabular-nums text-muted sm:row-span-2">{i + 1}</span>
                    <Field className="sm:col-span-2" label={t('admin.pa_address')} error={i === bad && !countriesBad ? t('admin.pa_address_bad') : null}>
                      {(id) => <Input id={id} value={r.url} disabled={ro} placeholder={main ? 'tv1.example.com' : 'https://tv1.example.com'} className="font-mono text-[13px]"
                        onChange={(e) => setRow(i, { url: e.target.value })} />}
                    </Field>
                    <Field label={t('admin.pa_for')}>
                      {(id) => <Select id={id} value={r.scope} disabled={ro} onChange={(e) => setRow(i, { scope: e.target.value as AddrScope })}>
                        {SCOPES.map((sc) => <option key={sc} value={sc}>{t(`admin.pa_scope_${sc}`)}</option>)}
                      </Select>}
                    </Field>
                    {r.scope === 'reseller'
                      ? <Field label={t('admin.pa_reseller')} hint={t('admin.pa_reseller_hint')}>
                        {(id) => <Select id={id} value={r.reseller_id ?? ''} disabled={ro}
                          onChange={(e) => setRow(i, { reseller_id: e.target.value ? Number(e.target.value) : null })}>
                          <option value="">{t('admin.pa_reseller_pick')}</option>
                          {resellers.map((x) => <option key={x.id} value={x.id}>{x.username}</option>)}
                          {r.reseller_id != null && !resellers.some((x) => x.id === r.reseller_id) &&
                            <option value={r.reseller_id}>{a?.reseller || `#${r.reseller_id}`}</option>}
                        </Select>}
                      </Field>
                      : r.scope === 'country'
                        ? <Field label={t('admin.pa_countries')} hint={t('admin.pa_countries_hint')} error={countriesBad ? t('admin.pa_countries_bad') : null}>
                          {(id) => <Input id={id} value={r.countries} disabled={ro} placeholder="DE, AT" onChange={(e) => setRow(i, { countries: e.target.value })} />}
                        </Field>
                        : null}
                  </div>
                  <div className="mt-4 flex flex-wrap items-center justify-between gap-4 border-t border-border pt-4 sm:pl-12">
                    <div className="flex flex-wrap items-start gap-5">
                      <Switch checked={r.enabled} disabled={ro} onChange={(v) => setRow(i, { enabled: v })} label={t('admin.pa_enabled')} />
                      <Switch checked={r.tls} disabled={ro} onChange={(v) => setRow(i, { tls: v })} label={t('admin.pa_tls')} />
                      {main && r.scope === 'all' && <Switch checked={r.panel} disabled={ro} onChange={(v) => setRow(i, { panel: v })} label={t('admin.pa_panel')} />}
                      <div className="w-full min-w-0 space-y-1">
                        {a ? <AddressHealth a={{ ...a, enabled: r.enabled }} /> : <Badge tone="neutral">{t('admin.pa_new')}</Badge>}
                        {!r.tls && <Badge tone="neutral">{t('admin.pa_http_only')}</Badge>}
                      </div>
                    </div>
                    {!ro && <div className="ml-auto flex gap-1">
                      <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} aria-label={t('admin.pa_up')} disabled={i === 0}
                        onClick={() => setF({ ...f, rows: move(f.rows, i, -1) })} />
                      <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} aria-label={t('admin.pa_down')} disabled={i === f.rows.length - 1}
                        onClick={() => setF({ ...f, rows: move(f.rows, i, 1) })} />
                      <Button size="icon-sm" variant="danger-ghost" icon={<Trash2 />} aria-label={t('admin.pa_remove')} disabled={!main && f.rows.length === 1}
                        onClick={() => setF({ ...f, rows: f.rows.filter((_, j) => j !== i) })} />
                    </div>}
                  </div>
                </li>
              );
            })}
          </ol>
          {!ro && <Button icon={<Plus />} onClick={() => setF({ ...f, rows: [...f.rows, newRow()] })}>
            {t('admin.pa_add')}</Button>}
        </CardBody>
        {!ro && <CardFooter className="flex items-center justify-end gap-2">
          {dirty && <Button type="button" onClick={() => setF(init())}>{t('ui.discard')}</Button>}
          <Button type="submit" variant="primary" icon={<Save />} loading={busy} disabled={!dirty || bad >= 0}>{t('admin.save')}</Button>
        </CardFooter>}
      </form>
    </Card>
  );
}

/** Where the addresses' DNS records must point, and the rules in short. */
function PointToCard({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const ips = s.detail?.point_to ?? [];
  const main = s.role === 'main';
  return (
    <Card>
      <CardHeader icon={<Waypoints />} accent="teal" title={t('admin.pa_point_title')} />
      <CardBody className="space-y-4 text-sm">
        {(s.detail?.proxies?.length ?? 0) > 0 && <Alert tone="info">{t('admin.pa_behind_proxies')}</Alert>}
        {main && <div className="space-y-2 text-text-2">
          {s.detail?.panel_url && <p>{t('admin.pa_main_panel', { url: s.detail.panel_url })}</p>}
          <p>{t('admin.pa_main_https')}</p>
          {!s.detail?.certs_known && <p className="text-muted">{t('admin.pa_main_certs_unknown')}</p>}
        </div>}
        <p className="text-text-2">{t('admin.pa_point_desc')}</p>
        {ips.length ? ips.map((ip) => <CopyField key={ip} label={t('admin.pa_point_a')} value={ip} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />)
          : <p className="text-muted">{t('admin.pa_point_none')}</p>}
        <div className="border-t border-border pt-4">
          <p className="font-medium text-text">{t('admin.pa_rules')}</p>
          <ol className="mt-2 list-decimal space-y-1 pl-5 text-text-2">
            <li>{t('admin.pa_rule_reseller')}</li>
            <li>{t('admin.pa_rule_country')}</li>
            <li>{t('admin.pa_rule_all')}</li>
          </ol>
          <p className="mt-2 text-xs text-muted">{t('admin.pa_rule_skip')}</p>
        </div>
      </CardBody>
    </Card>
  );
}

/** A stream server's proxy servers (#191). */
function ProxiesCard({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const toastError = useToastError();
  const refresh = useRefresh(s.id);
  const all = useEngineOverview(false).data?.servers ?? [];
  const proxies = all.filter((x) => x.role === 'proxy' && x.status !== 'cancelled');
  const view: ProxiesView = { direct: s.proxy_direct ?? false, proxies: s.detail?.proxies ?? [] };
  const init = () => ({ direct: view.direct, list: view.proxies.map((p) => ({ proxy_id: p.proxy_id, countries: p.countries.join(', ') })) });
  const [f, setF] = useState(init);
  const [busy, setBusy] = useState(false);
  const key = JSON.stringify(init());
  const dirty = JSON.stringify(f) !== key;
  useEffect(() => { if (!dirty) setF(init()); }, [key]); // eslint-disable-line react-hooks/exhaustive-deps
  const parsed = f.list.map((p) => parseCountries(p.countries));
  const valid = parsed.every((c) => c !== null);
  const ro = !canWrite || s.status === 'cancelled';
  const usable = new Map(view.proxies.map((p) => [p.proxy_id, p.usable]));
  const free = proxies.filter((p) => !f.list.some((x) => x.proxy_id === p.id));
  const save = async () => {
    setBusy(true);
    try {
      await api('PUT', `/api/admin/engine/servers/${s.id}/proxies`, { direct: f.direct, proxies: f.list.map((p, i) => ({ proxy_id: p.proxy_id, countries: parsed[i] ?? [] })) });
      await refresh();
      toast(t('admin.px_saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  return (
    <Card>
      <form onSubmit={(e) => { e.preventDefault(); if (dirty && valid) void save(); }}>
        <CardHeader icon={<Shield />} accent="violet" title={t('admin.px_title')} description={t('admin.px_desc')} />
        <CardBody className="space-y-5">
          {proxies.length === 0 && f.list.length === 0
            ? <EmptyState icon={<Shield />} title={t('admin.px_none')} description={t('admin.px_none_desc')} />
            : <>
              {f.list.length > 0 && <ol className="space-y-4">
                {f.list.map((p, i) => {
                  const name = all.find((x) => x.id === p.proxy_id)?.name ?? `#${p.proxy_id}`;
                  const ok = usable.get(p.proxy_id);
                  return (
                    <li key={p.proxy_id} className="rounded-lg border border-border p-4">
                      <div className="grid items-start gap-4 md:grid-cols-[2rem_minmax(0,1fr)_minmax(0,1fr)_auto]">
                        <span className="pt-2 text-sm font-semibold tabular-nums text-muted">{i + 1}</span>
                        <div className="min-w-0 pt-1.5">
                          <Link to={`/servers/${p.proxy_id}`} className="font-medium text-text hover:underline">{name}</Link>
                          <div className="mt-1">{ok === undefined ? <Badge tone="neutral">{t('admin.pa_new')}</Badge>
                            : ok ? <Badge tone="success" dot>{t('admin.px_usable')}</Badge> : <Badge tone="danger">{t('admin.px_not_usable')}</Badge>}</div>
                        </div>
                        <Field label={t('admin.px_countries')} hint={t('admin.px_countries_hint')} error={parsed[i] === null ? t('admin.pa_countries_bad') : null}>
                          {(id) => <Input id={id} value={p.countries} disabled={ro} placeholder={t('admin.px_countries_all')}
                            onChange={(e) => setF({ ...f, list: f.list.map((x, j) => (j === i ? { ...x, countries: e.target.value } : x)) })} />}
                        </Field>
                        {!ro && <div className="flex gap-1 md:pt-6">
                          <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} aria-label={t('admin.pa_up')} disabled={i === 0}
                            onClick={() => setF({ ...f, list: move(f.list, i, -1) })} />
                          <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} aria-label={t('admin.pa_down')} disabled={i === f.list.length - 1}
                            onClick={() => setF({ ...f, list: move(f.list, i, 1) })} />
                          <Button size="icon-sm" variant="danger-ghost" icon={<Trash2 />} aria-label={t('admin.pa_remove')}
                            onClick={() => setF({ ...f, list: f.list.filter((_, j) => j !== i) })} />
                        </div>}
                      </div>
                    </li>
                  );
                })}
              </ol>}
              {!ro && free.length > 0 && <Field label={t('admin.px_add')}>
                {(id) => <Select id={id} value="" className="max-w-sm" onChange={(e) => e.target.value && setF({ ...f, list: [...f.list, { proxy_id: Number(e.target.value), countries: '' }] })}>
                  <option value="">{t('admin.px_add_pick')}</option>
                  {free.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
                </Select>}
              </Field>}
              <div className="border-t border-border pt-5">
                <Switch checked={f.direct} disabled={ro} onChange={(v) => setF({ ...f, direct: v })} label={t('admin.px_direct')} description={t('admin.px_direct_desc')} />
              </div>
            </>}
        </CardBody>
        {!ro && (proxies.length > 0 || f.list.length > 0) && <CardFooter className="flex items-center justify-end gap-2">
          {dirty && <Button type="button" onClick={() => setF(init())}>{t('ui.discard')}</Button>}
          <Button type="submit" variant="primary" icon={<Save />} loading={busy} disabled={!dirty || !valid}>{t('admin.save')}</Button>
        </CardFooter>}
      </form>
    </Card>
  );
}

/** What a proxy server stands in front of and what it forwarded. */
function FrontsCard({ s }: { s: EngineServer }) {
  const { t } = useI18n();
  const rows = s.detail?.fronts ?? [];
  const tr = s.detail?.proxy_traffic;
  const cols: Column<(typeof rows)[number]>[] = [
    { key: 'name', header: t('admin.px_col_server'), cell: (r) => <Link to={`/servers/${r.id}`} className="font-medium text-text hover:underline">{r.name}</Link> },
    { key: 'state', header: t('admin.col_status'), cell: (r) => r.failures >= 3 ? <Badge tone="danger">{t('admin.px_unreachable', { n: r.failures })}</Badge>
      : <Badge tone="success" dot>{t('admin.px_reaches')}</Badge> },
    { key: 'error', header: t('admin.px_col_error'), hideBelow: 'md', cell: (r) => <span className="text-xs whitespace-normal text-muted [overflow-wrap:anywhere]">{r.last_error || '–'}</span> },
  ];
  return (
    <div className="space-y-5">
      <div className="grid grid-cols-1 gap-3 sm:grid-cols-3">
        <StatCard label={t('admin.px_forwarded')} icon={<Waypoints />} accent="blue" value={tr ? tr.forwarded.toLocaleString(formatLocale()) : '–'} />
        <StatCard label={t('admin.px_failed')} icon={<Shield />} accent="orange" value={tr ? tr.failed.toLocaleString(formatLocale()) : '–'} />
        <StatCard label={t('admin.px_sent')} icon={<Globe />} accent="teal" value={tr ? fmtBytes(tr.bytes) : '–'} />
      </div>
      <Card>
        <CardHeader icon={<Shield />} accent="violet" title={t('admin.px_fronts')} description={t('admin.px_fronts_desc')} />
        <DataTable rows={rows} columns={cols} rowKey={(r) => r.id} pageSize={0}
          empty={<EmptyState icon={<Shield />} title={t('admin.px_fronts_empty')} description={t('admin.px_fronts_empty_desc')} />} />
      </Card>
    </div>
  );
}

/** The Addresses tab. */
export function AddressesTab({ s }: { s: EngineServer }) {
  return (
    <div className="space-y-5">
      <div className="grid items-stretch gap-5 lg:grid-cols-3">
        <div className="min-w-0 lg:col-span-2"><AddressesCard s={s} /></div>
        <div className="flex min-w-0 flex-col gap-5 [&>*:last-child]:flex-1"><PointToCard s={s} /></div>
      </div>
      {s.role === 'proxy' ? <FrontsCard s={s} /> : <ProxiesCard s={s} />}
    </div>
  );
}
