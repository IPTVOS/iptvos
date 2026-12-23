import { useState } from 'react';
import { Flag, Plus } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtRelative } from '../../lib/format';
import { useReportAction, useReports } from '../../lib/queries';
import type { ProblemReport } from '../../lib/types';
import { Badge, Button, Card, FormModal, EmptyState, Field, Input, PageHeader, Segmented, Select, Switch, Textarea, type Tone } from '../../components/ui';

export const REPORT_REASONS = ['no_playback', 'buffering', 'wrong_audio', 'bad_quality', 'wrong_epg', 'wrong_content', 'missing_episode', 'other'] as const;
const TARGETS = ['channel', 'movie', 'series', 'episode', 'other'] as const;
const repTone: Record<ProblemReport['status'], Tone> = { open: 'warning', in_progress: 'info', resolved: 'success', rejected: 'neutral' };

function NewReportDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const act = useReportAction();
  const [f, setF] = useState({ target_kind: 'channel', target_name: '', reason: 'no_playback', message: '' });
  const set = (k: keyof typeof f, v: string) => setF((p) => ({ ...p, [k]: v }));
  const submit = async () => {
    await act.mutateAsync({ action: 'create', body: f });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={act.isPending} submitLabel={t('admin.report_send')} success={t('admin.report_sent')} title={t('admin.report_new')} description={t('admin.report_new_sub')}>
      <div className="grid grid-cols-2 gap-3">
        <Field label={t('admin.report_target')}>{(id) => <Select id={id} value={f.target_kind} onChange={(e) => set('target_kind', e.target.value)}>{TARGETS.map((k) => <option key={k} value={k}>{t(`admin.target_${k}`)}</option>)}</Select>}</Field>
        <Field label={t('admin.report_reason')}>{(id) => <Select id={id} value={f.reason} onChange={(e) => set('reason', e.target.value)}>{REPORT_REASONS.map((k) => <option key={k} value={k}>{t(`admin.reason_${k}`)}</option>)}</Select>}</Field>
      </div>
      <Field label={t('admin.report_what')} required>{(id) => <Input id={id} value={f.target_name} onChange={(e) => set('target_name', e.target.value)} placeholder={t('admin.report_what_placeholder')} required maxLength={200} />}</Field>
      <Field label={t('admin.report_message')}>{(id) => <Textarea id={id} rows={3} maxLength={1000} value={f.message} onChange={(e) => set('message', e.target.value)} />}</Field>
    </FormModal>
  );
}

function HandleDrawer({ rep, onClose }: { rep: ProblemReport; onClose: () => void }) {
  const { t } = useI18n();
  const act = useReportAction();
  const [status, setStatus] = useState<string>(rep.status === 'open' ? 'resolved' : rep.status);
  const [reply, setReply] = useState(rep.reply);
  const [allSame, setAllSame] = useState(rep.same > 1);
  const submit = () => act.mutateAsync({ action: 'update', id: rep.id, body: { status, reply, all_same: allSame } });
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={act.isPending} title={rep.target_name} description={`${t(`admin.target_${rep.target_kind}`)} · ${t(`admin.reason_${rep.reason}`)}`}>
      {rep.message && <blockquote className="rounded-md border-l-2 border-border-strong bg-surface-2 px-3 py-2 text-[13px] text-text-2">{rep.message}<div className="mt-1 text-xs text-muted">— {rep.reporter_name}</div></blockquote>}
      <Field label={t('admin.status')}>
        {() => <Segmented value={status} onChange={setStatus} options={(['in_progress', 'resolved', 'rejected'] as const).map((s) => ({ value: s, label: t(`admin.rep_${s}`) }))} />}
      </Field>
      <Field label={t('admin.reply_optional')} hint={t('admin.report_reply_hint')}>{(id) => <Textarea id={id} rows={3} maxLength={500} value={reply} onChange={(e) => setReply(e.target.value)} />}</Field>
      {rep.same > 1 && <Switch checked={allSame} onChange={setAllSame} label={t('admin.report_all_same', { n: rep.same })} description={t('admin.report_all_same_desc')} />}
    </FormModal>
  );
}

export function ReportsPage() {
  const { t, lang } = useI18n();
  const { isReseller, canWrite } = useAuth();
  const [status, setStatus] = useState(isReseller ? '' : 'open');
  const list = useReports(status);
  const [creating, setCreating] = useState(false);
  const [handle, setHandle] = useState<ProblemReport | null>(null);
  return (
    <>
      <PageHeader title={t('admin.nav_reports')} description={isReseller ? t('admin.reports_sub_reseller') : t('admin.reports_sub')}
        actions={<Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>{t('admin.report_new')}</Button>} />
      <Card>
        <div className="flex items-center gap-2 border-b border-border p-3">
          <Segmented value={status} onChange={setStatus} size="sm" options={[
            { value: 'open', label: t('admin.rep_open') }, { value: 'in_progress', label: t('admin.rep_in_progress') },
            { value: 'resolved', label: t('admin.rep_resolved') }, { value: 'rejected', label: t('admin.rep_rejected') }, { value: '', label: t('admin.filter_all') },
          ]} />
        </div>
        {list.data?.length === 0 && <EmptyState icon={<Flag />} title={t('admin.reports_empty')} />}
        <div className="divide-y divide-border">
          {(list.data ?? []).map((r) => (
            <div key={r.id} className={`flex items-center gap-3 px-4 py-2.5 ${!isReseller && canWrite ? 'cursor-pointer hover:bg-surface-2' : ''}`}
              onClick={() => !isReseller && canWrite && setHandle(r)}>
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="truncate font-medium">{r.target_name}</span>
                  <Badge tone="neutral">{t(`admin.target_${r.target_kind}`)}</Badge>
                  <Badge tone="danger">{t(`admin.reason_${r.reason}`)}</Badge>
                  {r.same > 1 && <Badge tone="warning">{t('admin.report_same_n', { n: r.same })}</Badge>}
                </div>
                <div className="truncate text-xs text-muted">
                  {r.reporter_kind === 'line' ? t('admin.line') : t('admin.reseller')} <span className="font-medium text-text-2">{r.reporter_name}</span> · {fmtRelative(r.created_at, lang)}
                  {r.handled_by && ` · ${r.handled_by}`}
                </div>
                {r.message && <div className="truncate text-xs text-text-2">“{r.message}”</div>}
                {r.reply && <div className="truncate text-xs text-primary">↳ {r.reply}</div>}
              </div>
              <Badge tone={repTone[r.status]} dot>{t(`admin.rep_${r.status}`)}</Badge>
            </div>
          ))}
        </div>
      </Card>
      {creating && <NewReportDrawer onClose={() => setCreating(false)} />}
      {handle && <HandleDrawer rep={handle} onClose={() => setHandle(null)} />}
    </>
  );
}
