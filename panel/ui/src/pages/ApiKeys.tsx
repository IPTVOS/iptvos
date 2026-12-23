import { useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { BellRing, BookOpen, Code2, Copy, Download, KeyRound, Pencil, Plus, Puzzle, Store, Trash2, Webhook } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtBytes, fmtDate, fmtRelative } from '../lib/format';
import { useApiKeys, useCreateApiKey, useDeleteApiKey, useUpdateApiKey, useWhmcsModule, type ApiKey, type ApiScope } from '../lib/queries';
import { Alert, Badge, Button, Card, CardBody, CardGrid, CardHeader, Checkbox, Modal, PageHeader, Field, Input, Segmented, Select, Skeleton, Textarea, useConfirm, useToast, EmptyState } from '../components/ui';
import { NumberField } from './NumberField';

const SCOPES: ApiScope[] = ['lines:read', 'lines:write', 'packages:read', 'credits:read', 'account:read', 'account:admin', 'storefront:write', 'panel:login'];
// Presets of the key form; "custom" is any other choice of scopes. Sign-in
// links (panel:login) are never part of a preset: they are ticked by choice.
const PRESETS = {
  full: SCOPES.filter((s) => s !== 'panel:login'),
  whmcs: ['lines:read', 'lines:write', 'packages:read', 'credits:read'],
  read: ['lines:read', 'packages:read', 'credits:read', 'account:read'],
} satisfies Record<string, ApiScope[]>;
type Preset = keyof typeof PRESETS | 'custom';
const presetOf = (scopes: ApiScope[]): Preset =>
  (Object.keys(PRESETS) as (keyof typeof PRESETS)[]).find((p) => PRESETS[p].length === scopes.length && PRESETS[p].every((s) => scopes.includes(s))) ?? 'custom';
const scopeKey = (s: ApiScope) => s.replace(':', '_');
const ipLines = (text: string) => text.split(/[\s,]+/).map((v) => v.trim()).filter(Boolean);
// How long a new key works, in days (0 = never; the owner's choice of 20 Dec 2026, K-259).
const EXPIRY_DAYS = [0, 30, 60, 90, 365] as const;
const WEEK = 7 * 24 * 3600 * 1000;

