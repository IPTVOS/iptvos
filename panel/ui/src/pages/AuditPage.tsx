import { Fragment, useEffect, useState } from 'react';
import { Link } from 'react-router';
import { ChevronRight, Eraser, History } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtBytes, fmtDate, fmtRelative } from '../lib/format';
import { useAuth } from '../lib/auth';
import { useAudit, useAuditFacets, useAuditPrune, useAuditSummary, type AuditQuery } from '../lib/queries';
import type { AuditEntry } from '../lib/types';
import { Alert, Badge, Button, Card, EmptyState, PageHeader, SearchInput, Select, Skeleton, Toolbar, cn, useConfirm, useToast, type Tone } from '../components/ui';
import { HostFlag } from '../components/HostFlag';

const verbTone = (action: string, status: number): Tone => {
  if (status >= 400) return 'danger';
  if (action.endsWith('.delete') || action.includes('failed')) return 'danger';
  if (action.endsWith('.create') || action === 'auth.login') return 'success';
  if (action.endsWith('.update')) return 'info';
  return 'neutral';
};

/** "lines.update" -> "Lines · updated" (translated when a key exists). */
function useActionLabel() {
  const { t } = useI18n();
  return (action: string) => {
    const [res = '', verb = ''] = action.split('.');
    const tr = (k: string, fallback: string) => { const v = t(k); return v === k ? fallback : v; };
    const resLabel = tr(`admin.audit_res_${res}`, res.replace(/_/g, ' '));
    return verb ? `${resLabel} · ${tr(`admin.audit_verb_${verb}`, verb.replace(/_/g, ' '))}` : resLabel;
  };
}

/** A short name for the browser or app that sent the request. */
function device(ua: string) {
  const os = /Windows/.test(ua) ? 'Windows' : /Android/.test(ua) ? 'Android' : /iPhone|iPad/.test(ua) ? 'iOS' : /Mac OS X/.test(ua) ? 'macOS' : /Linux/.test(ua) ? 'Linux' : '';
  const br = /Edg\//.test(ua) ? 'Edge' : /OPR\//.test(ua) ? 'Opera' : /Firefox\//.test(ua) ? 'Firefox' : /Chrome\//.test(ua) ? 'Chrome' : /Safari\//.test(ua) ? 'Safari' : '';
  return br || os ? [br, os].filter(Boolean).join(' · ') : ua.slice(0, 60);
}

/** How many things a bulk change touched ("ids": [...] or a cut list {items: n}). */
function bulkCount(e: AuditEntry): number {
  const d = e.details as Record<string, unknown>;
  if (!d || Array.isArray(d)) return 0;
  for (const k of ['ids', 'stream_ids', 'user_ids', 'line_ids', 'items']) {
    const v = d[k];
    if (Array.isArray(v)) return v.length;
    if (v && typeof v === 'object' && typeof (v as { items?: unknown }).items === 'number') return (v as { items: number }).items;
  }
  return 0;
}

