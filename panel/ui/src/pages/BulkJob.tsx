import { useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { useI18n } from '../lib/i18n';
import { bulkJobStatus, withdrawBulkJob, type BulkJob } from '../lib/queries';
import { Alert, Button, Modal, useToast } from '../components/ui';

/** What a bulk action is called on the bar (the raw action for those without a label). */
const ACTION_LABELS: Record<string, string> = {
  delete: 'admin.delete', enable: 'admin.bulk_activate', disable: 'admin.bulk_deactivate', extend: 'admin.extend',
  max_connections: 'admin.bulk_connections', message: 'admin.box_message', box_command: 'admin.box_actions',
  expiry: 'admin.bulk_expiry', owner: 'admin.col_owner', adult_mode: 'admin.adult_short', vod_language: 'admin.vod_language', provider: 'admin.provider',
  transcode: 'admin.tab_encoding', epg_offset: 'admin.epg_offset', restart_schedule: 'admin.auto_restart',
  stop: 'admin.ctl_stop', restart: 'admin.ctl_restart', name_sync_on: 'admin.title_sync', name_sync_off: 'admin.title_sync',
};
const actionKey = (a: string) => ACTION_LABELS[a] ?? (a.startsWith('categories_') ? 'admin.f_categories' : a.startsWith('bouquets_') ? 'admin.nav_bouquets' : a.startsWith('servers_') ? 'admin.servers_title' : '');

/** Records whose change broke off without an answer: it may have been made, so they are not selected again. */
export function UnclearNote({ kind, ids }: { kind: 'lines' | 'streams'; ids?: number[] }) {
  const { t, lang } = useI18n();
  if (!ids?.length) return null;
  const shown = ids.slice(0, 100).map((id) => `#${id}`).join(', ');
  return (
    <Alert tone="warning" title={t(`admin.bulk_unclear_${kind}`, { n: ids.length.toLocaleString(lang) })}>
      <p>{t('admin.bulk_unclear_desc')}</p>
      <p className="mt-1 max-h-32 overflow-y-auto font-mono text-xs break-words">{shown}{ids.length > 100 ? ' …' : ''}</p>
    </Alert>
  );
}

/**
 * Progress of a mass edit running in the background: how many of the selection
 * are done, what failed, and why a refused job stopped. Closing the window does
 * not stop the job; kept: the records not changed stay selected; onFinished runs once when it ends (while the window is open).
 */
export function BulkJobModal({ kind, id, kept, onClose, onFinished }: { kind: 'lines' | 'streams'; id: string; kept: boolean; onClose: () => void; onFinished: (j: BulkJob) => void }) {
  const { t, lang } = useI18n();
  const q = useQuery({
    queryKey: ['bulk-job', kind, id], queryFn: () => bulkJobStatus(kind, id),
    refetchInterval: (s) => (s.state.data?.state === 'done' ? false : 1000),
  });
  const j = q.data;
  const told = useRef(false);
  useEffect(() => {
    if (j?.state === 'done' && !told.current) { told.current = true; onFinished(j); }
  }, [j, onFinished]);
  const n = (x: number) => x.toLocaleString(lang);
  const running = !j || j.state === 'running';
  const pct = j && j.total > 0 ? Math.min(100, Math.round((j.done / j.total) * 100)) : 0;
  const key = j ? actionKey(j.action) : '';
  // commands to boxes are handed out in turns: what no box has taken yet can be taken back, also after the job is through
  const qc = useQueryClient();
  const toast = useToast();
  const [withdrawing, setWithdrawing] = useState(false);
  const withdraw = async () => {
    setWithdrawing(true);
    try { qc.setQueryData(['bulk-job', kind, id], await withdrawBulkJob(id)); } catch (e) { toast((e as Error).message, 'error'); } finally { setWithdrawing(false); }
  };
  const commands = j?.action === 'box_command';
  return (
    <Modal open onClose={onClose} title={t('admin.bulkjob_title')} description={j && (key ? t(key) : j.action)}
      footer={<>
        {commands && j.withdrawn === undefined && <Button loading={withdrawing} onClick={() => { void withdraw(); }}>{t('admin.box_withdraw_all')}</Button>}
        <Button variant={running ? 'secondary' : 'primary'} onClick={onClose}>{running ? t('admin.bulkjob_close_runs_on') : t('admin.close')}</Button>
      </>}>
      <div className="space-y-4">
        {q.error && <Alert tone="danger">{(q.error as Error).message}</Alert>}
        <div>
          <div className="mb-1.5 flex justify-between text-[13px] text-text-2">
            <span className="tabular">{t('admin.bulkjob_progress', { done: n(j?.done ?? 0), total: n(j?.total ?? 0) })}</span>
            <span className="tabular">{pct}%</span>
          </div>
          <div className="h-2 w-full overflow-hidden rounded-full bg-surface-3" role="progressbar" aria-valuemin={0} aria-valuemax={j?.total ?? 0} aria-valuenow={j?.done ?? 0}>
            <div className={`h-full rounded-full transition-[width] ${j?.error ? 'bg-danger' : 'bg-primary'}`} style={{ width: `${pct}%` }} />
          </div>
        </div>
        {running && <p className="text-[13px] text-muted">{t('admin.bulkjob_running')}</p>}
        {commands && j.withdrawn === undefined && <p className="text-[13px] text-muted">{t('admin.box_withdraw_hint')}</p>}
        {commands && j.withdrawn !== undefined && <Alert tone="info">{t('admin.box_withdrawn_n', { n: n(j.withdrawn) })}</Alert>}
        {j?.error && <Alert tone="danger">{t('admin.bulkjob_stopped', { message: j.error.message || `HTTP ${j.status}` })}</Alert>}
        {j && !running && <UnclearNote kind={kind} ids={j.unclear_ids} />}
        {j && !running && !j.error && (j.failed_count === 0
          ? <Alert tone="success">{t('admin.bulkjob_done', { n: n(j.ok) })}</Alert>
          : <Alert tone="warning">{t('admin.bulkjob_partial', { ok: n(j.ok), failed: n(j.failed_count) })}</Alert>)}
        {j && !running && !!j.never_expires && <p className="text-[13px] text-muted">{t('admin.bulk_never_expires', { n: n(j.never_expires) })}</p>}
        {j && !running && !!j.no_box && <p className="text-[13px] text-muted">{t('admin.bulk_no_box', { n: n(j.no_box) })}</p>}
        {j && !running && !!j.unchanged && <p className="text-[13px] text-muted">{t('admin.bulk_unchanged', { n: n(j.unchanged) })}</p>}
        {kept && j && !running && (j.failed_ids?.length ?? 0) > 0 && <p className="text-[13px] text-muted">{t(`admin.bulk_failed_selected_${kind}`)}</p>}
        {j && j.failed.length > 0 && (
          <div>
            <div className="mb-1 text-[13px] font-medium text-text">{t('admin.bulk_failed_title', { n: n(j.failed_count) })}</div>
            <ul className="max-h-60 divide-y divide-border overflow-y-auto text-[13px]">
              {j.failed.map((f) => <li key={f.id} className="flex gap-3 py-1.5"><span className="w-20 shrink-0 font-mono text-muted">#{f.id}</span><span className="text-danger">{f.message || `HTTP ${f.status}`}</span></li>)}
            </ul>
            {j.failed_count > j.failed.length && <p className="mt-1 text-xs text-muted">{t('admin.bulkjob_more_failed', { n: n(j.failed_count - j.failed.length) })}</p>}
          </div>
        )}
      </div>
    </Modal>
  );
}
