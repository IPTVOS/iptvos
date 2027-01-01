import { useRef, useState } from 'react';
import { Contact, Eye, Gift, Plus, Trash2, X } from 'lucide-react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, openCustomerArea } from '../lib/api';
import { PANEL } from '../lib/panel';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useListParams, usePagedQuery } from '../lib/listState';
import { fmtDate, fmtRelative, isExpired } from '../lib/format';
import { fromFirstUse, waitingDays } from '../lib/lineStart';
import { fmtMoney, fmtMoneySums, type MoneySum } from '../lib/money';
import { useBillingSetup } from '../lib/queries';
import { useDebounced } from './import/plan';
import type { Order, User } from '../lib/types';
import {
  Alert, Badge, Button, Card, CopyField, DataTable, Modal, EmptyState, Field, Input, MoneyInput, PageHeader, RefreshButton, SearchInput, Segmented, Select, Switch, Textarea, Toolbar,
  useConfirm, useToast, type Column,
} from '../components/ui';

interface Customer {
  id: number;
  email: string;
  name: string;
  lang: string;
  status: 'active' | 'disabled';
  email_verified: boolean;
  notes: string;
  created_at: string;
  last_login_at: string | null;
  line_count: number;
  paid_cents: number;
  paid: MoneySum[]; // per currency
  order_count: number;
}

const NO_FILTERS = [] as const;

/** Customer accounts of the customer area: their lines and payments; paged, searched and sorted by the panel. */
export function CustomersPage() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const [creating, setCreating] = useState(false);
  const currency = useBillingSetup().data?.currency ?? 'EUR';
  const l = useListParams(NO_FILTERS, { sort: 'created', dir: 'desc' });
  const q = useDebounced(l.q.trim(), 250);
  const query = l.api();
  if (q) query.set('q', q); else query.delete('q');
  const list = usePagedQuery<Customer>('customers', '/api/admin/customers', query);
  const [open, setOpen] = useState<number | null>(null);
  const columns: Column<Customer>[] = [
    {
      key: 'email', header: t('admin.customer'), sortable: true,
      cell: (c) => (
        <div className="min-w-0">
          <div className="flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="min-w-0 font-medium break-all text-text">{c.email}</span>
            {!c.email_verified && <Badge tone="warning">{t('admin.customer_unverified')}</Badge>}
            {c.status === 'disabled' && <Badge tone="danger">{t('admin.status_disabled')}</Badge>}
          </div>
          {c.name && <div className="text-xs text-muted">{c.name}</div>}
        </div>
      ),
    },
    { key: 'lines', header: t('admin.nav_lines'), align: 'right', sortable: true, cell: (c) => <span className="tabular">{c.line_count}</span> },
    { key: 'paid', header: t('admin.customer_paid'), align: 'right', sortable: true, cell: (c) => <span className="tabular">{fmtMoneySums(c.paid, lang) || '–'}</span> },
    { key: 'created', header: t('admin.customer_since'), hideBelow: 'md', sortable: true, cell: (c) => <span className="text-text-2">{fmtDate(c.created_at, lang)}</span> },
    { key: 'login', header: t('admin.customer_last_login'), hideBelow: 'lg', sortable: true, cell: (c) => <span className="text-text-2">{c.last_login_at ? fmtRelative(c.last_login_at, lang) : '–'}</span> },
  ];
  return (
    <>
      <PageHeader title={t('admin.nav_customers')} description={t('admin.customers_sub')}
        actions={<><RefreshButton keys={['customers']} />{canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>{t('admin.new_customer')}</Button>}</>} />
      <Card>
        <Toolbar><div className="flex-1" /><SearchInput value={l.q} onChange={l.setQ} placeholder={t('admin.search')} /></Toolbar>
        {list.isError && <Alert tone="danger" className="m-4">{(list.error as Error).message}</Alert>}
        <DataTable rows={list.rows} columns={columns} rowKey={(c) => c.id} loading={list.isLoading} busy={list.busy}
          sort={l.sort} onSortChange={l.setSort} onRowClick={(c) => setOpen(c.id)}
          server={{ page: list.data?.page ?? l.page, perPage: l.perPage, total: list.total, onPage: l.setPage, onPerPage: l.setPerPage }}
          empty={q ? <EmptyState icon={<Contact />} title={t('admin.no_results')} />
            : <EmptyState icon={<Contact />} title={t('admin.no_customers')} description={t('admin.no_customers_desc')} />} />
      </Card>
      {open && <CustomerDrawer id={open} currency={currency} onClose={() => setOpen(null)} />}
      {creating && <NewCustomerDrawer onClose={() => setCreating(false)} onCreated={(id) => { setCreating(false); setOpen(id); }} />}
    </>
  );
}

