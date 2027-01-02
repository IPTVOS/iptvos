import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Languages, Play, Undo2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { dateTime } from '../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Modal, Skeleton, useConfirmAction, useToast } from '../components/ui';

interface WorkPreview { works: number; titles: number; pending: number; same_language: number; no_tmdb: number; no_language: number }
interface WorkBatch { id: number; created_at: string; created_by: string; state: 'running' | 'done' | 'undoing' | 'undone' | 'failed'; titles: number; works: number; error?: string; undone_at: string | null }

const TONE = { running: 'info', undoing: 'info', done: 'success', undone: 'neutral', failed: 'danger' } as const;

/** One title per film: groups the titles that are the same film or series in several languages. Nothing is merged or deleted; a run can be undone. */
export function WorksTool() {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirmAction();
  const [open, setOpen] = useState(false);
  const q = useQuery({
    queryKey: ['tools-works'], queryFn: () => api<{ preview: WorkPreview; batches: WorkBatch[] }>('GET', '/api/admin/tools/works'),
    // only while a run goes on, for its progress: the preview is counted over every title
    refetchInterval: (s) => (s.state.data?.batches.some((b) => b.state === 'running' || b.state === 'undoing') ? 2_000 : false),
  });
  const again = () => { void qc.invalidateQueries({ queryKey: ['tools-works'] }); void qc.invalidateQueries({ queryKey: ['title-work'] }); };
  const run = useMutation({
    mutationFn: () => api<{ batch: number }>('POST', '/api/admin/tools/works'),
    onSuccess: () => { setOpen(false); toast(t('admin.tool_started')); again(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const undo = (b: WorkBatch) => void confirm({ title: t('admin.wt_undo_title'), description: t('admin.wt_undo_desc', { n: b.titles.toLocaleString(lang) }), confirmLabel: t('admin.wt_undo'), success: t('admin.tool_started'),
    action: async () => { await api('POST', `/api/admin/tools/works/${b.id}/undo`); again(); } });
  const p = q.data?.preview;
  const busy = (q.data?.batches ?? []).some((b) => b.state === 'running' || b.state === 'undoing');
  const n = (v: number) => v.toLocaleString(lang);
  const rows: [string, number][] = p ? [
    ['admin.wt_works', p.works], ['admin.wt_titles', p.titles], ['admin.wt_pending', p.pending],
    ['admin.wt_same_language', p.same_language], ['admin.wt_no_language', p.no_language], ['admin.wt_no_tmdb', p.no_tmdb],
  ] : [];
  return (
    <Card className="lg:col-span-2">
      <CardHeader icon={<Languages />} accent="orange" title={t('admin.wt_title')} description={t('admin.wt_sub')}
        actions={<Button size="sm" icon={<Play />} disabled={!p || busy || p.pending === 0} onClick={() => setOpen(true)}>{t('admin.tool_run')}</Button>} />
      <CardBody className="space-y-4 text-[13px]">
        {q.isLoading && <Skeleton className="h-24" />}
        {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
        {p && <PreviewList rows={rows} n={n} />}
        {(q.data?.batches ?? []).length > 0 && (
          <ul className="divide-y divide-border rounded-md border border-border">
            {q.data!.batches.map((b) => (
              <li key={b.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-3 py-2">
                <div className="min-w-0 flex-1">
                  <div className="flex flex-wrap items-center gap-2 text-text">
                    {dateTime(b.created_at)}
                    <Badge tone={TONE[b.state]}>{t(`admin.wt_state_${b.state}`)}</Badge>
                  </div>
                  <div className="text-xs text-muted">{t('admin.wt_batch', { titles: n(b.titles), works: n(b.works), by: b.created_by || '–' })}</div>
                  {b.error && <div className="text-xs break-words text-danger">{b.error}</div>}
                </div>
                {(b.state === 'done' || b.state === 'failed') && <Button size="sm" icon={<Undo2 />} disabled={busy} onClick={() => undo(b)}>{t('admin.wt_undo')}</Button>}
              </li>
            ))}
          </ul>
        )}
      </CardBody>
      {open && p && (
        <Modal open onClose={() => setOpen(false)} title={t('admin.wt_title')} description={t('admin.wt_run_desc')} width={560}
          footer={<>
            <Button onClick={() => setOpen(false)}>{t('admin.cancel')}</Button>
            <Button variant="primary" icon={<Play />} loading={run.isPending} onClick={() => run.mutate()}>{t('admin.tool_run_n', { n: p.pending })}</Button>
          </>}>
          <PreviewList rows={rows} n={n} />
          {p.same_language > 0 && <Alert tone="info">{t('admin.wt_same_language_note')}</Alert>}
        </Modal>
      )}
    </Card>
  );
}

function PreviewList({ rows, n }: { rows: [string, number][]; n: (v: number) => string }) {
  const { t } = useI18n();
  return (
    <dl className="grid grid-cols-[1fr_auto] gap-x-4 gap-y-1.5">
      {rows.map(([k, v]) => <div key={k} className="contents"><dt className="text-text-2">{t(k)}</dt><dd className="text-right font-medium text-text tabular-nums">{n(v)}</dd></div>)}
    </dl>
  );
}
