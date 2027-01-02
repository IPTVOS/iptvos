import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Cloud, CloudCog, Globe2, Pencil, Plus, RefreshCw, ShieldCheck, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtDate, fmtRelative } from '../lib/format';
import { CloudflareCheckModal, useCloudflareCheck } from './CloudflareCheck';
import {
  Alert, Badge, Button, Card, CardHeader, Checkbox, DataTable, actionsColumn, Modal, EmptyState, Field, Input, Menu, Switch, useDeleteAction, useToast, type Column } from '../components/ui';

type Role = 'panel' | 'customer' | 'shop' | 'login';
interface Domain {
  id: number; host: string; node_id: number | null; roles: Role[]; enabled: boolean; note: string; group_id: number | null; fails: number;
  dns_managed: boolean; dns_target: string; dns_error: string;
  status: '' | 'ok' | 'dns_missing' | 'dns_mismatch' | 'tls' | 'unreachable' | 'other_service'; status_detail: string; checked_at: string | null; cert_expires: string | null;
}
interface DomainsData { domains: Domain[]; your_host: string; public_host: string }

const ROLES: Role[] = ['panel', 'customer', 'shop', 'login'];
const roleTone: Record<Role, 'info' | 'success' | 'warning' | 'neutral' | 'danger'> = { panel: 'warning', customer: 'info', shop: 'success', login: 'neutral' };

const statusTone = { ok: 'success', dns_missing: 'danger', dns_mismatch: 'warning', tls: 'danger', unreachable: 'danger', other_service: 'danger', '': 'neutral' } as const;

const useDomains = () => useQuery({ queryKey: ['domains'], queryFn: () => api<DomainsData>('GET', '/api/admin/domains') });

interface DNSStatus { connected: boolean; zones: { id: string; name: string }[]; refused_zones: string[]; main_ip: string; main_guess: string; error?: string; problem?: '' | 'ip' | 'token' | 'zones' | 'dns'; blocked_ip?: string }
const useDNS = () => useQuery({ queryKey: ['domains-dns'], queryFn: () => api<DNSStatus>('GET', '/api/admin/domains/dns') });
const zoneFor = (zones: DNSStatus['zones'], host: string) =>
  zones.filter((z) => host === z.name || host.endsWith('.' + z.name)).sort((a, b) => b.name.length - a.name.length)[0];