function NewCustomerDrawer({ onClose, onCreated }: { onClose: () => void; onCreated: (id: number) => void }) {
  const { t, lang, supported, languageName } = useI18n();
  const { status } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const mail = !!status?.email_enabled;
  const [mode, setMode] = useState<'invite' | 'password'>(mail ? 'invite' : 'password');
  const [email, setEmail] = useState('');
  const [name, setName] = useState('');
  const [custLang, setCustLang] = useState(lang);
  const [password, setPassword] = useState('');
  const create = useMutation({
    mutationFn: () => api<Customer>('POST', '/api/admin/customers', { email, name, lang: custLang, ...(mode === 'invite' ? { invite: true } : { password }) }),
    onSuccess: (c) => {
      qc.invalidateQueries({ queryKey: ['customers'] });
      toast(mode === 'invite' ? t('admin.customer_invited', { email: c.email }) : t('admin.customer_created', { email: c.email }));
      onCreated(c.id);
    },
  });
  return (
    <Modal open onClose={onClose} onSubmit={() => create.mutate()} width={480} title={t('admin.new_customer')} description={t('admin.new_customer_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={create.isPending}>{t('admin.create')}</Button></>}>
      {create.error && <Alert tone="danger">{(create.error as Error).message}</Alert>}
      <Field label={t('account.email_label')} required>{(id) => <Input id={id} type="email" value={email} onChange={(e) => setEmail(e.target.value)} autoFocus required />}</Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('account.name')}>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} />}</Field>
        <Field label={t('admin.f_language')}>{(id) => <Select id={id} value={custLang} onChange={(e) => setCustLang(e.target.value)}>{supported.map((c) => <option key={c} value={c}>{languageName(c)}</option>)}</Select>}</Field>
      </div>
      {mail && <Segmented<'invite' | 'password'> value={mode} onChange={setMode} options={[
        { value: 'invite', label: t('admin.customer_mode_invite') }, { value: 'password', label: t('admin.customer_mode_password') },
      ]} />}
      {mode === 'invite'
        ? <p className="text-[13px] text-muted">{t('admin.customer_invite_desc')}</p>
        : <Field label={t('account.password')} required hint={t('admin.customer_set_password_hint')}>
            {(id) => <Input id={id} type="text" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" className="font-mono" required minLength={8} />}
          </Field>}
      <p className="text-[13px] text-muted">{t('admin.new_customer_lines_hint')}</p>
    </Modal>
  );
}

