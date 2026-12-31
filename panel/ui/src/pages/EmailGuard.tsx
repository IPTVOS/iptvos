import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, CheckCircle2, MailX, RefreshCw, Search, ShieldCheck, Trash2 } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, FormBar, Input, Select, StatCard, Switch, useToast } from '../components/ui';

// Shop › E-mail protection (internal/admin/emailguard.go): no free trial for
// throwaway e-mail addresses – the panel's own lists (synced daily), its own
// rules, a check and what was refused.

interface Source { name: string; url: string; enabled: boolean; count: number; checked_at?: string; changed_at?: string; skipped?: number; error?: string }
interface Rule { domain: string; kind: 'block' | 'allow'; note: string; by: string; created_at: string }
interface Blocked { domain: string; reason: string; detail: string; context: string; at: string }
interface State {
  total: number; builtin: number; syncing: boolean; sources: Source[]; rules: Rule[]; recent: Blocked[]; top: { domain: string; n: number }[]; refused: number;
  config: { enabled: boolean };
}
interface Check { domain: string; verdict: { reason: string; matched?: string }; mx: string[]; refused: boolean; reason?: string; detail?: string; provider: boolean }

const KEY = ['email-guard'];

export function EmailGuardTab() {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: KEY, queryFn: () => api<State>('GET', '/api/admin/email-guard'), refetchInterval: (x) => (x.state.data?.syncing ? 3000 : 60_000) });
  const d = q.data;
  const reload = () => qc.invalidateQueries({ queryKey: KEY });
  const fail = (e: unknown) => toast(e instanceof ApiError ? e.message : String(e), 'error');
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!d) return null;
  const setConfig = async (c: State['config']) => { try { await api('PUT', '/api/admin/email-guard/config', c); reload(); } catch (e) { fail(e); } };
  const sync = async () => { try { await api('POST', '/api/admin/email-guard/sync'); toast(t('admin.eg_sync_started')); setTimeout(reload, 1500); } catch (e) { fail(e); } };
  const last = d.sources.map((s) => s.checked_at).filter(Boolean).sort().pop();
  const reasonText = (r: string) => t(`admin.eg_reason_${r.replace('-', '_')}`);
  return (
    <div className="space-y-4">
      <Card>
        <CardHeader icon={<MailX />} accent="red" title={t('admin.eg_title')} description={t('admin.eg_sub')} />
        <CardBody className="space-y-3">
          <Switch checked={d.config.enabled} onChange={(v) => setConfig({ ...d.config, enabled: v })} label={t('admin.eg_enabled')} description={t('admin.eg_enabled_hint')} />
          <p className="text-[13px] text-muted">{t('admin.eg_same_person')}</p>
        </CardBody>
      </Card>
      <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-4">
        <StatCard icon={<Ban />} label={t('admin.eg_stat_domains')} value={d.total.toLocaleString(lang)} sub={t('admin.eg_stat_domains_sub', { n: d.rules.filter((r) => r.kind === 'block').length })} />
        <StatCard icon={<RefreshCw />} label={t('admin.eg_stat_sync')} value={last ? fmtRelative(last, lang) : t('admin.eg_never')} sub={d.syncing ? t('admin.eg_syncing') : t('admin.eg_daily')} />
        <StatCard icon={<ShieldCheck />} label={t('admin.eg_stat_refused')} value={d.refused} sub={t('admin.eg_stat_refused_sub')} />
        <StatCard icon={<CheckCircle2 />} label={t('admin.eg_stat_allowed')} value={d.rules.filter((r) => r.kind === 'allow').length} sub={t('admin.eg_stat_allowed_sub')} />
      </div>
      <CheckCard reasonText={reasonText} />
      <div className="grid gap-4 xl:grid-cols-2">
        <SourcesCard sources={d.sources} syncing={d.syncing} onSync={sync} onSaved={reload} />
        <RulesCard rules={d.rules} onSaved={reload} />
      </div>
      <div className="grid gap-4 xl:grid-cols-[minmax(0,2fr)_minmax(0,1fr)]">
        <Card>
          <CardHeader title={t('admin.eg_recent')} description={t('admin.eg_recent_sub')} />
          <CardBody>
            {d.recent.length === 0 ? <EmptyState title={t('admin.eg_none_refused')} /> : (
              <div className="overflow-x-auto"><table className="w-full min-w-[28rem] text-sm">
                <thead><tr className="text-left text-xs text-muted"><th className="py-1.5 font-medium">{t('admin.eg_domain')}</th><th className="py-1.5 font-medium">{t('admin.eg_why')}</th><th className="py-1.5 text-right font-medium">{t('admin.eg_when')}</th></tr></thead>
                <tbody className="divide-y divide-border">
                  {d.recent.map((b, i) => (
                    <tr key={i}>
                      <td className="py-2 font-mono text-[13px] text-text">{b.domain}</td>
                      <td className="py-2 text-muted">{reasonText(b.reason)}{b.detail && <span className="text-xs"> · {b.detail}</span>}</td>
                      <td className="py-2 text-right text-xs text-muted">{fmtRelative(b.at, lang)}</td>
                    </tr>
                  ))}
                </tbody>
              </table></div>
            )}
          </CardBody>
        </Card>
        <Card>
          <CardHeader title={t('admin.eg_top')} />
          <CardBody>
            {d.top.length === 0 ? <p className="text-sm text-muted">–</p> : (
              <ul className="space-y-1.5 text-sm">{d.top.map((x) => <li key={x.domain} className="flex justify-between"><span className="font-mono text-[13px] text-text">{x.domain}</span><span className="tabular-nums text-muted">{x.n}</span></li>)}</ul>
            )}
          </CardBody>
        </Card>
      </div>
    </div>
  );
}

