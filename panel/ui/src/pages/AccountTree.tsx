import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { ChevronDown, ChevronRight, Coins, Pencil } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative, formatLocale } from '../lib/format';
import { isResellerRole, type Admin } from '../lib/types';
import { Badge, Button, EmptyState, Segmented } from '../components/ui';

export type Light = 'green' | 'yellow' | 'red';
export interface AccountHealth {
  account_id: number; credits: number; used_30d: number; passed_30d: number; lines_active: number; lines_total: number;
  expiring_7d: number; last_login_at: string | null; days_left: number | null; light: Light; reasons: string[];
}

export const useAccountHealth = (enabled = true) =>
  useQuery({ queryKey: ['account-health'], queryFn: () => api<Record<string, AccountHealth>>('GET', '/api/admin/accounts/health'), enabled, refetchInterval: 60_000 });

const lightClass: Record<Light, string> = { green: 'bg-success', yellow: 'bg-warning', red: 'bg-danger' };

/** Traffic light dot with its meaning as text for screen readers and the tooltip. */
function LightDot({ h }: { h?: AccountHealth }) {
  const { t } = useI18n();
  if (!h) return <span className="inline-block size-2.5 shrink-0 rounded-full bg-surface-3" />;
  const text = [t(`admin.light_${h.light}`), ...h.reasons.map((r) => t(`admin.light_reason_${r}`))].join(' · ');
  return <span className={`inline-block size-2.5 shrink-0 rounded-full ${lightClass[h.light]}`} title={text} role="img" aria-label={text} />;
}

/**
 * The reseller tree: super reseller → reseller → sub-reseller, each with a
 * traffic light (balance against its use, activity) and its key figures.
 */
export function AccountTree({ accounts, rootIds, canManage, onEdit, onCredits }: {
  accounts: Admin[];
  /** Accounts at the top (staff: those without parent; a reseller account: its children). */
  rootIds: number[];
  canManage: (a: Admin) => boolean;
  onEdit: (a: Admin) => void;
  onCredits: (a: Admin) => void;
}) {
  const { t, lang } = useI18n();
  const health = useAccountHealth();
  const [closed, setClosed] = useState<Set<number>>(new Set());
  const [only, setOnly] = useState<'all' | Light>('all');
  const kids = useMemo(() => {
    const m = new Map<number, Admin[]>();
    for (const a of accounts) if (a.parent_id) m.set(a.parent_id, [...(m.get(a.parent_id) ?? []), a]);
    for (const l of m.values()) l.sort((a, b) => a.username.localeCompare(b.username));
    return m;
  }, [accounts]);
  const byId = useMemo(() => new Map(accounts.map((a) => [a.id, a])), [accounts]);
  const h = (id: number) => health.data?.[String(id)];
  // 'Never signed in' already says it: no second note.
  const shown = (x: AccountHealth) => x.reasons.filter((r) => !(r === 'inactive' && !x.last_login_at));
  const count = (l: Light) => accounts.filter((a) => isResellerRole(a.role) && h(a.id)?.light === l).length;
  // With a filter: show the matching accounts and the path down to them.
  const visible = (a: Admin): boolean => only === 'all' || h(a.id)?.light === only || (kids.get(a.id) ?? []).some(visible);
  const roots = rootIds.map((id) => byId.get(id)).filter((a): a is Admin => !!a && visible(a));

  const row = (a: Admin, depth: number) => {
    const ch = (kids.get(a.id) ?? []).filter(visible);
    const open = !closed.has(a.id);
    const x = h(a.id);
    return (
      <li key={a.id}>
        <div className="group flex items-center gap-3 border-b border-border px-3 py-2 text-[13px] hover:bg-surface-2" style={{ paddingLeft: 12 + depth * 22 }}>
          <button type="button" className={`grid size-5 place-items-center rounded text-muted hover:bg-surface-3 ${ch.length ? '' : 'invisible'}`}
            aria-label={open ? t('admin.collapse') : t('admin.expand')} aria-expanded={open}
            onClick={() => setClosed((s) => { const n = new Set(s); if (n.has(a.id)) n.delete(a.id); else n.add(a.id); return n; })}>
            {open ? <ChevronDown className="size-4" /> : <ChevronRight className="size-4" />}
          </button>
          <LightDot h={x} />
          <div className="min-w-0 flex-1">
            <div className="flex flex-wrap items-center gap-x-2 gap-y-0.5">
              <span className="font-medium text-text">{a.username}</span>
              <Badge tone={a.parent_id ? 'neutral' : 'info'}>{a.group_name || t(`admin.role_${a.role}`)}</Badge>
              {a.disabled && <Badge tone="danger">{t('admin.status_disabled')}</Badge>}
              {ch.length > 0 && <span className="text-xs text-muted">{t('admin.tree_children', { n: ch.length })}</span>}
            </div>
            <div className="truncate text-xs text-muted">
              {a.company && `${a.company} · `}
              {x?.last_login_at ? t('admin.tree_seen', { when: fmtRelative(x.last_login_at, lang) }) : t('admin.never_logged_in')}
              {x && shown(x).length > 0 && <span className={x.light === 'red' ? 'text-danger' : 'text-warning'}> · {shown(x).map((r) => t(`admin.light_reason_${r}`)).join(', ')}</span>}
            </div>
          </div>
          <div className="hidden w-28 text-right sm:block">
            <div className="tabular font-medium text-text">{a.credits.toLocaleString(formatLocale())}</div>
            <div className="text-xs text-muted">{x?.days_left != null ? t('admin.tree_days_left', { n: Math.floor(x.days_left) }) : t('admin.col_credits')}</div>
          </div>
          <div className="hidden w-24 text-right md:block">
            <div className="tabular text-text">{x ? `${x.lines_active} / ${x.lines_total}` : '–'}</div>
            <div className="text-xs text-muted">{t('admin.tree_lines')}</div>
          </div>
          <div className="hidden w-24 text-right lg:block">
            <div className="tabular text-text">{x ? (x.used_30d + x.passed_30d).toLocaleString(formatLocale()) : '–'}</div>
            <div className="text-xs text-muted">{t('admin.tree_used_30d')}</div>
          </div>
          <div className="flex w-16 justify-end gap-1">
            {canManage(a) && <>
              <Button size="icon-sm" variant="ghost" icon={<Coins />} aria-label={t('admin.manage_credits')} onClick={() => onCredits(a)} />
              <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} onClick={() => onEdit(a)} />
            </>}
          </div>
        </div>
        {open && ch.length > 0 && <ul>{ch.map((c) => row(c, depth + 1))}</ul>}
      </li>
    );
  };

  return (
    <div>
      <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
        <Segmented<'all' | Light> value={only} onChange={setOnly} size="sm" options={[
          { value: 'all', label: t('admin.filter_all') },
          { value: 'red', label: t('admin.light_red'), count: count('red') },
          { value: 'yellow', label: t('admin.light_yellow'), count: count('yellow') },
          { value: 'green', label: t('admin.light_green'), count: count('green') },
        ]} />
        <p className="text-xs text-muted">{t('admin.tree_legend')}</p>
      </div>
      {roots.length === 0
        ? <EmptyState title={only === 'all' ? t('admin.empty_accounts') : t('admin.no_results')} />
        : <ul>{roots.map((a) => row(a, 0))}</ul>}
    </div>
  );
}
