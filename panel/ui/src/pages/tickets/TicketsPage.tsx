import { lazy, Suspense } from 'react';
import { useNavigate, useSearchParams } from 'react-router';
import { Inbox, LifeBuoy, Plus } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtRelative } from '../../lib/format';
import { useListParams } from '../../lib/listState';
import { useTicketCounts, useTicketList, useTicketMeta, type Box, type Ticket } from '../../lib/tickets';
import { Button, Card, Checkbox, DataTable, EmptyState, PageHeader, SearchInput, Segmented, Select, Skeleton, Tabs, cn, type Column } from '../../components/ui';
import { PriorityBadge, SLABadge, StatusBadge, slaSort } from './parts';

const TicketStatsView = lazy(() => import('./TicketStats').then((m) => ({ default: m.TicketStatsView })));
const SavedRepliesView = lazy(() => import('./SavedReplies').then((m) => ({ default: m.SavedRepliesView })));
const TicketSettingsView = lazy(() => import('./TicketSettings').then((m) => ({ default: m.TicketSettingsView })));
const IncidentsView = lazy(() => import('./Incidents').then((m) => ({ default: m.IncidentsView })));
const KnowledgeBaseView = lazy(() => import('./KnowledgeBase').then((m) => ({ default: m.KnowledgeBaseView })));
const RulesView = lazy(() => import('./Rules').then((m) => ({ default: m.RulesView })));

type Tab = Box | 'incidents' | 'kb' | 'stats' | 'replies' | 'rules' | 'settings';
const STATUS = { active: 'open,pending,waiting', open: 'open', pending: 'pending', waiting: 'waiting', resolved: 'resolved', closed: 'closed', all: '' } as const;
type StatusFilter = keyof typeof STATUS;
const STATES = ['any', 'open', 'pending', 'waiting', 'resolved', 'closed'] as const;
const LIST_KEYS = ['category', 'priority', 'assignee', 'overdue'] as const;
const LIST_KEEP = ['tab'] as const;

/** Support: what this account handles, what it asked the tier above, its tree, statistics. */
export function TicketsPage() {
  const { t } = useI18n();
  const { isStaff, canWrite, admin, isOwner } = useAuth();
  const meta = useTicketMeta().data;
  const counts = useTicketCounts().data;
  const [params, setParams] = useSearchParams();
  const navigate = useNavigate();
  const role = admin?.role;
  const hasTree = isStaff || role === 'reseller'; // a reseller sees the tickets of its whole tree
  const tabs: Tab[] = isStaff ? ['handle', 'observe', 'incidents', 'kb', 'stats', 'replies', 'rules', ...(isOwner || role === 'admin' ? ['settings' as const] : [])]
    : ['handle', 'requested', ...(hasTree ? ['observe' as const] : []), 'incidents', 'kb', 'stats', 'replies', 'rules'];
  const tab = (tabs.includes(params.get('tab') as Tab) ? params.get('tab') : 'handle') as Tab;
  const setTab = (v: Tab) => setParams(v === 'handle' ? {} : { tab: v }, { replace: true });
  const canCreate = canWrite && (isStaff || !!meta?.escalate_to || (role === 'reseller' && !admin?.parent_id));

  return (
    <>
      <PageHeader title={t('admin.nav_tickets')} description={isStaff ? t('admin.tk_sub_team') : t('admin.tk_sub_account', { up: meta?.escalate_to ?? t('admin.tk_the_operator') })}
        actions={canCreate && <Button variant="primary" icon={<Plus />} onClick={() => navigate('/tickets/new')}>{t('admin.tk_new')}</Button>} />
      <Tabs value={tab} onChange={setTab} className="mb-4" items={tabs.map((v) => ({
        // "incidents" are the entries of the public status page (the team's own are under Monitor › Incidents)
        value: v, label: t(v === 'incidents' ? 'admin.tk_tab_status_page' : `admin.tk_tab_${v}${isStaff && v === 'observe' ? '_team' : ''}`),
        count: v === 'handle' ? counts?.open || undefined : v === 'requested' ? counts?.answered || undefined : undefined,
        alert: v === 'handle' ? !!counts?.unread : v === 'requested' ? !!counts?.answered : false,
      }))} />
      {(tab === 'handle' || tab === 'requested' || tab === 'observe') && <TicketList key={tab} box={tab} />}
      <Suspense fallback={<Skeleton className="h-64" />}>
        {tab === 'stats' && <TicketStatsView />}
        {tab === 'replies' && <SavedRepliesView />}
        {tab === 'settings' && <TicketSettingsView />}
        {tab === 'incidents' && <IncidentsView />}
        {tab === 'kb' && <KnowledgeBaseView />}
        {tab === 'rules' && <RulesView />}
      </Suspense>
    </>
  );
}