function CheckCard({ reasonText }: { reasonText: (r: string) => string }) {
  const { t } = useI18n();
  const [q, setQ] = useState('');
  const [res, setRes] = useState<Check | null>(null);
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const run = async () => {
    setBusy(true); setErr(''); setRes(null);
    try { setRes(await api<Check>('GET', `/api/admin/email-guard/check?q=${encodeURIComponent(q)}`)); }
    catch (e) { setErr(e instanceof ApiError ? e.message : String(e)); } finally { setBusy(false); }
  };
  return (
    <Card>
      <CardHeader title={t('admin.eg_check')} description={t('admin.eg_check_sub')} />
      <CardBody className="space-y-3">
        <form className="flex gap-2" onSubmit={(e) => { e.preventDefault(); if (q.trim()) run(); }}>
          <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder="name@example.com" className="max-w-md" aria-label={t('admin.eg_check')} />
          <Button type="submit" variant="primary" icon={<Search />} loading={busy}>{t('admin.eg_check_btn')}</Button>
        </form>
        {err && <Alert tone="danger">{err}</Alert>}
        {res && (
          <div className="space-y-1.5 rounded-lg border border-border p-4 text-sm">
            <p className="flex flex-wrap items-center gap-2"><span className="font-mono text-text">{res.domain}</span>
              {res.refused ? <Badge tone="danger" dot>{t('admin.eg_refused')}</Badge> : <Badge tone="success" dot>{t('admin.eg_accepted')}</Badge>}
              {res.provider && <Badge tone="info">{t('admin.eg_provider')}</Badge>}</p>
            {res.refused && <p className="text-muted">{reasonText(res.reason ?? '')}{res.detail && ` · ${res.detail}`}</p>}
            {res.verdict.reason === 'allow' && <p className="text-muted">{t('admin.eg_allowed_by', { domain: res.verdict.matched ?? res.domain })}</p>}
            <p className="text-xs text-muted">{t('admin.eg_mx', { list: res.mx.length ? res.mx.join(', ') : '–' })}</p>
          </div>
        )}
      </CardBody>
    </Card>
  );
}

