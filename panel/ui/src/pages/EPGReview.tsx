import { useEffect, useState } from 'react';
import { Check, ListChecks, RefreshCw, Replace, Undo2, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { useEPGChannels, useEPGDecide, useEPGDecisions, useEPGForget, useEPGSuggest, useEPGSuggestions } from '../lib/queries';
import type { EPGDecision, EPGSuggestion } from '../lib/types';
import {
  Badge, BulkBar, Button, Card, CardHeader, DataTable, EmptyState, Menu, Modal, SearchInput, Segmented, Toolbar, actionsColumn, cn, errorMessage,
  useConfirmAction, useToast, type Column,
} from '../components/ui';

const PER_PAGE = 25;
const decisionKey = (d: EPGDecision) => `${d.name_key}\n${d.channel_id}`;

/**
 * The review of the guide matcher: what it found without being sure, with the reason in words.
 * A person accepts, rejects or chooses another guide channel; the answers are remembered under the
 * channel's name ("Decisions") until they are forgotten there.
 */
export function EPGReview() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const confirmAction = useConfirmAction();
  const [tab, setTab] = useState<'suggestions' | 'decisions'>('suggestions');
  const [q, setQ] = useState('');
  const [page, setPage] = useState(1);
  const [selected, setSelected] = useState<Set<string | number>>(new Set());
  const [choosing, setChoosing] = useState<EPGSuggestion | null>(null);
  useEffect(() => { setPage(1); setSelected(new Set()); }, [tab, q]);
  const suggestions = useEPGSuggestions(tab === 'suggestions' ? q : '', tab === 'suggestions' ? page : 1, PER_PAGE);
  const decisions = useEPGDecisions(tab === 'decisions' ? q : '', tab === 'decisions' ? page : 1, PER_PAGE);
  const suggest = useEPGSuggest();
  const decide = useEPGDecide();
  const forget = useEPGForget();

  const run = async (ids: number[], verdict: 'accept' | 'refuse') => {
    try {
      const r = await decide.mutateAsync({ ids, verdict });
      toast(t(r.decided === 1 ? 'admin.epg_decided_one' : 'admin.epg_decided', { n: r.decided }));
      setSelected(new Set());
    } catch (e) { toast(errorMessage(e), 'error'); }
  };
  const forgetThese = async (items: EPGDecision[]) => {
    try {
      const r = await forget.mutateAsync({ items: items.map((d) => ({ name_key: d.name_key, channel_id: d.channel_id })) });
      toast(t(r.forgotten === 1 ? 'admin.epg_forgotten_one' : 'admin.epg_forgotten', { n: r.forgotten }));
      setSelected(new Set());
    } catch (e) { toast(errorMessage(e), 'error'); }
  };
  const searchAgain = async () => {
    try {
      const r = await suggest.mutateAsync();
      toast(t(r.unsure === 1 ? 'admin.epg_looked_one' : 'admin.epg_looked', { n: r.unsure }));
    } catch (e) { toast(errorMessage(e), 'error'); }
  };

  const guide = (name: string, id: string, source?: string) => (
    <div className="min-w-0">
      <div className="flex items-center gap-2"><span className="truncate font-medium">{name}</span>{source && <Badge>{source}</Badge>}</div>
      <code className="block truncate text-xs text-muted">{id}</code>
    </div>
  );
  const suggestionColumns: Column<EPGSuggestion>[] = [
    { key: 'stream', header: t('admin.col_channel'), cell: (s) => (
      <div className="min-w-0"><span className="block truncate font-medium">{s.stream}</span>{s.category && <span className="block truncate text-xs text-muted">{s.category}</span>}</div>
    ) },
    { key: 'guide', header: t('admin.epg_col_proposed'), cell: (s) => guide(s.epg_name, s.channel_id, s.source) },
    { key: 'now', header: t('admin.epg_col_now'), hideBelow: 'lg', cell: (s) => s.now ? <span className="block max-w-64 truncate text-text-2">{s.now}</span> : <span className="text-muted">{t('admin.epg_now_nothing')}</span> },
    { key: 'why', header: t('admin.epg_col_why'), cell: (s) => <span className="block max-w-96 whitespace-normal text-[13px] text-text-2 sm:min-w-56">{t(`admin.epg_why_${s.why}`)}</span> },
    actionsColumn(t('admin.actions'), (s) => canWrite && (
      <div className="flex items-center justify-end gap-1.5">
        <Button size="sm" icon={<Check />} onClick={() => run([s.stream_id], 'accept')} disabled={decide.isPending}>{t('admin.epg_accept')}</Button>
        <Menu label={t('admin.actions')} items={[
          { label: t('admin.epg_refuse'), icon: <X />, onSelect: () => run([s.stream_id], 'refuse') },
          { label: t('admin.epg_choose'), icon: <Replace />, onSelect: () => setChoosing(s) },
        ]} />
      </div>
    )),
  ];
  const decisionColumns: Column<EPGDecision>[] = [
    { key: 'name', header: t('admin.col_channel'), cell: (d) => <span className="block truncate font-medium">{d.name}</span> },
    { key: 'guide', header: t('admin.col_epg_id'), cell: (d) => <code className="block truncate text-xs">{d.channel_id}</code> },
    { key: 'decision', header: t('admin.epg_col_decision'), cell: (d) => <Badge tone={d.refused ? 'warning' : 'success'}>{t(d.refused ? 'admin.epg_decision_refused' : 'admin.epg_decision_chosen')}</Badge> },
    { key: 'when', header: t('admin.epg_col_decided'), hideBelow: 'md', cell: (d) => <span className="text-text-2">{fmtRelative(d.created_at, lang)}</span> },
    actionsColumn(t('admin.actions'), (d) => canWrite && <Button size="sm" icon={<Undo2 />} onClick={() => forgetThese([d])} disabled={forget.isPending}>{t('admin.epg_forget')}</Button>),
  ];
  const picked = tab === 'suggestions'
    ? (suggestions.data?.rows ?? []).filter((s) => selected.has(s.stream_id)).map((s) => s.stream_id)
    : [];
  const pickedDecisions = tab === 'decisions' ? (decisions.data?.rows ?? []).filter((d) => selected.has(decisionKey(d))) : [];

  return (
    <Card>
      <CardHeader icon={<ListChecks />} title={t('admin.epg_review_title')} description={t('admin.epg_review_sub')}
        actions={canWrite && tab === 'suggestions' ? <Button icon={<RefreshCw className={cn(suggest.isPending && 'animate-spin')} />} onClick={searchAgain} disabled={suggest.isPending}>{t('admin.epg_look_again')}</Button>
          : canWrite && (decisions.data?.total ?? 0) > 0 ? (
            <Button onClick={() => confirmAction({
              title: t('admin.epg_forget_all_title'), description: t('admin.epg_forget_all_desc'), confirmLabel: t('admin.epg_forget_all'),
              action: () => forget.mutateAsync({ all: true }), success: false,
            })}>{t('admin.epg_forget_all')}</Button>
          ) : undefined} />
      <Toolbar>
        <Segmented<'suggestions' | 'decisions'> value={tab} onChange={setTab} options={[
          { value: 'suggestions', label: t('admin.epg_tab_suggestions'), count: suggestions.data?.total },
          { value: 'decisions', label: t('admin.epg_tab_decisions'), count: decisions.data?.total },
        ]} />
        <div className="flex-1" />
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />
      </Toolbar>
      {tab === 'suggestions' ? (
        <DataTable rows={suggestions.data?.rows} columns={suggestionColumns} rowKey={(s) => s.stream_id} loading={suggestions.isLoading} keys={false}
          busy={suggestions.isFetching && suggestions.isPlaceholderData}
          selection={canWrite ? { selected, onChange: setSelected } : undefined}
          server={{ page, perPage: PER_PAGE, total: suggestions.data?.total ?? 0, onPage: setPage }}
          empty={<EmptyState icon={<ListChecks />} title={t('admin.epg_no_suggestions')} description={t('admin.epg_no_suggestions_sub')} />} />
      ) : (
        <DataTable rows={decisions.data?.rows} columns={decisionColumns} rowKey={decisionKey} loading={decisions.isLoading} keys={false}
          busy={decisions.isFetching && decisions.isPlaceholderData}
          selection={canWrite ? { selected, onChange: setSelected } : undefined}
          server={{ page, perPage: PER_PAGE, total: decisions.data?.total ?? 0, onPage: setPage }}
          empty={<EmptyState icon={<ListChecks />} title={t('admin.epg_no_decisions')} description={t('admin.epg_no_decisions_sub')} />} />
      )}
      <BulkBar count={picked.length + pickedDecisions.length} label={t('admin.bulk_selected', { n: picked.length + pickedDecisions.length })} clearLabel={t('admin.bulk_clear')} onClear={() => setSelected(new Set())}>
        {tab === 'suggestions' ? <>
          <Button size="sm" variant="primary" icon={<Check />} loading={decide.isPending} onClick={() => run(picked, 'accept')}>{t('admin.epg_accept')}</Button>
          <Button size="sm" icon={<X />} disabled={decide.isPending} onClick={() => run(picked, 'refuse')}>{t('admin.epg_refuse')}</Button>
        </> : <Button size="sm" icon={<Undo2 />} loading={forget.isPending} onClick={() => forgetThese(pickedDecisions)}>{t('admin.epg_forget')}</Button>}
      </BulkBar>
      {choosing && <ChooseGuide suggestion={choosing} onClose={() => setChoosing(null)} />}
    </Card>
  );
}

