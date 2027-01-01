import { useMemo } from 'react';
import { fixed } from './format.ts';
import { useInfiniteQuery, useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api, ApiError } from './api';

export type TicketStatus = 'open' | 'pending' | 'waiting' | 'resolved' | 'closed';
export type Priority = 'low' | 'normal' | 'high' | 'urgent';
export type Box = 'handle' | 'requested' | 'observe';

export interface Ticket {
  id: number; kind: 'customer' | 'escalation'; subject: string; status: TicketStatus; priority: Priority;
  account_id: number | null; account_name: string; handler_id: number | null; handler_name: string;
  customer_id: number | null; requester_name: string; requester_email: string;
  line_id: number | null; line_name: string; source_id: number | null; share_source: boolean;
  category_id: number | null; category_name: string; assignee_id: number | null; assignee_name: string;
  stream_id: number | null; stream_name: string; device: string; tags: string[]; lang: string; via: string;
  messages: number; last_side: string; last_message_at: string; first_response_at: string | null;
  resolved_at: string | null; closed_at: string | null; open_escalations: number; created_at: string; updated_at: string;
  unread?: boolean;
  sla_id: number | null; sla_name: string; first_response_due: string | null; resolution_due: string | null; sla_paused_at: string | null;
  sla_first_breached: boolean; sla_res_breached: boolean; incident_id: number | null; incident_title: string;
  rating: number | null; rating_comment: string; rated_at: string | null;
}

export interface Attachment { id: number; message_id: number; name: string; mime: string; size: number }
export interface TicketMessage {
  id: number; kind: 'reply' | 'note' | 'system'; side: 'requester' | 'handler' | 'system';
  author_id: number | null; author_name: string; body: string; via: string; masked: boolean; created_at: string; attachments: Attachment[];
}
export interface TicketEvent { id: number; at: string; actor_name: string; type: string; data: Record<string, unknown> }
export interface Denial { at: string; reason: string; ip?: string }
/** How a refusal of a line is marked: a mistake of the customer's, or a rule. */
export const denialTone = (reason: string) => (reason === 'wrong_password' || reason === 'max_connections' ? 'warning' : 'danger');
export interface LineIP { ip: string; country: string; user_agent: string; last_seen: string; hits: number }
export interface LineContext {
  at: string;
  line: { id: number; username: string; status: string; exp_date: string | null; start_hours?: number; expired: boolean; is_trial: boolean; kind: string;
    max_connections: number; active: number; package: string; owner_id: number | null; owner_name: string; isp_lock: boolean; isp_name: string;
    allow_vpn: boolean; countries: string[]; created_at: string };
  ips: LineIP[]; denials: Denial[];
  stream?: { id: number; name: string; enabled: boolean; status: string; last_error: string; ok_at: string | null; fail_at: string | null };
}
export interface TicketView {
  ticket: Ticket; level: 'handler' | 'requester' | 'observe'; messages: TicketMessage[]; events?: TicketEvent[];
  source?: Ticket; source_messages?: TicketMessage[]; escalations?: Ticket[]; context?: LineContext; snapshot?: LineContext;
  can_escalate: boolean; escalate_to?: string;
}
export interface Category {
  id: number; name: string; translations: Record<string, { name?: string; description?: string }>; description: string;
  audience: 'all' | 'customer' | 'reseller'; default_priority: Priority; needs_line: boolean; needs_channel: boolean; needs_device: boolean;
  enabled: boolean; sort: number;
}
export interface SavedReply { id: number; account_id: number | null; title: string; body: string; category_id: number | null; updated_at: string }
export interface TicketMeta {
  categories: Category[]; team: boolean; role?: string; escalate_to?: string;
  assignees?: { id: number; username: string }[]; top_resellers?: { id: number; username: string; company: string }[];
}
export interface TicketStats {
  created: number; resolved: number; backlog: number; open_now: number; pending_now: number; waiting_now: number;
  first_response_median_minutes: number | null; resolution_median_hours: number | null; escalated: number; via_email: number;
  per_day: { day: string; created: number; resolved: number }[];
  by_category: { name: string; count: number }[]; by_priority: { name: string; count: number }[]; top_channels: { name: string; count: number }[];
  by_handler: { id: number | null; name: string; created: number; open: number; first_response_median_minutes: number | null; escalated: number }[];
}
export interface Badge { open: number; unread: number; answered: number }

