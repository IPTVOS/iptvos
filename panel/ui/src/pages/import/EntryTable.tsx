import { useMemo, useState } from 'react';
import { Pencil } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import type { ImportAction, ImportEntry } from '../../lib/types';
import { Badge, Button, DataTable, SearchInput, Segmented, Select, cn, type Column } from '../../components/ui';
import { EntryModal, type CategoryOption } from './EntryModal';
import { actionOf, canBackUp, edited, useDebounced, type Edit, type Group, type Plan } from './plan';

type Filter = 'all' | 'new' | 'dups' | 'changed';

/** Channels of a group: search, filters, per-channel action and edit, bulk action for duplicates. Paged, so large groups stay fast. */
export function EntryTable({ group, plan, live, onPlan, groupCategory, categories }: {
  group: Group;
  plan: Plan;
  live: boolean; // the group becomes live channels
  onPlan: (patch: Partial<Plan>) => void;
  groupCategory: string;
  categories: CategoryOption[];
}) {
  const { t } = useI18n();
  const [q, setQ] = useState('');
  const query = useDebounced(q.trim().toLowerCase());
  const [filter, setFilter] = useState<Filter>('all');
  const [editing, setEditing] = useState<ImportEntry | null>(null);

  const dups = useMemo(() => group.entries.filter((e) => e.match).length, [group]);
  const changed = (ed: Edit | undefined) => edited(ed) || !!ed?.action;
  const rows = useMemo(() => group.entries.filter((e) => {
    if (filter === 'new' && e.match) return false;
    if (filter === 'dups' && !e.match) return false;
    if (filter === 'changed' && !changed(plan.edits[e.i])) return false;
    if (!query) return true;
    const ed = plan.edits[e.i];
    return [e.name, ed?.name, e.tvg_id, e.match?.name].some((s) => s?.toLowerCase().includes(query));
  }), [group, plan.edits, filter, query]);
  const nChanged = Object.values(plan.edits).filter(changed).length;

  const setEdit = (i: number, ed: Edit | undefined) => {
    const edits = { ...plan.edits };
    if (ed && Object.keys(ed).length) edits[i] = ed; else delete edits[i];
    onPlan({ edits });
  };
  const setAction = (e: ImportEntry, a: ImportAction) => {
    const { action: _, ...rest } = plan.edits[e.i] ?? {};
    // the default (or the group's bulk action) needs no own choice
    const base = e.match && plan.duplicates ? plan.duplicates : e.action;
    setEdit(e.i, a === base ? rest : { ...rest, action: a });
  };
  // Bulk: one action for every duplicate (own choices of duplicates are dropped).
  const setDuplicates = (d: ImportAction | '') => {
    const edits: Record<number, Edit> = {};
    for (const [k, ed] of Object.entries(plan.edits)) {
      const e = group.entries[Number(k)];
      const { action: _, ...rest } = ed;
      const keep = e?.match ? rest : ed;
      if (Object.keys(keep).length) edits[Number(k)] = keep;
    }
    onPlan({ duplicates: d, edits });
  };
  // Tick / untick the new channels shown (search and filter apply).
  const setNew = (on: boolean) => {
    const edits = { ...plan.edits };
    for (const e of rows) {
      if (e.match) continue;
      const { action: _, ...rest } = edits[e.i] ?? {};
      const next = on ? rest : { ...rest, action: 'skip' as const };
      if (Object.keys(next).length) edits[e.i] = next; else delete edits[e.i];
    }
    onPlan({ edits });
  };

  const actionLabel: Record<ImportAction, string> = { add: t('admin.import_act_add'), skip: t('admin.import_act_skip'), update: t('admin.import_act_update'), backup: t('admin.import_act_backup') };
  const catLabel = (v: string | undefined) => categories.find((c) => c.value === v)?.label;
  const columns: Column<ImportEntry>[] = [
    {
      key: 'action', header: '', className: 'w-0',
      cell: (e) => {
        const a = actionOf(e, plan);
        if (!e.match) {
          return <input type="checkbox" checked={a !== 'skip'} className="size-4 accent-[var(--primary)]" aria-label={e.name}
            onChange={(ev) => setAction(e, ev.target.checked ? 'add' : 'skip')} />;
        }
        return (
          <Select value={a} onChange={(ev) => setAction(e, ev.target.value as ImportAction)} className="w-52!" aria-label={t('admin.import_duplicates')}>
            <option value="skip">{actionLabel.skip}</option>
            <option value="update">{actionLabel.update}</option>
            {canBackUp(e, live) && <option value="backup">{actionLabel.backup}</option>}
            <option value="add">{actionLabel.add}</option>
          </Select>
        );
      },
    },
    {
      key: 'name', header: t('admin.col_name'), sortValue: (e) => plan.edits[e.i]?.name ?? e.name,
      cell: (e) => {
        const ed = plan.edits[e.i];
        const logo = ed?.logo ?? e.logo;
        const off = actionOf(e, plan) === 'skip';
        return (
          <div className="flex min-w-0 items-center gap-2">
            {logo ? <img src={logo} alt="" loading="lazy" className="size-6 shrink-0 rounded object-contain" /> : <span className="size-6 shrink-0" />}
            <div className="min-w-0">
              <div className={cn('max-w-80 truncate text-[13px]', off && 'text-muted line-through')} title={ed?.name ? e.name : undefined}>{ed?.name ?? e.name}</div>
              {(ed?.tvg_id ?? e.tvg_id) && <div className="max-w-80 truncate font-mono text-[11px] text-muted">{ed?.tvg_id ?? e.tvg_id}</div>}
            </div>
            {edited(ed) && <Badge tone="info">{t('admin.import_edited')}</Badge>}
          </div>
        );
      },
    },
    {
      key: 'match', header: t('admin.import_existing_col'), hideBelow: 'md',
      cell: (e) => e.match ? (
        <div className="flex max-w-72 min-w-0 items-center gap-1.5 text-[13px]" title={e.match.taken ? t(e.match.other_country ? 'admin.import_match_other_country' : 'admin.import_match_taken') : undefined}>
          <Badge tone={e.match.by === 'name' ? 'warning' : 'success'}>{
            e.match.by === 'url' ? t('admin.import_match_url')
              : e.match.by === 'stream' ? t('admin.import_match_stream')
                : e.match.by === 'tvg' ? t('admin.import_match_tvg') : t('admin.import_match_name')
          }</Badge>
          <span className="truncate">{e.match.name}</span>
          <span className="tabular text-xs text-muted">#{e.match.id}</span>
          {e.match.taken && <span className="text-xs text-muted">·2×</span>}
        </div>
      ) : null,
    },
    {
      key: 'category', header: t('admin.col_category'), hideBelow: 'lg',
      cell: (e) => {
        const c = catLabel(plan.edits[e.i]?.category);
        return c ? <Badge tone="info">{c}</Badge> : <span className="text-xs text-muted">{['update', 'backup'].includes(actionOf(e, plan)) ? e.match?.category : ''}</span>;
      },
    },
    {
      key: 'edit', header: '', align: 'right',
      cell: (e) => <Button size="sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.import_edit_channel')} onClick={() => setEditing(e)} />,
    },
  ];

  return (
    <div className="space-y-2">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.import_channels')}</span>
        <Segmented<Filter> size="sm" value={filter} onChange={setFilter} options={[
          { value: 'all', label: t('admin.import_filter_all'), count: group.entries.length },
          { value: 'new', label: t('admin.import_filter_new'), count: group.entries.length - dups },
          { value: 'dups', label: t('admin.import_filter_dups'), count: dups },
          { value: 'changed', label: t('admin.import_filter_changed'), count: nChanged },
        ]} />
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="sm:ml-auto sm:w-56" />
      </div>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2 text-xs text-muted">
        {filter !== 'dups' && (
          <>
            <span>{t('admin.import_new_channels')}:</span>
            <button type="button" className="text-primary hover:underline" onClick={() => setNew(true)}>{t('admin.select_all')}</button>
            <button type="button" className="text-primary hover:underline" onClick={() => setNew(false)}>{t('admin.mass_select_none')}</button>
          </>
        )}
        {dups > 0 && (
          <label className="flex items-center gap-2 sm:ml-auto">
            <span>{t('admin.import_duplicates')}:</span>
            <Select value={plan.duplicates} onChange={(e) => setDuplicates(e.target.value as ImportAction | '')} className="w-56! sm:w-64!">
              <option value="">{t('admin.import_dup_default')}</option>
              <option value="skip">{t('admin.import_dup_skip_all')}</option>
              <option value="update">{t('admin.import_dup_update_all')}</option>
              {live && <option value="backup">{t('admin.import_dup_backup_all')}</option>}
              <option value="add">{t('admin.import_dup_add_all')}</option>
            </Select>
          </label>
        )}
      </div>
      <div className="rounded-md border border-border">
        <DataTable rows={rows} columns={columns} rowKey={(e) => e.i} pageSize={100}
          empty={t('admin.no_results')} />
      </div>
      {editing && (
        <EntryModal entry={editing} edit={plan.edits[editing.i]} action={actionOf(editing, plan)} live={live} groupCategory={groupCategory} categories={categories}
          onClose={() => setEditing(null)} onSave={(ed) => { setEdit(editing.i, ed); setEditing(null); }} />
      )}
    </div>
  );
}
