import { useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArchiveRestore, Copy, ExternalLink, Globe, LayoutTemplate, Pencil, Plus, Receipt, RotateCcw, ShoppingBag, Trash2, Users, XCircle } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtDate } from '../../lib/format';
import { fmtMoney } from '../../lib/money';
import {
  Alert, Button, Card, CardBody, CardHeader, EmptyState, Field, FormModal, Input, Menu, PageHeader, Skeleton, Switch, buttonClass, cn,
  useConfirmAction, useToast, useToastError,
} from '../../components/ui';
import { sfApi, useStorefronts, type ListData, type StorefrontRow } from './api';
import { SfLogo, StatusPill, errText } from './shared';
import { DeleteDialog, ResetDialog } from './LifeDialogs';

// /storefronts – the branded shops of the panel: the account's own as cards,
// the closed ones (kept 30 days), for the operator's staff the resellers'
// ones, for a reseller those of its sub-resellers. Storefronts are free and
// open (K-97, K-128): no limit, no slots.

const KEEP_DAYS = 30;

/** How a storefront is doing at a glance, from what the list knows: published without an address or too close to another one is red. */

/** Where a storefront is seen live: the default one, while it still shows the shop app, under /shop. */
export const liveURL = (f: { primary_host: string; is_default: boolean; landing: string }) =>
  `https://${f.primary_host}${f.is_default && f.landing === 'spa' ? '/shop' : ''}`;

function healthOf(f: StorefrontRow): 'ok' | 'warn' | 'error' {
  const blocked = !f.distinct?.passed && (f.distinct?.reasons ?? []).some((r) => r.block);
  if (f.status === 'published') return !f.primary_host || blocked ? 'error' : 'ok';
  return !f.primary_host || blocked ? 'warn' : 'ok';
}
const dot = { ok: 'bg-success', warn: 'bg-warning', error: 'bg-danger' };