function TicketList({ box }: { box: Box }) {
  const { t, lang } = useI18n();
  const { isStaff, admin } = useAuth();
  const navigate = useNavigate();
  const meta = useTicketMeta().data;
  // In the URL: Back from a ticket finds the list as it was. Without ?f= the open tickets are shown, ?f=any shows every state.
  const l = useListParams(STATES, { keys: LIST_KEYS, keep: LIST_KEEP });
  const status: StatusFilter = l.f === 'all' ? 'active' : l.f === 'any' ? 'all' : l.f;
  const setStatus = (v: StatusFilter) => l.setF(v === 'active' ? 'all' : v === 'all' ? 'any' : v);
  const category = Number(l.filters.category) || null;
  const { priority = '', assignee = '' } = l.filters;
  const overdue = l.filters.overdue === '1';
  const { q, setQ } = l;
  const list = useTicketList({ box, status: STATUS[status], category, priority, assignee, q, overdue });
  const from = (tk: Ticket) => (tk.kind === 'customer' ? `${tk.requester_name || tk.line_name}${tk.line_name ? ` · ${tk.line_name}` : ''}` : tk.account_name);
  const columns: Column<Ticket>[] = [
    { key: 'id', header: '#', sortValue: (tk) => tk.id, className: 'w-16', cell: (tk) => <span className="font-mono text-xs text-muted">#{tk.id}</span> },
    {
      key: 'subject', header: t('admin.tk_subject'), sortValue: (tk) => tk.subject, cell: (tk) => (
        <div className="min-w-0">
          <div className="flex items-center gap-2">
            {tk.unread && <span className="size-2 shrink-0 rounded-full bg-primary" aria-label={t('admin.tk_unread')} />}
            <span className={cn('truncate', tk.unread ? 'font-semibold text-text' : 'text-text')}>{tk.subject}</span>
            {tk.open_escalations > 0 && <span className="shrink-0 rounded bg-surface-3 px-1.5 text-[11px] text-text-2">{t('admin.tk_escalated_short')}</span>}
          </div>
          <div className="truncate text-xs text-muted">{t(`admin.tk_kind_${tk.kind}`)} · {from(tk)}</div>
        </div>
      ),
    },
    ...(box === 'observe' || box === 'requested' ? [{ key: 'handler', header: t('admin.tk_handler'), hideBelow: 'md' as const, sortValue: (tk: Ticket) => tk.handler_name, cell: (tk: Ticket) => <span className="text-text-2">{tk.handler_name || t('admin.tk_the_operator')}</span> }] : []),
    { key: 'category', header: t('admin.tk_category'), hideBelow: 'lg', sortValue: (tk) => tk.category_name, cell: (tk) => <span className="text-text-2">{tk.category_name || '—'}</span> },
    ...(isStaff && box === 'handle' ? [{ key: 'assignee', header: t('admin.tk_assignee'), hideBelow: 'lg' as const, sortValue: (tk: Ticket) => tk.assignee_name, cell: (tk: Ticket) => <span className="text-text-2">{tk.assignee_name || '—'}</span> }] : []),
    { key: 'priority', header: t('admin.tk_priority'), hideBelow: 'sm', sortValue: (tk) => ['low', 'normal', 'high', 'urgent'].indexOf(tk.priority), cell: (tk) => <PriorityBadge priority={tk.priority} /> },
    { key: 'status', header: t('admin.tk_status'), sortValue: (tk) => tk.status, cell: (tk) => <StatusBadge status={tk.status} /> },
    { key: 'sla', header: t('admin.tk_sla'), hideBelow: 'md', sortValue: (tk) => slaSort(tk), cell: (tk) => <SLABadge t={tk} /> },
    { key: 'last', header: t('admin.tk_last'), align: 'right', sortValue: (tk) => tk.last_message_at, cell: (tk) => <span className="text-xs whitespace-nowrap text-muted">{fmtRelative(tk.last_message_at, lang)}</span> },
  ];
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2">
        <Segmented size="sm" value={status} onChange={setStatus} options={(Object.keys(STATUS) as StatusFilter[]).map((s) => ({ value: s, label: t(`admin.tk_filter_${s}`) }))} />
        <div className="flex-1" />
        <Select value={category ?? ''} onChange={(e) => l.set('category', e.target.value)} className="w-auto!" aria-label={t('admin.tk_category')}>
          <option value="">{t('admin.tk_all_categories')}</option>
          {(meta?.categories ?? []).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
        </Select>
        <Select value={priority} onChange={(e) => l.set('priority', e.target.value)} className="w-auto!" aria-label={t('admin.tk_priority')}>
          <option value="">{t('admin.tk_all_priorities')}</option>
          {['urgent', 'high', 'normal', 'low'].map((p) => <option key={p} value={p}>{t(`admin.tk_prio_${p}`)}</option>)}
        </Select>
        {isStaff && box === 'handle' && (
          <Select value={assignee} onChange={(e) => l.set('assignee', e.target.value)} className="w-auto!" aria-label={t('admin.tk_assignee')}>
            <option value="">{t('admin.tk_everyone')}</option>
            {admin && <option value={String(admin.id)}>{t('admin.tk_mine')}</option>}
            <option value="none">{t('admin.tk_unassigned')}</option>
          </Select>
        )}
        <Checkbox checked={overdue} onChange={(on) => l.set('overdue', on ? '1' : '')} label={t('admin.tk_overdue')} />
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.tk_search')} />
      </div>
      <Card>
        {list.isLoading ? <Skeleton className="m-4 h-40" /> : (
          <DataTable rows={list.rows} pageSize={0} columns={columns} rowKey={(tk) => tk.id} onRowClick={(tk) => navigate(`/tickets/${tk.id}`)}
            empty={l.filtered ? <EmptyState title={t('admin.no_results')} action={<Button size="sm" onClick={l.clear}>{t('admin.filter_reset')}</Button>} />
              : <EmptyState icon={box === 'handle' ? <Inbox /> : <LifeBuoy />} title={t(`admin.tk_empty_${box}`)} description={t(`admin.tk_empty_${box}_desc`)} />} />
        )}
      </Card>
      {list.hasNextPage && <div className="text-center"><Button size="sm" loading={list.isFetchingNextPage} onClick={() => void list.fetchNextPage()}>{t('ui.show_more')}</Button></div>}
    </div>
  );
}