/** "My account" card: personal API keys for shops and scripts. */
export function ApiKeysCard() {
  const { t, lang } = useI18n();
  const { isReseller } = useAuth();
  const keys = useApiKeys();
  const del = useDeleteApiKey();
  const toast = useToast();
  const confirm = useConfirm();
  const [creating, setCreating] = useState(false);
  const [editing, setEditing] = useState<ApiKey | null>(null);
  const [shown, setShown] = useState<string | null>(null);
  // false: the API is switched off for this account (panel setting, own switch or an account above)
  const apiEnabled = useQuery<boolean>({ queryKey: ['api-enabled'], queryFn: () => true, enabled: false, initialData: true }).data;

  const revoke = async (id: number, name: string) => {
    if (!(await confirm({ title: t('admin.apikey_revoke_title', { name }), description: t('admin.apikey_revoke_desc'), confirmLabel: t('admin.apikey_revoke'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    del.mutateAsync(id).then(() => toast(t('admin.apikey_revoked')), (e) => toast((e as Error).message, 'error'));
  };

  return (
    <Card className="mt-5">
      <CardHeader icon={<KeyRound />} title={t('admin.apikeys')}
        description={t('admin.apikeys_sub')}
        actions={<div className="flex gap-2">
          <Link to="/api-docs" className="inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-primary hover:bg-primary-soft"><BookOpen className="size-4" />{t('admin.apidocs')}</Link>
          <Button size="sm" icon={<Plus />} disabled={!apiEnabled} onClick={() => setCreating(true)}>{t('admin.apikey_new')}</Button>
        </div>} />
      <CardBody className="p-0">
        {!apiEnabled && <div className="px-5 pt-4"><Alert tone="warning">{t('admin.apikeys_disabled')}</Alert></div>}
        {(keys.data ?? []).length === 0 ? <EmptyState title={t('admin.apikeys_empty')} /> : (
          <ul className="divide-y divide-border">
            {keys.data!.map((k) => (
              <li key={k.id} className="flex flex-wrap items-center gap-3 px-5 py-3">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2">
                    <span className="font-medium text-text">{k.name}</span>
                    <Badge>{t(`admin.apikey_preset_${presetOf(k.scopes ?? [])}`)}</Badge>
                    {(k.allowed_ips ?? []).length > 0 && <Badge tone="info">{t('admin.apikey_ip_limited', { n: k.allowed_ips.length })}</Badge>}
                    <ExpiryBadge expiresAt={k.expires_at} />
                  </div>
                  <div className="text-xs text-muted"><code>{k.prefix}…</code> · {k.last_used_at ? t('admin.apikey_used', { time: fmtRelative(k.last_used_at, lang), ip: k.last_ip }) : t('admin.apikey_never')}</div>
                </div>
                <Button size="icon-sm" variant="ghost" icon={<Pencil />} onClick={() => setEditing(k)} aria-label={t('admin.apikey_edit')} />
                <Button size="icon-sm" variant="ghost" icon={<Trash2 />} onClick={() => revoke(k.id, k.name)} aria-label={t('admin.apikey_revoke')} />
              </li>
            ))}
          </ul>
        )}
      </CardBody>
      <WhmcsModuleDownload />
      {isReseller && <CreditsLowAlert />}
      {creating && <CreateDrawer onClose={() => setCreating(false)} onCreated={(key) => { setCreating(false); setShown(key); }} />}
      {editing && <EditDrawer apiKey={editing} onClose={() => setEditing(null)} />}
      {shown && <ShownDrawer apiKey={shown} onClose={() => setShown(null)} />}
    </Card>
  );
}

/**
 * Shop › WHMCS: connecting a WHMCS to this panel, step by step – what it is for and how it differs from the
 * storefront, the module of this release, a key of the WHMCS preset, and the server's fields in WHMCS (the module's
 * README says the same). The keys are the account's own (Account › API keys lists them all).
 */
export function WhmcsPage() {
  const { t } = useI18n();
  const keys = useApiKeys();
  const [creating, setCreating] = useState(false);
  const [shown, setShown] = useState<string | null>(null);
  const mine = (keys.data ?? []).filter((k) => presetOf(k.scopes ?? []) === 'whmcs');
  const host = window.location.host;
  return (
    <div className="space-y-5">
      <PageHeader title="WHMCS" description={t('admin.whmcs_page_sub')} icon={<Puzzle />} />
      <Card>
        <CardHeader title={t('admin.whmcs_vs_title')} icon={<Store />} />
        <CardBody><p className="max-w-3xl text-sm text-text-2">{t('admin.whmcs_vs_text')}</p></CardBody>
      </Card>
      <Card>
        <CardHeader title={t('admin.whmcs_step_module')} />
        <WhmcsModuleDownload />
      </Card>
      <Card>
        <CardHeader title={t('admin.whmcs_step_key')} description={t('admin.whmcs_step_key_text')}
          actions={<Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>{t('admin.whmcs_new_key')}</Button>} />
        <CardBody>
          {keys.isLoading ? <Skeleton className="h-10" /> : !mine.length ? <EmptyState title={t('admin.whmcs_keys_none')} /> : (
            <ul className="divide-y divide-border text-sm">
              {mine.map((k) => (
                <li key={k.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 py-2">
                  <KeyRound className="size-4 text-muted" aria-hidden />
                  <span className="font-medium text-text">{k.name}</span>
                  <span className="font-mono text-xs text-text-2">{k.prefix}…</span>
                  <span className="ml-auto text-xs text-text-2">{k.last_used_at ? t('admin.whmcs_key_used', { when: fmtRelative(k.last_used_at) }) : t('admin.whmcs_key_never')}</span>
                </li>
              ))}
            </ul>
          )}
        </CardBody>
      </Card>
      <Card>
        <CardHeader title={t('admin.whmcs_step_server')} description={t('admin.whmcs_step_server_text')} />
        <CardBody>
          <dl className="grid max-w-3xl gap-x-6 gap-y-2 text-sm sm:grid-cols-[10rem_1fr]">
            <dt className="text-text-2">Module</dt><dd className="font-medium text-text">IPTV OS</dd>
            <dt className="text-text-2">Hostname</dt><dd className="font-mono text-text">{host}</dd>
            <dt className="text-text-2">Password</dt><dd className="text-text">{t('admin.whmcs_field_password')}</dd>
            <dt className="text-text-2">Access Hash</dt><dd className="text-text">{t('admin.whmcs_field_hash')}</dd>
            <dt className="text-text-2">Secure</dt><dd className="text-text">{t('admin.whmcs_field_secure')}</dd>
          </dl>
          <p className="mt-3 max-w-3xl text-sm text-text-2">{t('admin.whmcs_step_test')}</p>
        </CardBody>
      </Card>
      {creating && <CreateDrawer preset="whmcs" onClose={() => setCreating(false)} onCreated={(key) => { setCreating(false); setShown(key); }} />}
      {shown && <ShownDrawer apiKey={shown} onClose={() => setShown(null)} />}
    </div>
  );
}

/** The WHMCS module that comes with this panel: unpacked into WHMCS, it provisions lines with a "WHMCS / provisioning" key. */
function WhmcsModuleDownload() {
  const { t } = useI18n();
  const toast = useToast();
  const mod = useWhmcsModule().data;
  if (!mod || mod.offered === false) return null; // before the module's release: nothing about it
  return (
    <div className="border-t border-border px-5 py-4">
      <div className="mb-1 flex items-center gap-2 text-[13px] font-medium text-text"><Puzzle className="size-4 text-muted" />{t('admin.whmcs_module')}</div>
      <p className="mb-3 text-[13px] text-text-2">{t('admin.whmcs_module_sub')}</p>
      {mod.available ? (
        <div className="flex flex-wrap items-center gap-3">
          <a href="/api/admin/whmcs-module/download" download={mod.file}
            className="inline-flex h-8 items-center gap-1.5 rounded-md border border-border px-2.5 text-[13px] font-medium text-text hover:bg-surface-2"><Download className="size-4" />{t('admin.download')}</a>
          <span className="text-xs text-muted">{t('admin.whmcs_module_file', { file: mod.file ?? '', version: mod.version ?? '', size: fmtBytes(mod.size) })}</span>
          {mod.sha256 && (
            <button type="button" className="font-mono text-xs text-muted hover:text-text" title={t('admin.copy')}
              onClick={() => navigator.clipboard.writeText(mod.sha256!).then(() => toast(t('admin.copied')))}>SHA-256 {mod.sha256.slice(0, 12)}…</button>
          )}
        </div>
      ) : <p className="text-[13px] text-muted">{t('admin.whmcs_module_none')}</p>}
    </div>
  );
}

/** Resellers: the balance below which a line charge sends credits.low (e-mail and webhook). */
function CreditsLowAlert() {
  const { t } = useI18n();
  const { admin } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const saved = admin?.credits_low_at ?? 0;
  const [at, setAt] = useState(saved);
  const [busy, setBusy] = useState(false);
  const save = () => {
    setBusy(true);
    api('PATCH', '/api/auth/me', { credits_low_at: at })
      .then(() => qc.invalidateQueries({ queryKey: ['me'] }).then(() => toast(t('admin.saved'))), (e) => toast((e as Error).message, 'error'))
      .finally(() => setBusy(false));
  };
  return (
    <div className="border-t border-border px-5 py-4">
      <div className="mb-2 flex items-center gap-2 text-[13px] font-medium text-text"><BellRing className="size-4 text-muted" />{t('admin.credits_low_title')}</div>
      <div className="flex flex-wrap items-end gap-3">
        <NumberField label={t('admin.credits_low_label')} hint={t('admin.credits_low_hint')} value={at} onChange={setAt} min={0} max={1000000} decimals={1} suffix={t('admin.credits_low_suffix')} />
        <Button size="sm" loading={busy} disabled={at === saved} onClick={save}>{t('admin.save')}</Button>
      </div>
    </div>
  );
}

/** When a key ends: nothing for a key that never does, a warning in its last week, red once it ended. */
function ExpiryBadge({ expiresAt }: { expiresAt: string | null }) {
  const { t, lang } = useI18n();
  if (!expiresAt) return null;
  const left = new Date(expiresAt).getTime() - Date.now();
  if (left <= 0) return <Badge tone="danger">{t('admin.apikey_expired')}</Badge>;
  return <Badge tone={left <= WEEK ? 'warning' : 'neutral'}>{t('admin.apikey_expires', { date: fmtDate(expiresAt, lang) })}</Badge>;
}

/** How long the key works: never, or a number of days from now; an edit may keep what it has (null). */
function KeyExpiry({ days, setDays, current }: { days: number | null; setDays: (d: number | null) => void; /** the edited key's expiry */ current?: string | null }) {
  const { t, lang } = useI18n();
  const label = (d: number) => (d === 0 ? t('admin.apikey_expiry_never') : d === 365 ? t('admin.apikey_expiry_year') : t('admin.apikey_expiry_days', { n: d }));
  const options = [...(current !== undefined ? [{ value: 'keep', label: t('admin.apikey_expiry_keep') }] : []), ...EXPIRY_DAYS.map((d) => ({ value: String(d), label: label(d) }))];
  const now = current === undefined ? null : !current ? t('admin.apikey_expiry_never')
    : new Date(current).getTime() <= Date.now() ? t('admin.apikey_expired') : t('admin.apikey_expires', { date: fmtDate(current, lang) });
  return (
    <Field label={t('admin.apikey_expiry')} hint={(now ? now + '. ' : '') + t('admin.apikey_expiry_hint')}>
      {(id) => (
        <Select id={id} className="w-full sm:w-60" value={days === null ? 'keep' : String(days)} onChange={(e) => setDays(e.target.value === 'keep' ? null : Number(e.target.value))}>
          {options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
        </Select>
      )}
    </Field>
  );
}

/** What a key may do (scopes, with presets) and where from (IP allow-list). */
function KeyAccess({ scopes, setScopes, ips, setIps }: { scopes: ApiScope[]; setScopes: (s: ApiScope[]) => void; ips: string; setIps: (v: string) => void }) {
  const { t } = useI18n();
  const preset = presetOf(scopes);
  const toggle = (s: ApiScope, on: boolean) => setScopes(SCOPES.filter((x) => (x === s ? on : scopes.includes(x))));
  return (
    <>
      <Field label={t('admin.apikey_access')} hint={t(`admin.apikey_preset_${preset}_desc`)}>
        {() => (
          <div className="space-y-3">
            <Segmented size="sm" value={preset} onChange={(p) => p !== 'custom' && setScopes([...PRESETS[p]])}
              options={(['full', 'whmcs', 'read', 'custom'] as const).map((p) => ({ value: p, label: t(`admin.apikey_preset_${p}`) }))} />
            <div className="space-y-2 rounded-md border border-border p-3">
              {SCOPES.map((s) => (
                <Checkbox key={s} checked={scopes.includes(s)} onChange={(on) => toggle(s, on)}
                  label={<span className="font-mono text-[13px]">{s}</span>} description={t(`admin.apikey_scope_${scopeKey(s)}`)} />
              ))}
            </div>
          </div>
        )}
      </Field>
      <Field label={t('admin.apikey_ips')} hint={t('admin.apikey_ips_hint')}>
        {(id) => <Textarea id={id} rows={3} value={ips} onChange={(e) => setIps(e.target.value)} placeholder={'203.0.113.10\n198.51.100.0/24'} className="font-mono text-[13px]" />}
      </Field>
    </>
  );
}

function CreateDrawer({ onClose, onCreated, preset = 'full' }: { onClose: () => void; onCreated: (key: string) => void; /** the access it opens with (the WHMCS page: its own preset) */ preset?: keyof typeof PRESETS }) {
  const { t } = useI18n();
  const create = useCreateApiKey();
  const [name, setName] = useState('');
  const [scopes, setScopes] = useState<ApiScope[]>([...PRESETS[preset]]);
  const [ips, setIps] = useState('');
  const [days, setDays] = useState<number | null>(0);
  const [error, setError] = useState<string | null>(null);
  const submit = () => create.mutateAsync({ name: name.trim(), scopes, allowed_ips: ipLines(ips), expires_days: days ?? 0 }).then((r) => onCreated(r.key), (e) => setError((e as Error).message));
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={520} title={t('admin.apikey_new')} description={t('admin.apikeys_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={create.isPending} disabled={!name.trim() || scopes.length === 0}>{t('admin.create')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <Field label={t('admin.name')} required hint={t('admin.apikey_name_hint')}>{(id) => <Input id={id} value={name} maxLength={60} autoFocus onChange={(e) => setName(e.target.value)} placeholder="WHMCS" />}</Field>
      <KeyAccess scopes={scopes} setScopes={setScopes} ips={ips} setIps={setIps} />
      <KeyExpiry days={days} setDays={setDays} />
    </Modal>
  );
}

function EditDrawer({ apiKey, onClose }: { apiKey: ApiKey; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const update = useUpdateApiKey();
  const [scopes, setScopes] = useState<ApiScope[]>(apiKey.scopes ?? []);
  const [ips, setIps] = useState((apiKey.allowed_ips ?? []).join('\n'));
  const [days, setDays] = useState<number | null>(null);
  const [error, setError] = useState<string | null>(null);
  const submit = () => update.mutateAsync({ id: apiKey.id, scopes, allowed_ips: ipLines(ips), ...(days === null ? {} : { expires_days: days }) })
    .then(() => { toast(t('admin.saved')); onClose(); }, (e) => setError((e as Error).message));
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={520} title={apiKey.name} description={<code>{apiKey.prefix}…</code>}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={update.isPending} disabled={scopes.length === 0}>{t('admin.save')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <KeyAccess scopes={scopes} setScopes={setScopes} ips={ips} setIps={setIps} />
      <KeyExpiry days={days} setDays={setDays} current={apiKey.expires_at ?? null} />
    </Modal>
  );
}

function ShownDrawer({ apiKey, onClose }: { apiKey: string; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  return (
    <Modal open onClose={onClose} width={560} title={t('admin.apikey_created')} footer={<Button variant="primary" onClick={onClose}>{t('admin.done')}</Button>}>
      <Alert tone="warning">{t('admin.apikey_once')}</Alert>
      <div className="flex gap-2">
        <code className="min-w-0 flex-1 rounded-md border border-border bg-surface-2 px-3 py-2 font-mono text-[13px] break-all select-all">{apiKey}</code>
        <Button icon={<Copy />} onClick={() => navigator.clipboard.writeText(apiKey).then(() => toast(t('admin.copied')))}>{t('admin.copy')}</Button>
      </div>
    </Modal>
  );
}

const ENDPOINTS: { method: string; path: string; key: string; body?: string; staff?: boolean }[] = [
  { method: 'GET', path: '/api/auth/me', key: 'me' },
  { method: 'GET', path: '/api/auth/credits', key: 'credits' },
  { method: 'GET', path: '/api/admin/packages', key: 'packages' },
  { method: 'GET', path: '/api/admin/lines', key: 'lines' },
  { method: 'POST', path: '/api/admin/lines', key: 'create', body: '{"username":"kunde42","password":"S3cret-pass","package_id":1,"notes":"Order 1001"}' },
  { method: 'POST', path: '/api/admin/lines/{id}/extend', key: 'extend', body: '{"package_id":1}' },
  { method: 'PATCH', path: '/api/admin/lines/{id}', key: 'update', body: '{"status":"disabled"}' },
  { method: 'GET', path: '/api/admin/lines/{id}/access', key: 'access' },
  { method: 'GET', path: '/api/admin/lines/{id}/ips', key: 'ips' },
  { method: 'DELETE', path: '/api/admin/lines/{id}', key: 'delete' },
  { method: 'POST', path: '/api/admin/lines/bulk', key: 'bulk', body: '{"ids":[12,13],"action":"extend","package_id":1}' },
  { method: 'POST', path: '/api/admin/webhooks', key: 'webhook', body: '{"url":"https://shop.example.com/iptvos","events":["line.created","line.expired"]}' },
];

const VERIFY = `// Node.js: check the signature before trusting a webhook
const crypto = require('crypto');
function valid(rawBody, header, secret) {
  const sig = 'sha256=' + crypto.createHmac('sha256', secret).update(rawBody).digest('hex');
  return header.length === sig.length && crypto.timingSafeEqual(Buffer.from(header), Buffer.from(sig));
}
// valid(req.rawBody, req.headers['x-iptvos-signature'], 'whsec_…')

// PHP
// $ok = hash_equals('sha256=' . hash_hmac('sha256', file_get_contents('php://input'), $secret),
//                   $_SERVER['HTTP_X_IPTVOS_SIGNATURE']);`;

const methodTone: Record<string, 'success' | 'info' | 'warning' | 'danger'> = { GET: 'success', POST: 'info', PATCH: 'warning', DELETE: 'danger' };

/** Short API reference with ready-to-copy curl commands. */
export function ApiDocsPage() {
  const { t } = useI18n();
  const { isStaff } = useAuth();
  const toast = useToast();
  const base = location.origin;
  const curl = (e: (typeof ENDPOINTS)[number]) =>
    `curl -X ${e.method} ${base}${e.path.replace('{id}', '12')} \\\n  -H "Authorization: Bearer ipk_…"` + (e.body ? ` \\\n  -H "Content-Type: application/json" \\\n  -d '${e.body}'` : '');
  return (
    <div className="space-y-5">
      <div>
        <Link to="/account" className="mb-3 inline-block text-sm text-muted hover:text-text">← {t('admin.account_title')}</Link>
        <PageHeader icon={<Code2 />} title={t('admin.apidocs')} description={t('admin.apidocs_sub')} />
      </div>
      <Card>
        <CardBody className="space-y-2 text-[13px] text-text-2">
          <p>{t('admin.apidocs_auth')}</p>
          <p>{t('admin.apidocs_scope')}</p>
          <p>{t('admin.apidocs_errors')}</p>
          {isStaff && <p>{t('admin.apidocs_staff')}</p>}
        </CardBody>
      </Card>
      <ResellerAPIv1 />
      <SectionTitle title={t('admin.apidocs_panel')} sub={t('admin.apidocs_panel_sub')} />
      <CardGrid>
      {ENDPOINTS.map((e) => (
        <Card key={e.method + e.path}>
          <CardBody className="space-y-2">
            <div className="flex flex-wrap items-center gap-2">
              <Badge tone={methodTone[e.method]}>{e.method}</Badge>
              <code className="font-mono text-[13px] text-text">{e.path}</code>
            </div>
            <p className="text-[13px] text-text-2">{t(`admin.apidoc_${e.key}`)}</p>
            <div className="relative">
              <pre className="overflow-x-auto rounded-md border border-border bg-surface-2 p-3 pr-12 font-mono text-xs text-text">{curl(e)}</pre>
              <Button size="icon-sm" variant="ghost" icon={<Copy />} className="absolute top-1.5 right-1.5" aria-label={t('admin.copy')}
                onClick={() => navigator.clipboard.writeText(curl(e)).then(() => toast(t('admin.copied')))} />
            </div>
          </CardBody>
        </Card>
      ))}
      </CardGrid>
      <Card>
        <CardHeader icon={<Webhook />} title={t('admin.apidocs_hooks')} description={t('admin.apidocs_hooks_sub')} />
        <CardBody className="space-y-3 text-[13px] text-text-2">
          <p>{t('admin.apidocs_hooks_body')}</p>
          <p className="font-mono text-xs">line.created · line.updated · line.extended · line.deleted · line.expired · line.suspended · line.unsuspended · credits.low · order.paid · order.pending · customer.registered</p>
          <div className="relative">
            <pre className="overflow-x-auto rounded-md border border-border bg-surface-2 p-3 pr-12 font-mono text-xs text-text">{VERIFY}</pre>
            <Button size="icon-sm" variant="ghost" icon={<Copy />} className="absolute top-1.5 right-1.5" aria-label={t('admin.copy')}
              onClick={() => navigator.clipboard.writeText(VERIFY).then(() => toast(t('admin.copied')))} />
          </div>
        </CardBody>
      </Card>
    </div>
  );
}

function SectionTitle({ title, sub, action }: { title: string; sub: string; action?: ReactNode }) {
  return (
    <div className="flex flex-wrap items-end gap-3 pt-3">
      <div className="min-w-0 flex-1">
        <h2 className="text-[15px] font-semibold text-text">{title}</h2>
        <p className="text-[13px] text-muted">{sub}</p>
      </div>
      {action}
    </div>
  );
}

// The parts of openapi.json the reference shows.
interface OpenAPISchema { type?: string | string[]; enum?: string[]; description?: string; default?: unknown; properties?: Record<string, OpenAPISchema> }
interface OpenAPIOperation {
  summary: string; description: string; 'x-scope': string; 'x-errors': string[];
  parameters?: { $ref?: string }[];
  requestBody?: { required?: boolean; content: { 'application/json': { schema: OpenAPISchema & { required?: string[] }; example?: unknown } } };
}
interface OpenAPIDoc { info: { version: string }; paths: Record<string, Record<string, OpenAPIOperation>>; components: { schemas: { ErrorCode: { enum: string[] } } } }
const METHODS = ['get', 'post', 'patch', 'put', 'delete'];

/** Reseller API v1: the reference, read from the contract (/api/v1/openapi.json). */
function ResellerAPIv1() {
  const { t } = useI18n();
  const toast = useToast();
  const doc = useQuery({ queryKey: ['openapi-v1'], queryFn: () => fetch('/api/v1/openapi.json').then((r) => r.ok ? r.json() as Promise<OpenAPIDoc> : Promise.reject(new Error(r.statusText))), staleTime: Infinity });
  const base = location.origin + '/api/v1';
  const ops = Object.entries(doc.data?.paths ?? {}).flatMap(([path, item]) =>
    METHODS.filter((m) => item[m] && path !== '/openapi.json').map((m) => ({ method: m.toUpperCase(), path, op: item[m] })));
  const curl = (method: string, path: string, op: OpenAPIOperation) => {
    const ex = op.requestBody?.content['application/json'].example;
    const idem = op.parameters?.some((p) => p.$ref?.endsWith('/IdempotencyKey'));
    const last = path.split('/').pop() ?? '';
    const action = last.startsWith('{') ? 'terminate' : last === 'lines' ? 'create' : last;
    return `curl -X ${method} ${base}${path.replace('{id}', '12')} \\\n  -H "Authorization: Bearer ipk_…"`
      + (idem ? ` \\\n  -H "Idempotency-Key: whmcs:1042:${action}:1"` : '')
      + (ex ? ` \\\n  -H "Content-Type: application/json" \\\n  -d '${JSON.stringify(ex)}'` : '');
  };
  return (
    <>
      <SectionTitle title={t('admin.apiv1_title')} sub={t('admin.apiv1_sub')}
        action={<a href="/api/v1/openapi.json" download="iptvos-reseller-api-v1.json" className="inline-flex h-8 items-center gap-1.5 rounded-md px-2.5 text-[13px] font-medium text-primary hover:bg-primary-soft"><Download className="size-4" />openapi.json</a>} />
      <Card>
        <CardBody className="space-y-2 text-[13px] text-text-2">
          <p>{t('admin.apiv1_contract')}</p>
          <p>{t('admin.apiv1_idem')}</p>
          {doc.data && <p>{t('admin.apiv1_codes')} <span className="font-mono text-xs text-text">{doc.data.components.schemas.ErrorCode.enum.join(' · ')}</span></p>}
        </CardBody>
      </Card>
      {doc.isError && <Alert tone="danger">{(doc.error as Error).message}</Alert>}
      {doc.isPending ? <Skeleton className="h-40" /> : (
        <CardGrid>
          {ops.map(({ method, path, op }) => {
            const props = Object.entries(op.requestBody?.content['application/json'].schema.properties ?? {});
            const required = op.requestBody?.content['application/json'].schema.required ?? [];
            const cmd = curl(method, path, op);
            return (
              <Card key={method + path}>
                <CardBody className="space-y-2">
                  <div className="flex flex-wrap items-center gap-2">
                    <Badge tone={methodTone[method]}>{method}</Badge>
                    <code className="font-mono text-[13px] text-text">/api/v1{path}</code>
                    {op['x-scope'] && <Badge>{op['x-scope']}</Badge>}
                  </div>
                  <p className="text-[13px] font-medium text-text">{op.summary}</p>
                  <p className="text-[13px] text-text-2">{op.description}</p>
                  {props.length > 0 && (
                    <div className="text-[13px] text-text-2">
                      <span className="text-muted">{t('admin.apiv1_body')}: </span>
                      {props.map(([name, sch], i) => (
                        <span key={name}>{i > 0 && ', '}<code className="font-mono text-xs text-text">{name}{required.includes(name) ? '' : '?'}</code>
                          <span className="text-muted"> {sch.enum ? sch.enum.join('|') : String(sch.type ?? '')}</span></span>
                      ))}
                    </div>
                  )}
                  {op['x-errors'].length > 0 && <p className="text-[13px] text-text-2"><span className="text-muted">{t('admin.apiv1_errors')}: </span><span className="font-mono text-xs">{op['x-errors'].join(' · ')}</span></p>}
                  <div className="relative">
                    <pre className="overflow-x-auto rounded-md border border-border bg-surface-2 p-3 pr-12 font-mono text-xs text-text">{cmd}</pre>
                    <Button size="icon-sm" variant="ghost" icon={<Copy />} className="absolute top-1.5 right-1.5" aria-label={t('admin.copy')}
                      onClick={() => navigator.clipboard.writeText(cmd).then(() => toast(t('admin.copied')))} />
                  </div>
                </CardBody>
              </Card>
            );
          })}
        </CardGrid>
      )}
    </>
  );
}