/** The storefronts. embedded: a tab of the shop page (its header is the page's; the buttons stay). */
export function StorefrontsPage({ embedded = false }: { embedded?: boolean }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const q = useStorefronts();
  const settings = useQuery({ queryKey: ['storefront-settings'], queryFn: sfApi.settings });
  const d = q.data;
  const all = d?.storefronts ?? [];
  const mine = (f: StorefrontRow) => (d?.reseller ? !f.sub : f.owner_id === null);
  const open = all.filter((f) => f.status !== 'disabled');
  const closed = all.filter((f) => f.status === 'disabled');
  const own = open.filter(mine);
  const others = open.filter((f) => !mine(f));
  const owners = [...new Set(others.map((f) => f.owner_name || `#${f.owner_id}`))];
  const canCreate = canWrite && (!d || d.can_create);
  // the operator's switch for the reseller storefronts sits in their card
  const extSwitch = !d?.reseller && !!settings.data?.can_edit;

  return (
    <>
      {(() => {
        const actions = <>
          {canCreate && <Link to="/storefronts/new" className={buttonClass({ variant: 'primary' })}><Plus />{t('admin.sf_new')}</Link>}
        </>;
        return embedded
          ? <div className="mb-4 flex flex-wrap items-center justify-between gap-3"><p className="text-sm text-text-2">{t('admin.sf_sub')}</p><div className="flex flex-wrap gap-2">{actions}</div></div>
          : <PageHeader title={t('admin.sf_title')} description={t('admin.sf_sub')} icon={<LayoutTemplate />} actions={actions} />;
      })()}
      {q.isError && <Alert tone="danger" action={<Button size="sm" onClick={() => q.refetch()}>{t('admin.retry')}</Button>}>{(q.error as Error).message}</Alert>}
      {q.isLoading && <div className="grid gap-5 md:grid-cols-2 2xl:grid-cols-3">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-56" />)}</div>}
      {d && (
        <div className="space-y-6">
          {own.length === 0
            ? <Card><EmptyState icon={<LayoutTemplate />} title={t('admin.sf_empty')} description={t('admin.sf_empty_desc')}
                action={canCreate && <Link to="/storefronts/new" className={buttonClass({ variant: 'primary' })}><Plus />{t('admin.sf_create_shop')}</Link>} /></Card>
            : <div className="grid gap-5 md:grid-cols-2 2xl:grid-cols-3">{own.map((f) => <StorefrontCard key={f.id} f={f} d={d} />)}</div>}

          {(others.length > 0 || extSwitch) && (
            <Card>
              <CardHeader icon={<Users />} title={t(d.reseller ? 'admin.sf_subs_title' : 'admin.sf_resellers_title')} description={t(d.reseller ? 'admin.sf_subs_sub' : 'admin.sf_resellers_sub')} />
              {extSwitch && <ExternalForResellers />}
              <div className="divide-y divide-border">
                {owners.map((o) => (
                  <div key={o}>
                    <p className="bg-surface-2 px-5 py-1.5 text-xs font-semibold tracking-wide text-muted uppercase">{o}</p>
                    {others.filter((f) => (f.owner_name || `#${f.owner_id}`) === o).map((f) => <Row key={f.id} f={f} d={d} />)}
                  </div>
                ))}
              </div>
            </Card>
          )}

          {closed.length > 0 && (
            <Card>
              <CardHeader icon={<XCircle />} accent="slate" title={t('admin.sf_closed_title')} description={t('admin.sf_closed_sub', { days: KEEP_DAYS })} />
              <div className="divide-y divide-border">{closed.map((f) => <Row key={f.id} f={f} d={d} closed />)}</div>
            </Card>
          )}
        </div>
      )}
    </>
  );
}

function useActions(f: StorefrontRow) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const run = useConfirmAction();
  const done = () => { qc.invalidateQueries({ queryKey: ['storefronts'] }); };
  return {
    close: () => run({
      title: t('admin.sf_close_title', { name: f.name }), danger: true, confirmLabel: t('admin.sf_close'), success: t('admin.sf_closed_done'),
      description: t('admin.sf_close_desc', { host: f.primary_host || t('admin.sf_no_domain'), days: KEEP_DAYS }),
      action: () => sfApi.close(f.id).then(done),
    }),
    restore: async () => {
      try { await sfApi.restore(f.id); done(); toast(t('admin.sf_restored')); } catch (e) { toast(errText(e, t), 'error'); }
    },
    remove: () => run({
      title: t('admin.sf_delete_title', { name: f.name }), description: t('admin.sf_delete_desc'), danger: true,
      action: () => sfApi.remove(f.id).then(done),
    }),
  };
}

function Figures({ f, lang }: { f: StorefrontRow; lang: string }) {
  const { t } = useI18n();
  const revenue = (f.revenue_30d ?? []).filter((m) => m.cents > 0);
  return (
    <dl className="grid grid-cols-3 gap-3 text-[13px]">
      <div><dt className="text-xs text-muted">{t('ui.an_visitors')}</dt><dd className="tabular font-semibold text-text">{f.visitors_30d ?? 0}</dd></div>
      <div><dt className="text-xs text-muted">{t('admin.sf_orders')}</dt><dd className="tabular font-semibold text-text">{f.orders_30d ?? 0}</dd></div>
      <div className="min-w-0"><dt className="text-xs text-muted">{t('ui.an_revenue')}</dt>
        <dd className="tabular truncate font-semibold text-text">{revenue.length ? revenue.map((m) => fmtMoney(m.cents, m.currency, lang)).join(' · ') : fmtMoney(0, f.currency, lang)}</dd></div>
    </dl>
  );
}