/** "Choose another": search the guide channels and take one; the proposed one is rejected with it. */
function ChooseGuide({ suggestion, onClose }: { suggestion: EPGSuggestion; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const decide = useEPGDecide();
  const [q, setQ] = useState(suggestion.epg_name);
  const [debounced, setDebounced] = useState(q);
  useEffect(() => { const h = setTimeout(() => setDebounced(q), 250); return () => clearTimeout(h); }, [q]);
  const channels = useEPGChannels(debounced);
  const [picked, setPicked] = useState('');
  const save = async () => {
    try {
      await decide.mutateAsync({ ids: [suggestion.stream_id], verdict: 'choose', channel_id: picked });
      toast(t('admin.saved'));
      onClose();
    } catch (e) { toast(errorMessage(e), 'error'); }
  };
  return (
    <Modal open onClose={onClose} width={560} title={t('admin.epg_choose_title', { name: suggestion.stream })} description={t('admin.epg_choose_sub')}
      footer={<>
        <Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button variant="primary" loading={decide.isPending} disabled={!picked} onClick={save}>{t('admin.save')}</Button>
      </>}>
      <SearchInput value={q} onChange={setQ} placeholder={t('admin.epg_search')} className="sm:w-full" />
      <div className="max-h-80 overflow-y-auto rounded-md border border-border">
        {(channels.data ?? []).length === 0 && <div className="px-3 py-4 text-center text-[13px] text-muted">{t('admin.no_results')}</div>}
        {(channels.data ?? []).filter((c) => c.channel_id !== suggestion.channel_id).map((c) => (
          <button key={`${c.source_id}:${c.channel_id}`} type="button" onClick={() => setPicked(c.channel_id)} aria-pressed={c.channel_id === picked}
            className={cn('flex w-full items-center gap-3 border-b border-border px-3 py-2 text-left text-sm last:border-0 hover:bg-surface-2', c.channel_id === picked && 'bg-primary-soft')}>
            <span className="min-w-0 flex-1">
              <span className="block truncate font-medium">{c.name}</span>
              <code className="block truncate text-xs text-muted">{c.channel_id}</code>
            </span>
            <Badge>{c.source_name}</Badge>
            {c.channel_id === picked && <Check className="size-4 text-primary" />}
          </button>
        ))}
      </div>
    </Modal>
  );
}