function Details({ e }: { e: AuditEntry }) {
  const { t, lang } = useI18n();
  const d = e.details as Record<string, unknown>;
  const keys = d && !Array.isArray(d) ? Object.keys(d) : [];
  return (
    <div className="grid gap-3 bg-surface-2 px-4 py-3 text-[13px] sm:grid-cols-[1fr_auto]">
      <div className="min-w-0">
        {keys.length === 0 ? <span className="text-muted">{t('admin.audit_no_details')}</span> : (
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
            {keys.map((k) => (
              <Fragment key={k}>
                <dt className="font-mono text-xs text-muted">{k}</dt>
                <dd className="min-w-0 font-mono text-xs break-all text-text">{typeof d[k] === 'object' ? JSON.stringify(d[k]) : String(d[k])}</dd>
              </Fragment>
            ))}
          </dl>
        )}
      </div>
      <div className="text-xs text-muted sm:text-right">
        <div>{fmtDate(e.at, lang)} {new Date(e.at).toLocaleTimeString(lang)}</div>
        <div>{t('admin.audit_ip_http', { ip: e.ip || '–', status: e.status })}</div>
        {e.target_id && <div>{e.target_type} #{e.target_id}</div>}
        {e.method && <div className="font-mono">{e.method} {e.path}</div>}
        {e.user_agent && <div className="max-w-72 truncate sm:ml-auto" title={e.user_agent}>{device(e.user_agent)}</div>}
      </div>
    </div>
  );
}

export function AuditPage() {
  const { t, lang } = useI18n();
  const label = useActionLabel();
  const facets = useAuditFacets();
  const [q, setQ] = useState('');
  const [f, setF] = useState<AuditQuery>({ q: '', actor: '', type: '', since: '' });
  const [pages, setPages] = useState<number[]>([0]); // keyset cursors
  const [open, setOpen] = useState<number | null>(null);
  useEffect(() => { const h = setTimeout(() => setF((p) => ({ ...p, q })), 300); return () => clearTimeout(h); }, [q]);
  useEffect(() => setPages([0]), [f]);
  const before = pages[pages.length - 1];
  const list = useAudit(f, before);
  const summary = useAuditSummary(f, before);
  const sum = summary.data;
  const rows = list.data ?? [];
  const { isOwner } = useAuth();
  const prune = useAuditPrune();
  const confirm = useConfirm();
  const toast = useToast();
  const [olderThan, setOlderThan] = useState(90);
  const page = sum && !summary.isPlaceholderData ? Math.floor(sum.newer / 100) + 1 : pages.length;
  const pageCount = sum ? Math.max(1, Math.ceil(sum.matching / 100)) : 0;
  const deleteOld = async () => {
    const all = olderThan === 0;
    if (!(await confirm({ title: all ? t('admin.audit_clear_all') : t('admin.audit_delete_older', { n: olderThan }), description: t('admin.audit_delete_desc'),
      confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    prune.mutateAsync(olderThan).then((r) => { toast(t('admin.audit_deleted', { n: r.deleted.toLocaleString(lang) })); setPages([0]); }, (e) => toast((e as Error).message, 'error'));
  };
  const sinceOpts: [string, string][] = [['', t('admin.audit_any_time')], ['1', t('admin.audit_24h')], ['7', t('admin.audit_7d')], ['30', t('admin.audit_30d')]];

  return (
    <>
      <PageHeader title={t('admin.nav_audit')} description={t('admin.audit_sub')} />
      {/* how big the log is, how long it is kept, and making it smaller */}
      <Card className="mb-4">
        <div className="flex flex-wrap items-center gap-x-6 gap-y-3 px-5 py-3">
          <dl className="flex flex-wrap gap-x-6 gap-y-1 text-[13px]">
            <div><dt className="text-xs text-muted">{t('admin.audit_entries')}</dt><dd className="tabular text-base font-semibold text-text">{sum ? sum.total.toLocaleString(lang) : '–'}</dd></div>
            <div><dt className="text-xs text-muted">{t('admin.audit_size')}</dt><dd className="tabular text-base font-semibold text-text">{sum ? fmtBytes(sum.bytes) : '–'}</dd></div>
            <div><dt className="text-xs text-muted">{t('admin.audit_oldest')}</dt><dd className="text-base font-semibold text-text">{sum?.oldest ? fmtDate(sum.oldest, lang) : '–'}</dd></div>
            <div><dt className="text-xs text-muted">{t('admin.audit_kept')}</dt><dd className="text-base font-semibold text-text">
              {sum ? (sum.retain_days > 0 ? t('admin.audit_kept_days', { n: sum.retain_days }) : t('admin.audit_kept_forever')) : '–'}
              <Link to="/settings#data" className="ml-2 text-xs font-normal text-primary hover:underline">{t('admin.audit_kept_change')}</Link></dd></div>
          </dl>
          {isOwner && (
            <div className="ml-auto flex items-center gap-2">
              <Select value={olderThan} onChange={(e) => setOlderThan(Number(e.target.value))} aria-label={t('admin.audit_delete_label')} className="w-48!">
                {[30, 90, 180, 365].map((d) => <option key={d} value={d}>{t('admin.audit_delete_older', { n: d })}</option>)}
                <option value={0}>{t('admin.audit_clear_all')}</option>
              </Select>
              <Button size="sm" variant="danger-ghost" icon={<Eraser />} loading={prune.isPending} onClick={deleteOld}>{t('admin.delete')}</Button>
            </div>
          )}
        </div>
      </Card>
      <Card>
        <Toolbar>
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.audit_search')} className="w-full sm:w-72" />
          <Select value={f.actor} onChange={(e) => setF({ ...f, actor: e.target.value })} aria-label={t('admin.audit_actor')} className="w-40">
            <option value="">{t('admin.audit_all_actors')}</option>
            {(facets.data?.actors ?? []).map((a) => <option key={a} value={a}>{a}</option>)}
          </Select>
          <Select value={f.type} onChange={(e) => setF({ ...f, type: e.target.value })} aria-label={t('admin.audit_area')} className="w-40">
            <option value="">{t('admin.audit_all_areas')}</option>
            {(facets.data?.types ?? []).map((a) => <option key={a} value={a}>{label(`${a}.x`).split(' · ')[0]}</option>)}
          </Select>
          <Select value={f.since ? String(Math.round((Date.now() - Date.parse(f.since)) / 86400000)) : ''} aria-label={t('admin.audit_period')} className="w-36"
            onChange={(e) => setF({ ...f, since: e.target.value ? new Date(Date.now() - Number(e.target.value) * 86400000).toISOString() : '' })}>
            {sinceOpts.map(([v, l]) => <option key={v} value={v}>{l}</option>)}
          </Select>
        </Toolbar>
        {list.isLoading && <div className="space-y-2 p-4">{[0, 1, 2, 3, 4].map((i) => <Skeleton key={i} className="h-8" />)}</div>}
        {list.isError && <div className="p-4"><Alert tone="danger">{list.error.message}</Alert></div>}
        {!list.isLoading && !list.isError && rows.length === 0 && <EmptyState icon={<History />} title={t('admin.audit_empty')} />}
        <ul className="divide-y divide-border">
          {rows.map((e) => (
            <li key={e.id}>
              <button type="button" onClick={() => setOpen(open === e.id ? null : e.id)} className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-4 py-2.5 text-left hover:bg-surface-2 sm:flex-nowrap">
                <ChevronRight className={cn('size-3.5 shrink-0 text-muted transition-transform', open === e.id && 'rotate-90')} />
                <span className="w-20 shrink-0 text-xs text-muted tabular sm:w-28" title={new Date(e.at).toLocaleString(lang)}>{fmtRelative(e.at, lang)}</span>
                <span className="w-32 shrink-0 truncate text-[13px] font-medium text-text sm:w-36">{e.actor}{e.role && <span className="ml-1 text-xs font-normal text-muted">{e.role}</span>}</span>
                <Badge tone={verbTone(e.action, e.status)}>{label(e.action)}</Badge>
                <span className="min-w-0 flex-1 truncate text-[13px] text-text-2">
                  {e.name_now ? <span className="italic" title={t('admin.audit_name_now')}>{e.target_name}</span> : e.target_name || (e.target_id ? `#${e.target_id}` : '')}
                  {bulkCount(e) > 0 && <span className="ml-1 text-xs text-muted">{t('admin.audit_items', { n: bulkCount(e) })}</span>}
                </span>
                <span className="hidden shrink-0 items-center gap-1.5 font-mono text-xs text-muted md:inline-flex">{e.ip && <HostFlag host={e.ip} />}{e.ip}</span>
              </button>
              {open === e.id && <Details e={e} />}
            </li>
          ))}
        </ul>
        <div className="flex flex-wrap items-center justify-between gap-2 border-t border-border p-3">
          <Button size="sm" disabled={pages.length === 1} onClick={() => setPages(pages.slice(0, -1))}>{t('admin.newer')}</Button>
          {sum && <span className="text-xs text-muted tabular">{t('admin.audit_page', { page, pages: pageCount, n: sum.matching.toLocaleString(lang) })}</span>}
          <Button size="sm" disabled={rows.length < 100} onClick={() => setPages([...pages, rows[rows.length - 1].id])}>{t('admin.older')}</Button>
        </div>
      </Card>
    </>
  );
}