function CustomerDrawer({ id, currency, onClose }: { id: number; currency: string; onClose: () => void }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const detail = useQuery({ queryKey: ['customer', id], queryFn: () => api<{ customer: Customer; lines: User[]; orders: Order[] }>('GET', `/api/admin/customers/${id}`) });
  const refresh = () => { qc.invalidateQueries({ queryKey: ['customer', id] }); qc.invalidateQueries({ queryKey: ['customers'] }); qc.invalidateQueries({ queryKey: ['users'] }); };
  const patch = useMutation({ mutationFn: (body: Record<string, unknown>) => api('PATCH', `/api/admin/customers/${id}`, body), onSuccess: () => { refresh(); toast(t('admin.saved')); } });
  const addLine = useMutation({ mutationFn: (username: string) => api('POST', `/api/admin/customers/${id}/lines`, { username }), onSuccess: () => { refresh(); setUsername(''); } });
  const removeLine = useMutation({ mutationFn: (line: number) => api('DELETE', `/api/admin/customers/${id}/lines/${line}`), onSuccess: refresh });
  const del = useMutation({ mutationFn: () => api('DELETE', `/api/admin/customers/${id}`), onSuccess: () => { refresh(); onClose(); } });
  const [username, setUsername] = useState('');
  const [password, setPassword] = useState('');
  const [notes, setNotes] = useState<string | null>(null);
  // The notes are saved when the field is left and when the window closes: Escape leaves no field.
  const savingNotes = useRef<{ notes: string; done: Promise<unknown> } | null>(null);
  const saveNotes = async () => {
    if (notes === null || notes === detail.data?.customer.notes) return;
    if (savingNotes.current?.notes !== notes) {
      const done = patch.mutateAsync({ notes }).finally(() => { savingNotes.current = null; });
      savingNotes.current = { notes, done };
    }
    await savingNotes.current!.done;
  };
  // not saved: the window stays and says why; closing it once more leaves the text
  const unsaved = useRef<string | null>(null);
  const close = () => {
    if (notes !== null && unsaved.current === notes) { onClose(); return; }
    saveNotes().then(onClose, () => { unsaved.current = notes; });
  };
  const d = detail.data;
  const c = d?.customer;
  const unlink = async (l: User) => {
    if (await confirm({ title: t('admin.customer_remove_line'), description: l.username, confirmLabel: t('admin.remove'), cancelLabel: t('admin.cancel'), danger: true })) removeLine.mutate(l.id);
  };
  const remove = async () => {
    if (await confirm({ title: t('admin.delete_customer_title', { name: c?.email ?? '' }), description: t('admin.delete_customer_desc'), confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true })) del.mutate();
  };
  const err = patch.error ?? addLine.error ?? removeLine.error ?? del.error;
  return (
    <Modal open onClose={close} width={620} title={c?.email ?? '…'} description={c?.name || t('admin.customers_sub')}
      footer={<>{canWrite && <Button variant="danger-ghost" icon={<Trash2 />} onClick={remove} loading={del.isPending} className="mr-auto">{t('admin.delete')}</Button>}
        <Button icon={<Eye />} onClick={() => openCustomerArea(`/api/admin/customers/${id}/view-as`).catch((e) => toast((e as Error).message, 'error'))}>{t('admin.view_as_customer')}</Button>
        <Button variant="primary" onClick={close}>{t('admin.done')}</Button></>}>
      {err && <Alert tone="danger">{(err as Error).message}</Alert>}
      {c && <>
        <div className="grid grid-cols-2 gap-3 text-sm">
          <div><div className="text-xs text-muted">{t('admin.customer_since')}</div><div>{fmtDate(c.created_at, lang)}</div></div>
          <div><div className="text-xs text-muted">{t('admin.customer_last_login')}</div><div>{c.last_login_at ? fmtRelative(c.last_login_at, lang) : '–'}</div></div>
          <div><div className="text-xs text-muted">{t('admin.customer_paid')}</div><div className="tabular">{fmtMoneySums(c.paid, lang) || fmtMoney(0, currency, lang)} · {t('admin.n_orders', { n: c.order_count })}</div></div>
        </div>
        <div className="space-y-3 border-t border-border pt-5">
          <Switch checked={c.status === 'active'} disabled={!canWrite} onChange={(on) => patch.mutate({ status: on ? 'active' : 'disabled' })} label={t('admin.customer_active')} description={t('admin.customer_active_desc')} />
          <Switch checked={c.email_verified} disabled={!canWrite} onChange={(on) => patch.mutate({ email_verified: on })} label={t('admin.customer_verified')} description={t('admin.customer_verified_desc')} />
        </div>
        <section className="space-y-3 border-t border-border pt-5">
          <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.nav_lines')}</h3>
          {d.lines.length === 0 ? <EmptyState title={t('admin.customer_no_lines')} /> : (
            <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
              {d.lines.map((l) => (
                <li key={l.id} className="flex items-center gap-3 px-3 py-2">
                  <a href={`${PANEL.base}/lines/${l.id}/edit`} className="font-medium text-text hover:text-primary">{l.username}</a>
                  {l.kind === 'mag' && <Badge tone="info">MAG</Badge>}
                  <span className={isExpired(l.exp_date) ? 'text-xs text-warning' : 'text-xs text-muted'}>{l.start_hours && !isExpired(l.exp_date) ? fromFirstUse(waitingDays(l), t) : l.exp_date ? fmtDate(l.exp_date, lang) : t('admin.never')}</span>
                  {canWrite && <Button size="icon-sm" variant="ghost" className="ml-auto" icon={<X />} aria-label={t('admin.customer_remove_line')} loading={removeLine.isPending && removeLine.variables === l.id} onClick={() => unlink(l)} />}
                </li>
              ))}
            </ul>
          )}
          {canWrite && (
            <div className="flex gap-2">{/* not a <form>: the modal is one (nested forms never submit) */}
              <div className="flex-1"><Input value={username} onChange={(e) => setUsername(e.target.value)} placeholder={t('admin.customer_add_line_ph')}
                onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); e.stopPropagation(); if (username.trim()) addLine.mutate(username.trim()); } }} /></div>
              <Button type="button" icon={<Plus />} loading={addLine.isPending} onClick={() => { if (username.trim()) addLine.mutate(username.trim()); }}>{t('admin.customer_add_line')}</Button>
            </div>
          )}
        </section>
        <RewardsSection id={id} currency={currency} canWrite={canWrite} />
        {d.orders.length > 0 && (
          <section className="space-y-3 border-t border-border pt-5">
            <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.billing_orders')}</h3>
            <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
              {d.orders.map((o) => (
                <li key={o.id} className="flex items-center gap-3 px-3 py-2">
                  <span className="min-w-0 flex-1 truncate">{o.description}</span>
                  <span className="text-xs text-muted">{fmtDate(o.created_at, lang)}</span>
                  <span className="tabular">{fmtMoney(o.amount_cents, o.currency, lang)}</span>
                  <Badge tone={o.status === 'paid' ? 'success' : o.status === 'pending' ? 'warning' : 'neutral'} dot>{t(`admin.order_${o.status}`)}</Badge>
                </li>
              ))}
            </ul>
          </section>
        )}
        {canWrite && (
          <section className="space-y-4 border-t border-border pt-5">
            <Field label={t('admin.notes')} hint={t('admin.notes_hint')}>
              {(fid) => <Textarea id={fid} rows={2} value={notes ?? c.notes} onChange={(e) => setNotes(e.target.value)} onBlur={() => { saveNotes().catch(() => {}); }} />}
            </Field>
            <Field label={t('admin.customer_set_password')} hint={t('admin.customer_set_password_hint')}>
              {(fid) => (
                <div className="flex gap-2">
                  <div className="flex-1"><Input id={fid} type="text" value={password} onChange={(e) => setPassword(e.target.value)} autoComplete="off" className="font-mono" /></div>
                  <Button disabled={password.length < 8} onClick={() => patch.mutate({ password }, { onSuccess: () => setPassword('') })}>{t('admin.save')}</Button>
                </div>
              )}
            </Field>
            <CopyField label={t('admin.account_url')} value={`${location.origin}/account`} mono={false} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied_short')} />
          </section>
        )}
      </>}
    </Modal>
  );
}