function SourcesCard({ sources, syncing, onSync, onSaved }: { sources: Source[]; syncing: boolean; onSync: () => void; onSaved: () => void }) {
  const { t, lang } = useI18n();
  const toast = useToast();
  const base = sources.map(({ name, url, enabled }) => ({ name, url, enabled }));
  const [list, setList] = useState(base);
  const [add, setAdd] = useState({ name: '', url: '' });
  const dirty = JSON.stringify(list) !== JSON.stringify(base);
  const save = async () => {
    try { await api('PUT', '/api/admin/email-guard/sources', list); toast(t('admin.saved')); onSaved(); }
    catch (e) { toast(e instanceof ApiError ? e.message : String(e), 'error'); }
  };
  return (
    <form onSubmit={(e) => { e.preventDefault(); if (dirty) void save(); }}>
    <Card>
      <CardHeader title={t('admin.eg_lists')} description={t('admin.eg_lists_sub')}
        actions={<Button size="sm" icon={<RefreshCw />} loading={syncing} onClick={onSync}>{t('admin.eg_sync')}</Button>} />
      <CardBody className="space-y-3">
        {list.map((s, i) => {
          const st = sources.find((x) => x.name === s.name);
          return (
            <div key={s.name} className="rounded-lg border border-border p-3">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium text-text">{s.name}</span>
                {st?.error ? <Badge tone="danger">{t('admin.eg_error')}</Badge> : st?.count ? <Badge tone="success">{t('admin.eg_domains_n', { n: st.count.toLocaleString(lang) })}</Badge> : <Badge tone="neutral">{t('admin.eg_not_synced')}</Badge>}
                <span className="flex-1" />
                <Switch checked={s.enabled} onChange={(v) => setList(list.map((x, j) => (j === i ? { ...x, enabled: v } : x)))} label={t('admin.eg_on')} />
                <Button variant="ghost" size="icon-sm" icon={<Trash2 />} aria-label={t('admin.delete')} onClick={() => setList(list.filter((_, j) => j !== i))} />
              </div>
              <p className="mt-1 truncate font-mono text-xs text-muted" title={s.url}>{s.url}</p>
              {st?.checked_at && <p className="mt-1 text-xs text-muted">{t('admin.eg_checked', { when: fmtRelative(st.checked_at, lang) })}{st.skipped ? ` · ${t('admin.eg_skipped', { n: st.skipped })}` : ''}</p>}
              {st?.error && <p className="mt-1 text-xs text-danger">{st.error}</p>}
            </div>
          );
        })}
        <div className="grid gap-2 sm:grid-cols-[9rem_1fr_auto]">
          <Field label={t('admin.eg_list_name')}>{(id) => <Input id={id} value={add.name} onChange={(e) => setAdd({ ...add, name: e.target.value })} placeholder="my-list" />}</Field>
          <Field label={t('admin.eg_list_url')}>{(id) => <Input id={id} value={add.url} onChange={(e) => setAdd({ ...add, url: e.target.value })} placeholder="https://…/domains.txt" />}</Field>
          <div className="flex items-end"><Button disabled={!add.name || !add.url.startsWith('https://')} onClick={() => { setList([...list, { ...add, enabled: true }]); setAdd({ name: '', url: '' }); }}>{t('admin.add')}</Button></div>
        </div>
      </CardBody>
    </Card>
      <FormBar autoHide dirty={dirty} disabled={!dirty} onDiscard={() => setList(base)} />
    </form>
  );
}

function RulesCard({ rules, onSaved }: { rules: Rule[]; onSaved: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const [f, setF] = useState({ domain: '', kind: 'block', note: '' });
  const put = async () => {
    try { await api('PUT', '/api/admin/email-guard/rules', f); setF({ domain: '', kind: f.kind, note: '' }); toast(t('admin.saved')); onSaved(); }
    catch (e) { toast(e instanceof ApiError ? e.message : String(e), 'error'); }
  };
  const del = async (domain: string) => {
    try { await api('DELETE', `/api/admin/email-guard/rules/${encodeURIComponent(domain)}`); onSaved(); }
    catch (e) { toast(e instanceof ApiError ? e.message : String(e), 'error'); }
  };
  return (
    <Card>
      <CardHeader title={t('admin.eg_rules')} description={t('admin.eg_rules_sub')} />
      <CardBody className="space-y-3">
        <form className="grid gap-2 sm:grid-cols-[1fr_7.5rem_1fr_auto]" onSubmit={(e) => { e.preventDefault(); put(); }}>
          <Input value={f.domain} onChange={(e) => setF({ ...f, domain: e.target.value })} placeholder="example.com" aria-label={t('admin.eg_domain')} />
          <Select value={f.kind} onChange={(e) => setF({ ...f, kind: e.target.value })} aria-label={t('admin.eg_rule')}>
            <option value="block">{t('admin.eg_block')}</option><option value="allow">{t('admin.eg_allow')}</option>
          </Select>
          <Input value={f.note} onChange={(e) => setF({ ...f, note: e.target.value })} placeholder={t('admin.eg_note')} aria-label={t('admin.eg_note')} />
          <Button type="submit" variant="primary" disabled={!f.domain.trim()}>{t('admin.add')}</Button>
        </form>
        {rules.length === 0 ? <EmptyState title={t('admin.eg_no_rules')} /> : (
          <ul className="divide-y divide-border rounded-lg border border-border">
            {rules.map((r) => (
              <li key={r.domain} className="flex items-center gap-3 px-3 py-2 text-sm">
                <Badge tone={r.kind === 'block' ? 'danger' : 'success'}>{r.kind === 'block' ? t('admin.eg_block') : t('admin.eg_allow')}</Badge>
                <span className="font-mono text-[13px] text-text">{r.domain}</span>
                <span className="min-w-0 flex-1 truncate text-xs text-muted">{r.note}{r.by && ` · ${r.by}`}</span>
                <Button variant="ghost" size="icon-sm" icon={<Trash2 />} aria-label={t('admin.delete')} onClick={() => del(r.domain)} />
              </li>
            ))}
          </ul>
        )}
      </CardBody>
    </Card>
  );
}