/** Settings › Domains: the installation's domains, their server and what each serves. */
export function DomainsSettings() {
  const { t, lang } = useI18n();
  const { isOwner } = useAuth();
  const q = useDomains();
  const qc = useQueryClient();
  const toast = useToast();
  const deleteWith = useDeleteAction();
  const [editing, setEditing] = useState<Domain | 'new' | null>(null);
  const [left, setLeft] = useState<{ host: string; error: string } | null>(null); // a deleted domain's record that is still at Cloudflare
  const d = q.data;
  const [cfFor, setCfFor] = useState<Domain | null>(null); // the domain whose Cloudflare check is open
  const cf = useCloudflareCheck();
  const checkCf = (x: Domain) => { setCfFor(x); cf.reset(); cf.mutate(x.id); };
  const check = useMutation({
    mutationFn: (id: number) => api<{ status: Domain['status'] }>('POST', `/api/admin/domains/${id}/check`),
    onSuccess: (r) => { qc.invalidateQueries({ queryKey: ['domains'] }); toast(t(`admin.dom_status_${r.status || 'none'}`), r.status === 'ok' ? 'success' : 'error'); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const syncDNS = useMutation({
    mutationFn: (id: number) => api('POST', `/api/admin/domains/${id}/dns`),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['domains'] }); toast(t('admin.dns_synced')); },
    onError: (e) => { qc.invalidateQueries({ queryKey: ['domains'] }); toast((e as Error).message, 'error'); },
  });
  const del = useMutation({
    mutationFn: (x: Domain) => api<{ dns_error: string } | undefined>('DELETE', `/api/admin/domains/${x.id}`),
    onSuccess: (r, x) => { qc.invalidateQueries({ queryKey: ['domains'] }); setLeft(r?.dns_error ? { host: x.host, error: r.dns_error } : null); },
  });
  const hasPanel = d?.domains.some((x) => x.enabled && x.roles.includes('panel'));

  const columns: Column<Domain>[] = [
    {
      key: 'host', header: t('admin.dom_col_host'), sortValue: (x) => x.host,
      cell: (x) => (
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            <code className="text-[13px] font-medium text-text">{x.host}</code>
            {!x.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}
            {x.host === d?.your_host && <Badge tone="info">{t('admin.dom_you')}</Badge>}
            {x.dns_managed && (
              <span title={x.dns_error || (x.dns_target ? `→ ${x.dns_target}` : undefined)}>
                <Badge tone={x.dns_error ? 'danger' : x.dns_target ? 'success' : 'neutral'}>{t('admin.dns_badge')}{x.dns_target && !x.dns_error ? ` → ${x.dns_target}` : ''}</Badge>
              </span>
            )}
          </div>
          {x.dns_managed && x.dns_error && <div className="text-xs text-danger">{x.dns_error}</div>}
          {x.note && <div className="text-xs text-muted">{x.note}</div>}
        </div>
      ),
    },
    {
      key: 'roles', header: t('admin.dom_col_roles'),
      cell: (x) => (
        <span className="flex flex-wrap gap-1">
          {x.roles.length ? x.roles.map((r) => <Badge key={r} tone={roleTone[r]}>{t(`admin.dom_role_${r}`)}</Badge>) : <span className="text-muted">–</span>}
        </span>
      ),
    },
    {
      key: 'status', header: t('admin.dom_col_status'), sortValue: (x) => x.status,
      cell: (x) => (
        <div className="min-w-0" title={x.status_detail || undefined}>
          <span className="flex flex-wrap items-center gap-1">
            <Badge tone={statusTone[x.status]} dot>{t(`admin.dom_status_${x.status || 'none'}`)}</Badge>
            {x.fails === 1 && <Badge tone="warning">{t('admin.dom_once')}</Badge>}
          </span>
          <div className="mt-0.5 text-xs text-muted">
            {x.status === 'ok' && x.cert_expires ? t('admin.dom_cert_until', { date: fmtDate(x.cert_expires, lang) })
              : x.status_detail ? <span className="line-clamp-1">{x.status_detail}</span> : null}
            {x.checked_at && <span className="block">{t('admin.dom_checked', { when: fmtRelative(x.checked_at, lang) })}</span>}
          </div>
        </div>
      ),
    },
    actionsColumn(t('admin.actions'), (x) => <Menu label={t('admin.actions')} items={[
        { label: t('admin.dom_check'), icon: <RefreshCw />, onSelect: () => check.mutate(x.id) },
        // the full check only where it can work: a name the panel answers on
        { label: t(x.node_id != null || !x.enabled ? 'admin.cfc_run_proxied' : 'admin.cfc_run'), icon: <ShieldCheck />, onSelect: () => checkCf(x) },
        ...(isOwner && x.dns_managed ? [{ label: t('admin.dns_sync'), icon: <CloudCog />, onSelect: () => syncDNS.mutate(x.id) }] : []),
        ...(isOwner ? [
          { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setEditing(x) },
          'separator' as const,
          {
            label: t('admin.delete'), icon: <Trash2 />, danger: true,
            onSelect: () => deleteWith({ title: t('admin.dom_delete', { host: x.host }), action: () => del.mutateAsync(x) }),
          },
        ] : []),
      ]} />,
    ),
  ];

  return (
    <div className="space-y-4">
      {left && (
        <Alert tone="warning" title={t('admin.dns_left', { host: left.host })} action={<Button size="sm" onClick={() => setLeft(null)}>{t('admin.close')}</Button>}>
          {t('admin.dns_left_text')} <span className="break-words">{left.error}</span>
        </Alert>
      )}
      <Card>
        <CardHeader icon={<Globe2 />} title={t('admin.dom_title')} description={t('admin.dom_sub')}
          actions={isOwner && <Button variant="primary" size="sm" icon={<Plus />} onClick={() => setEditing('new')}>{t('admin.dom_add')}</Button>} />
        {d && (
          <div className="border-b border-border px-4 py-2.5 text-[13px] text-text-2">
            {hasPanel ? t('admin.dom_panel_on', { public: d.public_host || '–' }) : t('admin.dom_panel_any')}
          </div>
        )}
        <DataTable rows={d?.domains} loading={q.isLoading} columns={columns} rowKey={(x) => x.id} onRowClick={isOwner ? (x) => setEditing(x) : undefined}
          empty={<EmptyState icon={<Globe2 />} title={t('admin.dom_empty')} description={t('admin.dom_empty_desc')} />} />
      </Card>
      <p className="px-1 text-[13px] text-muted">{t('admin.dom_dns_help')}</p>
      <CloudflareCard />
      {cfFor && <CloudflareCheckModal domain={cfFor} result={cf.data} loading={cf.isPending} onAgain={() => cf.mutate(cfFor.id)} onClose={() => setCfFor(null)} />}
      {editing && d && <DomainDrawer domain={editing === 'new' ? undefined : editing} onClose={() => setEditing(null)} />}
    </div>
  );
}