/** JSON plus files as multipart (data + files). */
export async function apiForm<T>(method: string, path: string, data: unknown, files: File[]): Promise<T> {
  if (files.length === 0) return api<T>(method, path, data);
  const fd = new FormData();
  fd.append('data', JSON.stringify(data));
  files.forEach((f) => fd.append('files', f, f.name));
  const res = await fetch(path, { method, credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos' }, body: fd });
  if (res.status === 204) return undefined as T;
  const body = await res.json().catch(() => null);
  if (!res.ok) throw new ApiError(res.status, body?.error?.code ?? 'error', body?.error?.message ?? res.statusText);
  return body as T;
}

export interface ListFilter { box: Box; status?: string; category?: number | null; priority?: string; assignee?: string; q?: string; offset?: number; overdue?: boolean; incident?: number }

const qs = (f: ListFilter) => {
  const p = new URLSearchParams({ box: f.box });
  if (f.status) p.set('status', f.status);
  if (f.category) p.set('category', String(f.category));
  if (f.priority) p.set('priority', f.priority);
  if (f.assignee) p.set('assignee', f.assignee);
  if (f.q) p.set('q', f.q);
  if (f.offset) p.set('offset', String(f.offset));
  if (f.overdue) p.set('overdue', '1');
  if (f.incident) p.set('incident', String(f.incident));
  return p.toString();
};

/** The tickets of a filter, 50 at a time; `rows` are all that were loaded so far. */
export const useTicketList = (f: ListFilter) => {
  const list = useInfiniteQuery({
    queryKey: ['tickets', f], initialPageParam: 0, refetchInterval: 30_000,
    queryFn: ({ pageParam }) => api<{ items: Ticket[]; total: number }>('GET', `/api/admin/tickets?${qs({ ...f, offset: pageParam })}`),
    getNextPageParam: (last, all) => { const n = all.reduce((s, p) => s + p.items.length, 0); return last.items.length > 0 && n < last.total ? n : undefined; },
  });
  // a ticket that moved between two pages while they were read is shown once
  const rows = useMemo(() => list.data && [...new Map(list.data.pages.flatMap((p) => p.items).map((tk) => [tk.id, tk])).values()], [list.data]);
  return { ...list, rows };
};
export const useTicketView = (id: number) =>
  useQuery({ queryKey: ['ticket', id], queryFn: () => api<TicketView>('GET', `/api/admin/tickets/${id}`), refetchInterval: 20_000 });
export const useTicketMeta = (enabled = true) => useQuery({ enabled, queryKey: ['ticket-meta'], queryFn: () => api<TicketMeta>('GET', '/api/admin/tickets/meta'), staleTime: 60_000 });
export const useTicketCounts = (enabled = true) =>
  useQuery({ queryKey: ['ticket-counts'], queryFn: () => api<Badge>('GET', '/api/admin/tickets/counts'), refetchInterval: 60_000, enabled });
export const useTicketStats = (days: number) =>
  useQuery({ queryKey: ['ticket-stats', days], queryFn: () => api<TicketStats>('GET', `/api/admin/tickets/stats?days=${days}`) });
export const useSavedReplies = () => useQuery({ queryKey: ['ticket-replies'], queryFn: () => api<SavedReply[]>('GET', '/api/admin/tickets/replies') });
export const useTicketCategories = (all = false) =>
  useQuery({ queryKey: ['ticket-categories', all], queryFn: () => api<Category[]>('GET', `/api/admin/tickets/categories${all ? '?all=1' : ''}`) });

/** Invalidates everything that shows tickets. */
export function useTicketRefresh() {
  const qc = useQueryClient();
  return (id?: number) => {
    qc.invalidateQueries({ queryKey: ['tickets'] });
    qc.invalidateQueries({ queryKey: ['ticket-counts'] });
    if (id) qc.invalidateQueries({ queryKey: ['ticket', id] });
  };
}

export function useTicketMutation<I, O = unknown>(fn: (i: I) => Promise<O>, id?: number) {
  const refresh = useTicketRefresh();
  return useMutation({ mutationFn: fn, onSuccess: () => refresh(id) });
}

/** The system messages of the rules (escalated:12, escalation_done:12). */
export function systemText(body: string): { key: string; id?: number } {
  const [k, v] = body.split(':');
  return { key: k, id: v ? Number(v) : undefined };
}

export const statusTone: Record<TicketStatus, 'warning' | 'info' | 'neutral' | 'success' | 'danger'> = {
  open: 'warning', pending: 'info', waiting: 'info', resolved: 'success', closed: 'neutral',
};
export const priorityTone: Record<Priority, 'neutral' | 'info' | 'warning' | 'danger'> = { low: 'neutral', normal: 'info', high: 'warning', urgent: 'danger' };

export const fmtSize = (n: number) => (n < 1024 ? `${n} B` : n < 1 << 20 ? `${Math.round(n / 1024)} KB` : `${fixed(n / (1 << 20), 1)} MB`);

/** Fills the placeholders of a saved reply. */
export function fillReply(body: string, v: Record<string, string>) {
  return body.replace(/\{(\w+)\}/g, (m, k: string) => (k in v ? v[k] : m));
}

// ---- phase 2: SLA, rules, incidents, knowledge base, quality ----------------------------------

export interface SLAPolicy {
  id: number; name: string; kind: '' | 'customer' | 'escalation'; priority: '' | Priority; category_id: number | null;
  first_response_minutes: number; resolution_minutes: number; business_hours: boolean; enabled: boolean; sort: number;
}
export interface Hours { enabled: boolean; days: [number, number][] }
export interface RuleAction { type: string; value: string }
export interface Rule {
  id: number; account_id: number | null; name: string; enabled: boolean; trigger: 'created' | 'requester_reply' | 'unanswered' | 'pending' | 'resolved';
  after_minutes: number; conditions: { kind?: string; category_id?: number | null; priority?: string; via?: string; contains?: string };
  actions: RuleAction[]; sort: number; runs: number;
}
export interface Incident {
  id: number; title: string; message: string; resolution: string; translations: Record<string, Record<string, string>>;
  stream_ids: number[]; streams: { id: number; name: string }[]; status: 'open' | 'resolved'; auto_resolve: boolean; notify: boolean;
  created_by: string; created_at: string; resolved_at: string | null; tickets: number; open_tickets: number;
  severity: 'minor' | 'warning' | 'critical'; source: string; // source: '' = by the team, auto:… = opened by the panel
}
export interface KBArticle {
  id: number; kind: 'article' | 'guide'; title: string; body: string; translations: Record<string, { title?: string; body?: string }>;
  category_id: number | null; audience: 'all' | 'customer' | 'reseller'; device: string; published: boolean; sort: number;
  views: number; helpful_yes: number; helpful_no: number; updated_at: string;
}
export interface Quality {
  first_met: number; first_total: number; res_met: number; res_total: number; overdue_now: number;
  rating_avg: number | null; ratings: number; rating_dist: number[]; incidents: number;
  per_handler: { id: number | null; name: string; rating_avg: number | null; ratings: number; first_met: number; first_total: number }[];
  latest_ratings: { ticket_id: number; subject: string; handler: string; rating: number; comment: string; at: string }[];
}

export const useSLAPolicies = () => useQuery({ queryKey: ['ticket-sla'], queryFn: () => api<SLAPolicy[]>('GET', '/api/admin/tickets/sla') });
export const useHours = () => useQuery({ queryKey: ['ticket-hours'], queryFn: () => api<{ hours: Hours; timezone: string }>('GET', '/api/admin/tickets/hours') });
export const useRules = () => useQuery({ queryKey: ['ticket-rules'], queryFn: () => api<Rule[]>('GET', '/api/admin/tickets/rules') });
export const useIncidents = () => useQuery({ queryKey: ['ticket-incidents'], queryFn: () => api<Incident[]>('GET', '/api/admin/tickets/incidents'), refetchInterval: 30_000 });
export const useKB = (q = '') => useQuery({ queryKey: ['ticket-kb', q], queryFn: () => api<KBArticle[]>('GET', `/api/admin/tickets/kb?q=${encodeURIComponent(q)}`) });
export const useQuality = (days: number) => useQuery({ queryKey: ['ticket-quality', days], queryFn: () => api<Quality>('GET', `/api/admin/tickets/quality?days=${days}`) });

/** Time until a due date: positive = left, negative = overdue (minutes). */
export const minutesLeft = (iso: string | null) => (iso ? Math.round((new Date(iso).getTime() - Date.now()) / 60000) : null);
export function fmtDuration(min: number, t: (k: string, v?: Record<string, string | number>) => string) {
  const m = Math.abs(min);
  if (m < 60) return t('admin.tk_minutes', { n: Math.max(1, m) });
  if (m < 60 * 48) return t('admin.tk_hours', { n: Math.round(m / 6) / 10 });
  return t('admin.tk_days', { n: Math.round(m / 144) / 10 });
}