/** The customer's reward balance and log; a manual change. */
function RewardsSection({ id, currency, canWrite }: { id: number; currency: string; canWrite: boolean }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const q = useQuery({ queryKey: ['customer-rewards', id], queryFn: () => api<{ stats: { balance_cents: number; earned_cents: number; invited: number; rewarded: number }; log: { id: number; delta: number; reason: string; order_ref?: string; other?: string; note?: string; created_at: string }[] }>('GET', `/api/admin/customers/${id}/rewards`) });
  const [amount, setAmount] = useState<number | null>(null); // cents
  const [booked, setBooked] = useState(0); // a new field after a booking: it holds the text typed
  const [note, setNote] = useState('');
  const adjust = useMutation({
    mutationFn: () => api('POST', `/api/admin/customers/${id}/rewards`, { delta: amount, note }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['customer-rewards', id] }); qc.invalidateQueries({ queryKey: ['customer', id] }); setAmount(null); setBooked((n) => n + 1); setNote(''); toast(t('admin.saved')); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const book = () => { if (amount && !adjust.isPending) adjust.mutate(); };
  const d = q.data;
  if (!d || (!canWrite && !d.stats.balance_cents && !d.log.length && !d.stats.invited)) return null;
  const money = (c: number) => fmtMoney(c, currency, lang);
  return (
    <section className="space-y-3 border-t border-border pt-5">
      <h3 className="flex items-center gap-1.5 text-xs font-semibold tracking-wide text-muted uppercase"><Gift className="size-3.5" />{t('admin.rw_tab')}</h3>
      <p className="text-sm text-text-2">{t('admin.rw_customer_stats', { balance: money(d.stats.balance_cents), earned: money(d.stats.earned_cents), invited: d.stats.invited, rewarded: d.stats.rewarded })}</p>
      {d.log.length > 0 && (
        <ul className="divide-y divide-border rounded-md border border-border text-[13px]">
          {d.log.slice(0, 20).map((e) => (
            <li key={e.id} className="flex items-center gap-3 px-3 py-1.5">
              <span className="min-w-0 flex-1 truncate">{t(`admin.rw_r_${e.reason}`)}{e.other ? ` · ${e.other}` : ''}{e.order_ref ? ` · ${e.order_ref.slice(0, 8)}` : ''}{e.note ? ` · ${e.note}` : ''}</span>
              <span className="text-xs text-muted">{fmtDate(e.created_at, lang)}</span>
              <span className={e.delta > 0 ? 'tabular text-success' : 'tabular'}>{e.delta > 0 ? '+' : ''}{money(e.delta)}</span>
            </li>
          ))}
        </ul>
      )}
      {canWrite && (
        <div className="flex flex-wrap gap-2" onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); e.stopPropagation(); book(); } }}>{/* inside the customer modal (a form): no nested <form> */}
          <div className="w-40"><MoneyInput key={booked} value={amount} onChange={setAmount} allowNegative currency={currency} locale={lang} placeholder="5 / -2" aria-label={t('admin.rw_adjust')} /></div>
          <div className="min-w-40 flex-1"><Input value={note} onChange={(e) => setNote(e.target.value)} placeholder={t('admin.rw_note_ph')} /></div>
          <Button type="button" loading={adjust.isPending} disabled={!amount} onClick={book}>{t('admin.rw_adjust')}</Button>
        </div>
      )}
    </section>
  );
}