function StorefrontCard({ f, d }: { f: StorefrontRow; d: ListData }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const act = useActions(f);
  const [dup, setDup] = useState(false);
  const [dialog, setDialog] = useState<'reset' | 'delete' | null>(null);
  const h = healthOf(f);
  const theme = d.themes.find((x) => x.id === f.theme_id);
  return (
    <Card className="flex flex-col">
      <CardBody className="flex-1 space-y-4">
        <div className="flex items-start gap-3">
          <SfLogo sf={f} themes={d.themes} />
          <div className="min-w-0 flex-1">
            <Link to={`/storefronts/${f.id}`} className="block truncate text-[15px] font-semibold text-text hover:text-primary">{f.name}</Link>
            <p className="truncate text-xs text-muted">{theme?.name ?? f.theme_id} · {f.currency}{f.is_default ? ` · ${t('admin.sf_default')}` : ''}{f.is_template ? ` · ${t('admin.sf_template')}` : ''}</p>
          </div>
          <span title={t(`admin.sf_dot_${h}`)} className="mt-1.5 flex items-center"><span className={cn('size-2.5 rounded-full', dot[h])} /><span className="sr-only">{t(`admin.sf_dot_${h}`)}</span></span>
        </div>
        <div className="flex flex-wrap items-center gap-2">
          <StatusPill status={f.status} />
          {f.primary_host
            ? <span className="inline-flex min-w-0 items-center gap-1 text-[13px] text-text-2"><Globe className="size-3.5 shrink-0" /><code className="truncate">{f.primary_host}</code></span>
            : <span className="text-[13px] text-muted">{t('admin.sf_no_domain')}</span>}
        </div>
        <div>
          <p className="mb-1.5 text-[11px] font-semibold tracking-wide text-muted uppercase">{t('admin.sf_last_30')}</p>
          <Figures f={f} lang={lang} />
        </div>
      </CardBody>
      <div className="flex items-center gap-2 border-t border-border px-5 py-3">
        <Link to={`/storefronts/${f.id}`} className={buttonClass({ size: 'sm' })}><Pencil />{t(canWrite ? 'admin.edit' : 'admin.sf_open')}</Link>
        {f.status === 'published' && f.primary_host && <a href={liveURL(f)} target="_blank" rel="noreferrer" className={buttonClass({ size: 'sm', variant: 'ghost' })}><ExternalLink />{t('admin.sf_open_live')}</a>}
        <span className="flex-1" />
        {canWrite && <Menu label={t('admin.actions')} items={[
          { label: t('admin.sf_duplicate'), icon: <Copy />, onSelect: () => setDup(true) },
          'separator' as const,
          { label: t('admin.sf_reset'), icon: <RotateCcw />, danger: true, onSelect: () => setDialog('reset') },
          // the default storefront answers every host without one of its own: it is reset, never closed or deleted
          ...(f.is_default ? [] : [
            { label: t('admin.sf_close'), icon: <XCircle />, danger: true, onSelect: act.close },
            { label: t('admin.sf_delete_shop'), icon: <Trash2 />, danger: true, onSelect: () => setDialog('delete') },
          ]),
        ]} />}
      </div>
      {dup && <DuplicateDialog f={f} onClose={() => setDup(false)} />}
      {dialog === 'reset' && <ResetDialog f={f} themes={d.themes} onClose={() => setDialog(null)} />}
      {dialog === 'delete' && <DeleteDialog f={f} onClose={() => setDialog(null)} />}
    </Card>
  );
}