function DomainDrawer({ domain, onClose }: { domain?: Domain; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [host, setHost] = useState(domain?.host ?? '');
  const [roles, setRoles] = useState<Role[]>(domain?.roles ?? ['customer']);
  const [enabled, setEnabled] = useState(domain?.enabled ?? true);
  const [note, setNote] = useState(domain?.note ?? '');
  const dns = useDNS().data;
  const [managed, setManaged] = useState(domain?.dns_managed ?? false);
  const zone = dns ? zoneFor(dns.zones, host.trim().toLowerCase()) : undefined;
  const save = useMutation({
    mutationFn: () => {
      const body = { host, roles: roles.filter((r) => ROLES.includes(r)), enabled, note, dns_managed: managed };
      return domain ? api('PUT', `/api/admin/domains/${domain.id}`, body) : api('POST', '/api/admin/domains', body);
    },
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ['domains'] });
      const err = (r as { dns_error?: string } | undefined)?.dns_error;
      if (err) toast(t('admin.dns_failed', { error: err }), 'error'); else toast(t('admin.saved'));
      onClose();
    },
  });
  const toggle = (r: Role, on: boolean) => setRoles((x) => {
    let next = on ? [...x, r] : x.filter((y) => y !== r);
    if (on && r === 'shop') next = next.filter((y) => y !== 'panel'); // a shop domain never serves the panels
    if (on && r === 'panel') next = next.filter((y) => y !== 'shop');
    return next;
  });
  return (
    <Modal open onClose={onClose} onSubmit={() => save.mutate()} width={520} title={domain ? domain.host : t('admin.dom_add')} description={t('admin.dom_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={save.isPending} disabled={!host.trim()}>{t('admin.save')}</Button></>}>
      {save.error && <Alert tone="danger">{(save.error as Error).message}</Alert>}
      <Field label={t('admin.dom_col_host')} required hint={t('admin.dom_host_hint')}>
        {(id) => <Input id={id} value={host} onChange={(e) => setHost(e.target.value)} placeholder="cms.example.com" className="font-mono" autoFocus />}
      </Field>
      <fieldset className="space-y-3">
        <legend className="mb-1 text-sm font-medium text-text">{t('admin.dom_col_roles')}</legend>
        {ROLES.map((r) => (
          <Checkbox key={r} checked={roles.includes(r)} onChange={(on) => toggle(r, on)} label={t(`admin.dom_role_${r}`)} description={t(`admin.dom_role_${r}_desc`)} />
        ))}
      </fieldset>
      {roles.includes('login') && <p className="text-[13px] text-muted">{t('admin.dom_login_hint')}</p>}
      <Field label={t('admin.dom_note')}>{(id) => <Input id={id} value={note} maxLength={300} onChange={(e) => setNote(e.target.value)} />}</Field>
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.dom_enabled_desc')} />
      <Checkbox checked={managed} disabled={!dns?.connected || (!zone && !managed)} onChange={setManaged} label={t('admin.dns_manage')}
        description={!dns?.connected ? t('admin.dns_manage_off') : zone ? t('admin.dns_manage_desc', { zone: zone.name }) : t('admin.dns_no_zone')} />
    </Modal>
  );
}


/** Cloudflare: the API token (DNS edit) and the main server's address for its records. */
function CloudflareCard() {
  const { t } = useI18n();
  const { isOwner } = useAuth();
  const q = useDNS();
  const qc = useQueryClient();
  const toast = useToast();
  const d = q.data;
  const [token, setToken] = useState('');
  const [ip, setIp] = useState<string | null>(null);
  const put = useMutation({
    mutationFn: (body: { token?: string; main_ip?: string }) => api<DNSStatus>('PUT', '/api/admin/domains/dns', body),
    onSuccess: (r) => { qc.setQueryData(['domains-dns'], r); setToken(''); setIp(null); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  return (
    <Card>
      <CardHeader icon={<Cloud />} description={t('admin.dns_sub')}
        title={<span className="flex items-center gap-2">{t('admin.dns_title')}
          {d && <Badge tone={!d.connected ? 'neutral' : d.error ? 'danger' : 'success'} dot>{t(!d.connected ? 'admin.dns_not_connected' : d.error ? 'admin.dns_problem' : 'admin.dns_connected')}</Badge>}</span>} />
      <div className="space-y-4 p-4">
        {d?.error && <Alert tone="danger">{d.blocked_ip ? t('error.cloudflare_ip', { ip: d.blocked_ip }) : d.problem ? t(`error.cloudflare_${d.problem}`) : d.error}</Alert>}
        {d?.connected && (!d.error || d.zones.length > 0) && (
          <div className="flex flex-wrap items-center gap-1.5 text-[13px] text-text-2">
            <span>{t('admin.dns_zones', { n: d.zones.length })}</span>
            {d.zones.slice(0, 20).map((z) => <Badge key={z.id}>{z.name}</Badge>)}
          </div>
        )}
        {!!d?.refused_zones.length && <Alert tone="warning">{t('admin.dns_refused', { zones: d.refused_zones.join(', ') })}</Alert>}
        {isOwner && (
          <div className="grid gap-4 md:grid-cols-2">
            <Field label={t('admin.dns_token')} hint={t('admin.dns_token_hint')}>
              {(id) => (
                <div className="flex gap-2">
                  <div className="flex-1"><Input id={id} type="password" autoComplete="off" value={token} onChange={(e) => setToken(e.target.value)} placeholder={d?.connected ? '••••••••' : ''} className="font-mono" /></div>
                  <Button variant="primary" disabled={!token.trim()} loading={put.isPending} onClick={() => put.mutate({ token })}>{t('admin.dns_connect')}</Button>
                  {d?.connected && <Button variant="ghost" onClick={() => put.mutate({ token: '' })}>{t('admin.dns_disconnect')}</Button>}
                </div>
              )}
            </Field>
            <Field label={t('admin.dns_main_ip')} hint={d?.main_guess ? t('admin.dns_main_ip_hint', { ip: d.main_guess }) : t('admin.dns_main_ip_none')}>
              {(id) => (
                <div className="flex gap-2">
                  <div className="flex-1"><Input id={id} value={ip ?? d?.main_ip ?? ''} onChange={(e) => setIp(e.target.value)} placeholder={d?.main_guess || '203.0.113.10'} className="font-mono" /></div>
                  <Button disabled={ip === null} loading={put.isPending} onClick={() => put.mutate({ main_ip: ip ?? '' })}>{t('admin.save')}</Button>
                </div>
              )}
            </Field>
          </div>
        )}
      </div>
    </Card>
  );
}
