import { useState } from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import { CircleAlert, CircleCheck, ListVideo, Pencil, Plus, RefreshCw, Server, ShieldCheck, Sparkles, Trash2, Unlink } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative, formatLocale, fixed } from '../lib/format';
import { useQueryClient } from '@tanstack/react-query';
import { useDeleteProvider, useProviders, useRefreshProvider, useSaveProvider, type ProviderInput } from '../lib/queries';
import type { ProbeResult, Provider } from '../lib/types';
import { AccountCell, Expiry, daysLeft, storedAccount } from './ProviderAccount';
import { useProviderAccounts } from '../lib/queries';
import { probeError } from '../lib/engineStatus';
import {
  Alert, Badge, Button, Card, DataTable, actionsColumn, FormModal, EmptyState, Field, Input, NumberInput, Menu, PageHeader, RefreshButton, Select, Switch, Tabs, Textarea, useDeleteAction, useToast, type Column,
} from '../components/ui';
import { useNewParam } from '../lib/useNewParam';
import { ProxiesTab, useSourceProxies } from './ProviderProxies';

/** "1 / 1" connections with the channels that hold them. */
export function ConnectionUsage({ p, pool }: { p: Provider; pool?: { in_use: number; max: number }[] | null }) {
  const { t } = useI18n();
  // the 2.0 account pool, when known: every account's connections together
  const pooled = !!pool && pool.length > 0;
  const used = pooled ? pool!.reduce((n, a) => n + a.in_use, 0) : p.in_use.length;
  const limit = pooled ? pool!.reduce((n, a) => n + a.max, 0) : p.max_connections;
  const full = limit > 0 && used >= limit;
  const fromLine = limitFromLine(p);
  return (
    <div className="min-w-0">
      <span title={fromLine ? `${t('admin.provider_max_auto')}: ${t('admin.provider_max_auto_hint')}` : undefined}>
        <Badge tone={full ? 'warning' : used > 0 ? 'info' : 'neutral'} dot pulse={used > 0}>
          {used} / {limit || '∞'}
        </Badge>
      </span>
      {pooled && pool!.length > 1 && <div className="mt-0.5 text-xs text-muted">{t('admin.plogin_all_accounts', { n: pool!.length })}</div>}
      {!pooled && used > 0 && <div className="mt-0.5 max-w-56 truncate text-xs text-muted" title={p.in_use.join(', ')}>{p.in_use.join(', ')}</div>}
      {used === 0 && !(pooled && pool!.length > 1) && <div className="mt-0.5 text-xs text-muted">{t('admin.provider_idle')}</div>}
    </div>
  );
}

/** The connection limit is the one the provider line reports (player_api max_connections), not typed in. */
export function limitFromLine(p: Provider): boolean {
  return p.account.supported && p.account.auth && p.account.max_connections > 0;
}

/** ["500 live", "200 movies", "300 series"]; empty until a download counted the kinds. */
export function entryKinds(t: (k: string, v?: Record<string, string | number>) => string, p: Provider, lang?: string): string[] {
  if (p.entry_live + p.entry_movies + p.entry_series === 0) return [];
  const n = (x: number) => x.toLocaleString(lang);
  return [
    t('admin.provider_n_live', { n: n(p.entry_live) }),
    t('admin.provider_n_movies', { n: n(p.entry_movies) }),
    t('admin.provider_n_series', { n: n(p.entry_series) }),
  ];
}

/** Compact check result: "OK · H.264 1920×1080 · AAC · 5.2 Mbit/s" or the error. */
export function CheckResult({ r, compact }: { r: ProbeResult; compact?: boolean }) {
  const { t, lang } = useI18n();
  const parts: string[] = [];
  if (r.video) parts.push(r.width ? `${r.video} ${r.width}×${r.height}` : r.video);
  if (r.audio?.length) parts.push(r.audio.join('+'));
  if (r.bitrate_kbps) parts.push(`${fixed(r.bitrate_kbps / 1000, 1)} Mbit/s`);
  if (!parts.length && r.format) parts.push(r.format.toUpperCase());
  return (
    <div className="min-w-0" title={`${t('admin.checked')} ${fmtRelative(r.checked_at, lang)}`}>
      <div className="flex items-center gap-1.5">
        {r.ok ? <CircleCheck className="size-3.5 shrink-0 text-success" /> : <CircleAlert className="size-3.5 shrink-0 text-danger" />}
        <span className={r.ok ? 'truncate text-text-2' : 'truncate text-danger'}>{r.ok ? parts.join(' · ') || 'OK' : probeError(r, t)}</span>
      </div>
      {!compact && <div className="text-xs text-muted">{r.latency_ms} ms · {fmtRelative(r.checked_at, lang)}</div>}
    </div>
  );
}