/** A storefront as a line: a reseller's one for the staff or a sub-reseller's for its reseller (close, reset, delete), or a closed one. */
function Row({ f, d, closed }: { f: StorefrontRow; d: ListData; closed?: boolean }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const act = useActions(f);
  const [dialog, setDialog] = useState<'reset' | 'delete' | null>(null);
  const own = d.reseller ? !f.sub : f.owner_id === null;
  const until = f.disabled_at ? new Date(new Date(f.disabled_at).getTime() + KEEP_DAYS * 86400_000).toISOString() : null;
  return (
    <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
      <SfLogo sf={f} themes={d.themes} size={32} />
      <div className="min-w-40 flex-1">
        <p className="truncate text-sm font-medium text-text">{f.name}{closed && !own && f.owner_name ? <span className="font-normal text-muted"> · {f.owner_name}</span> : null}</p>
        <p className="truncate text-xs text-muted">
          {closed ? t('admin.sf_closed_until', { closed: fmtDate(f.disabled_at, lang), until: fmtDate(until, lang) }) : f.primary_host || t('admin.sf_no_domain')}
        </p>
      </div>
      {!closed && <StatusPill status={f.status} />}
      {!closed && (
        <p className="tabular flex gap-4 text-[13px] text-text-2">
          <span className="inline-flex items-center gap-1" title={t('ui.an_visitors')}><Users className="size-3.5 text-muted" />{f.visitors_30d ?? 0}</span>
          <span className="inline-flex items-center gap-1" title={t('admin.sf_orders')}><ShoppingBag className="size-3.5 text-muted" />{f.orders_30d ?? 0}</span>
          <span className="inline-flex items-center gap-1" title={t('ui.an_revenue')}><Receipt className="size-3.5 text-muted" />
            {(f.revenue_30d ?? []).filter((m) => m.cents > 0).map((m) => fmtMoney(m.cents, m.currency, lang)).join(' · ') || '–'}</span>
        </p>
      )}
      {canWrite && (
        <div className="flex items-center gap-2">
          {!closed && f.status === 'published' && f.primary_host && <a href={liveURL(f)} target="_blank" rel="noreferrer" className={buttonClass({ size: 'icon-sm', variant: 'ghost' })} aria-label={t('admin.sf_open_live')} title={t('admin.sf_open_live')}><ExternalLink /></a>}
          {closed
            ? <>
                <Button size="sm" icon={<ArchiveRestore />} onClick={act.restore}>{t('admin.sf_restore')}</Button>
                <Button size="icon-sm" variant="danger-ghost" icon={<Trash2 />} aria-label={t('admin.delete')} title={t('admin.delete')} onClick={act.remove} />
              </>
            : <>
                <Button size="sm" variant="danger-ghost" icon={<XCircle />} onClick={act.close}>{t('admin.sf_close')}</Button>
                <Menu label={t('admin.actions')} items={[
                  { label: t('admin.sf_reset'), icon: <RotateCcw />, danger: true, onSelect: () => setDialog('reset') },
                  { label: t('admin.sf_delete_shop'), icon: <Trash2 />, danger: true, onSelect: () => setDialog('delete') },
                ]} />
              </>}
        </div>
      )}
      {dialog === 'reset' && <ResetDialog f={f} themes={d.themes} onClose={() => setDialog(null)} />}
      {dialog === 'delete' && <DeleteDialog f={f} onClose={() => setDialog(null)} />}
    </div>
  );
}

export function DuplicateDialog({ f, onClose }: { f: { id: number; name: string }; onClose: () => void }) {
  const { t } = useI18n();
  const nav = useNavigate();
  const qc = useQueryClient();
  const [name, setName] = useState('');
  return (
    <FormModal title={t('admin.sf_duplicate_title', { name: f.name })} description={t('admin.sf_duplicate_desc')} onClose={onClose} success={false}
      submitLabel={t('admin.sf_duplicate')} submitDisabled={!name.trim() || name.trim().toLowerCase() === f.name.trim().toLowerCase()}
      onSubmit={async () => {
        try {
          const made = await sfApi.duplicate(f.id, name.trim());
          qc.invalidateQueries({ queryKey: ['storefronts'] });
          nav(`/storefronts/${made.id}`);
        } catch (e) { throw new Error(errText(e, t)); }
      }}>
      <Field label={t('admin.sf_name')} hint={t('admin.sf_duplicate_name_hint')} required>{(id) => <Input id={id} autoFocus value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />}</Field>
    </FormModal>
  );
}

/** The operator's switch: may reseller storefronts send their buyers to another shop (e.g. WHMCS)? */
function ExternalForResellers() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const q = useQuery({ queryKey: ['storefront-settings'], queryFn: sfApi.settings });
  const [busy, setBusy] = useState(false);
  if (!q.data?.can_edit) return null;
  const save = async (v: boolean) => {
    setBusy(true);
    try {
      const r = await sfApi.saveSettings({ external_for_resellers: v });
      if (r) qc.setQueryData(['storefront-settings'], r);
      qc.invalidateQueries({ queryKey: ['storefront-settings'] });
      toast(t('admin.saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  return (
    <div className="border-b border-border px-5 py-4">
      <Switch checked={q.data.external_for_resellers} disabled={busy} onChange={save} label={t('admin.sf_ext_resellers')} description={t('admin.sf_ext_resellers_hint')} />
    </div>
  );
}
