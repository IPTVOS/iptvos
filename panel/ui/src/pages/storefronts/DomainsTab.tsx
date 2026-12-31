import { useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Globe, Link2, Plus, RefreshCw, Star, Unlink } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, Input, Select, Skeleton, cn, useConfirmAction, useToast, useToastError, type Tone } from '../../components/ui';
import { sfApi, type SFDomain } from './api';
import type { EditorApi } from './shared';

// The addresses of a storefront: bind a verified domain of the panel that is
// still free, add a new host (the panel's usual DNS and certificate flow
// takes over), choose the main address, take one off.

const statusTone: Record<string, Tone> = { ok: 'success', dns_missing: 'danger', dns_mismatch: 'warning', tls: 'danger', unreachable: 'danger', other_service: 'danger', '': 'neutral' };
const HOST = /^(?=.{4,253}$)([a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?\.)+[a-z]{2,}$/;

const useDomains = (id: number) => useQuery({ queryKey: ['storefront-domains', id], queryFn: () => sfApi.domains(id) });

function useRefresh(id: number) {
  const qc = useQueryClient();
  return () => {
    qc.invalidateQueries({ queryKey: ['storefront-domains', id] });
    qc.invalidateQueries({ queryKey: ['storefront', id] });
    qc.invalidateQueries({ queryKey: ['storefronts'] });
  };
}

/** Certificate state of a bound host: the server says yes/no or names the problem. */
function tlsOf(d: SFDomain): { tone: Tone; key: string; detail?: string } {
  if (d.tls === true || d.tls === 'ok') return { tone: 'success', key: 'admin.sf_tls_ok' };
  if (d.tls === false || (typeof d.tls === 'string' && d.tls !== '' && d.tls !== 'pending')) return { tone: 'danger', key: 'admin.sf_tls_problem', detail: typeof d.tls === 'string' ? d.tls : undefined };
  return { tone: 'neutral', key: 'admin.sf_tls_pending' };
}

/** Gives a storefront an address: one of the panel's free domains, or a new host. */
export function DomainBinder({ id, disabled, onBound }: { id: number; disabled?: boolean; onBound?: () => void }) {
  const { t } = useI18n();
  const q = useDomains(id);
  const refresh = useRefresh(id);
  const toast = useToast();
  const toastError = useToastError();
  const [pick, setPick] = useState('');
  const [host, setHost] = useState('');
  const [busy, setBusy] = useState<'pick' | 'host' | null>(null);
  const first = (q.data?.domains.length ?? 0) === 0;
  const clean = host.trim().toLowerCase().replace(/^https?:\/\//, '').replace(/\/.*$/, '');
  const bind = async (which: 'pick' | 'host') => {
    setBusy(which);
    try {
      await sfApi.bindDomain(id, which === 'pick' ? { domain_id: Number(pick), primary: first } : { host: clean, primary: first });
      setPick(''); setHost('');
      refresh();
      toast(t(which === 'pick' ? 'admin.sf_dom_bound' : 'admin.sf_dom_added'));
      onBound?.();
    } catch (e) { toastError(e); } finally { setBusy(null); }
  };
  const available = q.data?.available ?? [];
  return (
    <div className="grid gap-5 md:grid-cols-2">
      <form className="space-y-2" onSubmit={(e) => { e.preventDefault(); if (pick) bind('pick'); }}>
        <Field label={t('admin.sf_dom_pick')} hint={available.length ? t('admin.sf_dom_pick_hint') : t('admin.sf_dom_pick_none')}>
          {(fid) => (
            <Select id={fid} value={pick} disabled={disabled || !available.length} onChange={(e) => setPick(e.target.value)}>
              <option value="">{available.length ? t('admin.sf_dom_choose') : '–'}</option>
              {available.map((a) => <option key={a.id} value={a.id}>{a.host}</option>)}
            </Select>
          )}
        </Field>
        <Button type="submit" size="sm" icon={<Link2 />} disabled={disabled || !pick} loading={busy === 'pick'}>{t('admin.sf_dom_bind')}</Button>
      </form>
      <form className="space-y-2" onSubmit={(e) => { e.preventDefault(); if (HOST.test(clean)) bind('host'); }}>
        <Field label={t('admin.sf_dom_new')} hint={t('admin.sf_dom_new_hint')} error={clean && !HOST.test(clean) ? t('admin.sf_dom_invalid') : null}>
          {(fid) => <Input id={fid} value={host} disabled={disabled} placeholder="shop.example.com" autoCapitalize="none" spellCheck={false} onChange={(e) => setHost(e.target.value)} />}
        </Field>
        <Button type="submit" size="sm" icon={<Plus />} disabled={disabled || !HOST.test(clean)} loading={busy === 'host'}>{t('admin.sf_dom_add')}</Button>
      </form>
    </div>
  );
}

export function DomainsTab({ ed }: { ed: EditorApi }) {
  const { t } = useI18n();
  const id = ed.sf.id;
  const q = useDomains(id);
  const refresh = useRefresh(id);
  const run = useConfirmAction();
  const toastError = useToastError();
  const [busy, setBusy] = useState<number | null>(null);
  const makePrimary = async (d: SFDomain) => {
    setBusy(d.id);
    try { await sfApi.primaryDomain(id, d.id); refresh(); } catch (e) { toastError(e); } finally { setBusy(null); }
  };
  const list = q.data?.domains ?? [];
  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<Globe />} title={t('admin.sf_dom_title')} description={t('admin.sf_dom_sub')}
          actions={<Button size="icon-sm" icon={<RefreshCw className={cn(q.isFetching && 'animate-spin')} />} aria-label={t('admin.refresh')} title={t('admin.refresh')} onClick={() => q.refetch()} />} />
        {q.isError && <CardBody><Alert tone="danger">{(q.error as Error).message}</Alert></CardBody>}
        {q.isLoading && <CardBody><Skeleton className="h-24" /></CardBody>}
        {q.data && list.length === 0 && <EmptyState icon={<Globe />} title={t('admin.sf_dom_empty')} description={t('admin.sf_dom_empty_desc')} />}
        {list.length > 0 && (
          <ul className="divide-y divide-border">
            {list.map((d) => {
              const tls = tlsOf(d);
              return (
                <li key={d.id} className="flex flex-wrap items-center gap-x-3 gap-y-2 px-5 py-3">
                  <code className="min-w-40 flex-1 truncate text-[13px] font-medium text-text">{d.host}</code>
                  {d.enabled === false && <span title={t('admin.sf_dom_waiting_hint')}><Badge tone="warning">{t('admin.sf_dom_waiting')}</Badge></span>}
                  {d.primary && <Badge tone="info"><Star className="size-3" />{t('admin.sf_dom_primary')}</Badge>}
                  <Badge tone={statusTone[d.status] ?? 'neutral'} dot>{t(`admin.dom_status_${d.status || 'none'}`)}</Badge>
                  <span title={tls.detail}><Badge tone={tls.tone}>{t(tls.key)}</Badge></span>
                  {!ed.ro && (
                    <span className="flex items-center gap-1">
                      {!d.primary && <Button size="sm" variant="ghost" icon={<Star />} loading={busy === d.id} onClick={() => makePrimary(d)}>{t('admin.sf_dom_make_primary')}</Button>}
                      <Button size="sm" variant="danger-ghost" icon={<Unlink />} onClick={() => run({
                        title: t('admin.sf_dom_unbind_title', { host: d.host }), description: t('admin.sf_dom_unbind_desc'), danger: true, confirmLabel: t('admin.sf_dom_unbind'),
                        action: () => sfApi.unbindDomain(id, d.id).then(refresh),
                      })}>{t('admin.sf_dom_unbind')}</Button>
                    </span>
                  )}
                </li>
              );
            })}
          </ul>
        )}
      </Card>
      {!ed.ro && (
        <Card>
          <CardHeader icon={<Plus />} title={t('admin.sf_dom_add_title')} description={t(ed.own ? 'admin.sf_dom_add_sub_reseller' : 'admin.sf_dom_add_sub')} />
          <CardBody><DomainBinder id={id} /></CardBody>
        </Card>
      )}
      <p className="px-1 text-[13px] text-muted">{t('admin.sf_dom_help')}</p>
    </div>
  );
}