export function ProvidersPage() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const nav = useNavigate();
  const providers = useProviders();
  const accounts = useProviderAccounts();
  const del = useDeleteProvider();
  const refresh = useRefreshProvider();
  const deleteWith = useDeleteAction();
  const toast = useToast();
  const [drawer, setDrawer] = useState<Provider | 'new' | null>(null);
  useNewParam(() => setDrawer('new'));
  const [params, setParams] = useSearchParams();
  const tab = params.get('tab') === 'proxies' ? 'proxies' : 'providers';

  const remove = (p: Provider) => deleteWith({
    title: t('admin.delete_provider_title', { name: p.name }), description: t('admin.delete_provider_desc', { n: p.stream_count }),
    action: () => del.mutateAsync(p.id),
  });
  const account = (p: Provider) => accounts.data?.[String(p.id)] ?? storedAccount(p.account);
  /** Days until the line expires; undefined for unlimited, unknown or not an Xtream line (sorted last). */
  const expiresIn = (p: Provider) => {
    const info = account(p);
    return info?.supported && info.auth ? daysLeft(info.exp_date) ?? undefined : undefined;
  };
  const [reloadingAll, setReloadingAll] = useState(false);
  /** Reload every enabled provider's playlist, one after another (as the 6-hour background pass does). */
  const reloadAll = async () => {
    setReloadingAll(true);
    let failed = 0;
    for (const p of (providers.data ?? []).filter((x) => x.enabled)) {
      try { await refresh.mutateAsync(p.id); } catch { failed++; }
    }
    setReloadingAll(false);
    toast(failed ? t('admin.providers_reloaded_failed', { n: failed }) : t('admin.providers_reloaded'), failed ? 'error' : 'success');
  };
  const reload = async (p: Provider) => {
    try { await refresh.mutateAsync(p.id); toast(t('admin.provider_refreshed')); } catch (e) { toast((e as Error).message, 'error'); }
  };

  const columns: Column<Provider>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (p) => p.name,
      cell: (p) => (
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <span className="font-medium text-text">{p.name}</span>
            {!p.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}
            {p.has_proxy && <Badge tone="info"><ShieldCheck className="size-3" />{t('admin.proxy_flag')}</Badge>}
            {p.new_unimported > 0 && <span title={t('admin.pdiff_new_hint')}><Badge tone="info"><Sparkles className="size-3" />{t('admin.pdiff_new_badge', { n: p.new_unimported })}</Badge></span>}
            {p.missing_count > 0 && <span title={t('admin.psrc_missing_sub')}><Badge tone="danger"><Unlink className="size-3" />{t('admin.psrc_missing_badge', { n: p.missing_count })}</Badge></span>}
          </div>
          <code className="text-xs text-muted">{p.host}</code>
        </div>
      ),
    },
    { key: 'conn', header: t('admin.col_connections'), cell: (p) => <ConnectionUsage p={p} /> },
    { key: 'account', header: t('admin.pacc_col'), hideBelow: 'md', cell: (p) => <AccountCell a={accounts.data?.[String(p.id)]} stored={p.account} noExpiry /> },
    {
      key: 'expires', header: t('admin.col_expires'), hideBelow: 'md', sortValue: (p) => expiresIn(p) ?? Number.MAX_VALUE,
      cell: (p) => {
        const info = account(p);
        if (!info?.supported || !info.auth) return <span className="text-muted">–</span>;
        return <div className="max-w-40 whitespace-normal"><Expiry a={info} /></div>;
      },
    },
    {
      key: 'entries', header: t('admin.provider_entries'), align: 'right', hideBelow: 'md', sortValue: (p) => p.entry_count,
      cell: (p) => {
        const kinds = entryKinds(t, p, lang);
        return (
          <div title={kinds.join(' · ') || undefined}>
            <div className="tabular">{p.entry_count.toLocaleString(lang)}</div>
            {kinds.length > 0 && (
              <div className="ml-auto hidden max-w-44 flex-wrap justify-end gap-x-1.5 text-xs whitespace-normal tabular text-text-2 lg:flex">
                {kinds.map((k, i) => <span key={i} className="whitespace-nowrap">{k}{i < kinds.length - 1 && ' ·'}</span>)}
              </div>
            )}
            <div className="text-xs text-muted">{p.last_fetched_at ? fmtRelative(p.last_fetched_at, lang) : t('admin.never')}</div>
          </div>
        );
      },
    },
    { key: 'channels', header: t('admin.nav_streams'), align: 'right', hideBelow: 'sm', sortValue: (p) => p.stream_count, cell: (p) => <span className="tabular">{p.stream_count.toLocaleString(formatLocale())}</span> },
    actionsColumn(t('admin.actions'), (p) => (
        <div className="flex items-center justify-end gap-1" onClick={(e) => e.stopPropagation()}>
          <Button size="sm" variant="ghost" icon={<ListVideo />} onClick={() => nav(`/providers/${p.id}`)}>{t('admin.browse')}</Button>
          {canWrite && <Button size="icon-sm" variant="ghost" icon={<RefreshCw />} aria-label={t('admin.provider_refresh')} title={t('admin.provider_refresh')}
            loading={refresh.isPending && refresh.variables === p.id} onClick={() => reload(p)} />}
          {canWrite && <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} title={t('admin.edit')} onClick={() => setDrawer(p)} />}
          {canWrite && (
            <Menu label={t('admin.actions')} items={[
              { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(p) },
              { label: t('admin.provider_refresh'), icon: <RefreshCw />, onSelect: () => reload(p) },
              'separator',
              { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(p) },
            ]} />
          )}
        </div>
      ),
    'w-28'),
  ];

  const errors = (providers.data ?? []).filter((p) => p.last_error);
  return (
    <>
      <PageHeader title={t('admin.nav_providers')} description={t('admin.providers_sub')}
        actions={<><RefreshButton keys={['providers', 'provider-accounts', 'source-proxies']} />
          {tab === 'providers' && canWrite && (providers.data ?? []).some((x) => x.enabled) && <Button icon={<RefreshCw />} loading={reloadingAll} onClick={reloadAll} title={t('admin.providers_reload_all_hint')}>{t('admin.providers_reload_all')}</Button>}
          {tab === 'providers' && canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.new_provider')}</Button>}</>} />
      <Tabs<'providers' | 'proxies'> value={tab} onChange={(v) => setParams(v === 'providers' ? {} : { tab: v }, { replace: true })} className="mb-4" items={[
        { value: 'providers', label: t('admin.nav_providers') },
        { value: 'proxies', label: t('admin.sproxy_tab') },
      ]} />
      {tab === 'proxies' && <ProxiesTab />}
      {tab === 'providers' && (
        <>
          {errors.map((p) => <Alert key={p.id} tone="warning" className="mb-4">{p.name}: {p.last_error}</Alert>)}
          <Card>
            <DataTable rows={providers.data} columns={columns} rowKey={(p) => p.id} loading={providers.isLoading}
              onRowClick={(p) => nav(`/providers/${p.id}`)}
              empty={<EmptyState icon={<Server />} title={t('admin.empty_providers')} description={t('admin.providers_sub')}
                action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.new_provider')}</Button>} />} />
          </Card>
          <p className="mt-3 text-xs text-muted">{t('admin.providers_safety')}</p>
        </>
      )}
      {drawer && <ProviderDrawer key={drawer === 'new' ? 'new' : drawer.id} provider={drawer === 'new' ? undefined : drawer} onClose={() => setDrawer(null)} />}
    </>
  );
}

const UA_PRESETS: { label: string; value: string }[] = [
  { label: 'FFmpeg', value: '' }, // shown as the default
  { label: 'VLC', value: 'VLC/3.0.21 LibVLC/3.0.21' },
  { label: 'TiviMate', value: 'TiviMate/5.1.6 (Android 12)' },
  { label: 'IPTV Smarters', value: 'IPTVSmartersPlayer' },
];

function ProviderDrawer({ provider, onClose }: { provider?: Provider; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSaveProvider();
  const qc = useQueryClient();
  const [name, setName] = useState(provider?.name ?? '');
  const [url, setUrl] = useState('');
  const [maxConn, setMaxConn] = useState(provider?.max_connections ?? 1);
  const [enforce, setEnforce] = useState(provider?.enforce_limit ?? true);
  const [ua, setUa] = useState(provider?.user_agent ?? '');
  // what its sources go out through: "" none, "p<id>" a proxy, "g<id>" a group, "keep" the single proxy of before
  const proxies = useSourceProxies();
  const [via, setVia] = useState(provider?.proxy_id ? `p${provider.proxy_id}` : provider?.proxy_group_id ? `g${provider.proxy_group_id}` : provider?.has_proxy ? 'keep' : '');
  const [enabled, setEnabled] = useState(provider?.enabled ?? true);
  const [notes, setNotes] = useState(provider?.notes ?? '');
  // Xtream Codes lines report their own limit (player_api): no number to type.
  const accounts = useProviderAccounts();
  const acc = provider ? accounts.data?.[String(provider.id)] : undefined;
  const auto = !!acc?.supported || provider?.account.supported || /get\.php\?.*username=|\/playlist\/[^/]+\/[^/]+\//.test(url);

  const submit = async () => {
    if (!name.trim() || (!provider && !url.trim())) throw new Error(t('admin.required'));
    const body: ProviderInput = { name: name.trim(), max_connections: maxConn, enforce_limit: enforce, user_agent: ua.trim(), enabled, notes };
    if (url.trim()) body.url = url.trim();
    if (via !== 'keep') {
      body.proxy_id = via.startsWith('p') ? Number(via.slice(1)) : 0;
      body.proxy_group_id = via.startsWith('g') ? Number(via.slice(1)) : 0;
    }
    // Saving a URL reads the provider line right away (server side): its limit replaces the number above.
    await save.mutateAsync({ id: provider?.id, body });
    qc.invalidateQueries({ queryKey: ['provider-accounts'] });
    qc.invalidateQueries({ queryKey: ['providers'] });
  };

  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={540} title={provider ? provider.name : t('admin.new_provider')} description={t('admin.provider_drawer_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder="iptv4 Restream" maxLength={100} />}</Field>
      <Field label={t('admin.provider_url')} required={!provider} hint={provider ? t('admin.provider_url_keep', { host: provider.host }) : t('admin.provider_url_hint')}>
        {(id) => <Input id={id} type="url" value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://…/playlist/USER/PASS/m3u_plus · https://…/get.php?username=…&password=…&type=m3u_plus" className="font-mono text-[13px]" autoComplete="off" />}
      </Field>

      <section className="space-y-4 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.provider_limits')}</h3>
        {auto ? (
          <Field label={t('admin.f_max_connections')} hint={t('admin.provider_max_auto_hint')}>
            {() => <div className="flex items-center gap-2 text-sm text-text"><Badge tone="info">{t('admin.provider_max_auto')}</Badge>{acc?.max ? <span className="tabular font-medium">{acc.max}</span> : <span className="text-muted">{t('admin.provider_max_after_save')}</span>}</div>}
          </Field>
        ) : (
          <Field label={t('admin.f_max_connections')} hint={t('admin.provider_max_hint')}>
            {(id) => <NumberInput id={id} min={0} max={10000} value={maxConn} onChange={(v) => setMaxConn(v)} className="tabular w-32!" />}
          </Field>
        )}
        <Switch checked={enforce} onChange={setEnforce} label={t('admin.provider_enforce')} description={t('admin.provider_enforce_desc')} />
        <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.provider_enabled_desc')} />
      </section>

      <section className="space-y-4 border-t border-border pt-5">
        <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.provider_connection')}</h3>
        <Field label={t('admin.user_agent')} hint={t('admin.user_agent_hint')}>
          {(id) => (
            <div className="space-y-2">
              <Select value={UA_PRESETS.find((p) => p.value === ua)?.value ?? 'custom'} onChange={(e) => e.target.value !== 'custom' && setUa(e.target.value)} aria-label={t('admin.user_agent')}>
                {UA_PRESETS.map((p) => <option key={p.label} value={p.value}>{p.value ? p.label : t('admin.ua_default', { name: p.label })}</option>)}
                <option value="custom">{t('admin.custom')}</option>
              </Select>
              <Input id={id} value={ua} onChange={(e) => setUa(e.target.value)} placeholder="Lavf/61.7.100" className="font-mono text-[13px]" />
            </div>
          )}
        </Field>
        <Field label={t('admin.outgoing_proxy')} hint={t('admin.sproxy_choice_hint')}>
          {(id) => (
            <Select id={id} value={via} onChange={(e) => setVia(e.target.value)}>
              <option value="">{t('admin.sproxy_choice_none')}</option>
              {provider?.has_proxy && !provider.proxy_id && !provider.proxy_group_id && <option value="keep">{t('admin.proxy_keep')}</option>}
              {(proxies.data?.proxies.length ?? 0) > 0 && (
                <optgroup label={t('admin.sproxy_tab')}>
                  {proxies.data!.proxies.map((p) => <option key={p.id} value={`p${p.id}`}>{p.name}{p.enabled ? '' : ` (${t('admin.sproxy_off')})`}</option>)}
                </optgroup>
              )}
              {(proxies.data?.groups.length ?? 0) > 0 && (
                <optgroup label={t('admin.sproxy_groups')}>
                  {proxies.data!.groups.map((g) => <option key={g.id} value={`g${g.id}`}>{g.name}</option>)}
                </optgroup>
              )}
            </Select>
          )}
        </Field>
      </section>

      <Field label={t('admin.notes')} hint={t('admin.notes_hint')}>{(id) => <Textarea id={id} value={notes} onChange={(e) => setNotes(e.target.value)} rows={3} />}</Field>
    </FormModal>
  );
}
