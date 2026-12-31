import { useState } from 'react';
import { Download, Images, RefreshCw, Wand2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtBytes, formatLocale } from '../lib/format';
import { useAutoAssignLogos, useLogoAction, useLogoStatus } from '../lib/queries';
import type { LogoAssignResult } from '../lib/types';
import { Alert, Button, Card, CardBody, CardHeader, Modal, Meter, Segmented, useToast } from '../components/ui';

/** Settings card: hosted tv-logos library (index, cache, download all). Its API belongs to the
 * channels' area, so that right decides, not the settings' one. */
export function LogoLibraryCard() {
  const { t } = useI18n();
  const canWrite = useAuth().can('channels', 'write');
  const toast = useToast();
  const [poll, setPoll] = useState(false);
  const status = useLogoStatus(poll);
  const action = useLogoAction();
  const s = status.data;
  if (s?.job.running === false && poll) setTimeout(() => setPoll(false), 0);

  const run = async (what: 'sync' | 'download') => {
    try {
      await action.mutateAsync(what);
      if (what === 'download') setPoll(true);
      else toast(t('admin.logo_index_synced'));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Card>
      <CardHeader icon={<Images />} title={t('admin.logo_library')} description={t('admin.logo_library_card_sub')} />
      <CardBody className="space-y-4">
        <dl className="grid grid-cols-[auto_1fr] gap-x-6 gap-y-2 text-[13px]">
          <dt className="text-muted">{t('admin.logos_indexed')}</dt><dd className="tabular">{s?.indexed.toLocaleString(formatLocale()) ?? '…'}</dd>
          <dt className="text-muted">{t('admin.logos_cached')}</dt><dd className="tabular">{s ? `${s.cached.toLocaleString(formatLocale())} · ${fmtBytes(s.cached_bytes)}` : '…'}</dd>
        </dl>
        {s?.job.running && (
          <div className="space-y-1">
            <Meter tone="progress" value={s.job.done} max={Math.max(1, s.job.total)} />
            <p className="text-xs text-muted">{t('admin.logos_downloading', { done: s.job.done.toLocaleString(formatLocale()), total: s.job.total.toLocaleString(formatLocale()) })}</p>
          </div>
        )}
        {canWrite && (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" icon={<RefreshCw />} loading={action.isPending && action.variables === 'sync'} onClick={() => run('sync')}>{t('admin.logos_sync')}</Button>
            <Button size="sm" icon={<Download />} disabled={s?.job.running} onClick={() => run('download')}>{t('admin.logos_download_all')}</Button>
          </div>
        )}
        <p className="text-xs text-muted">{t('admin.logo_hosting_hint')}</p>
      </CardBody>
    </Card>
  );
}

/** Channels page: assign library logos to channels by name (preview first). */
export function AutoAssignLogosDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const assign = useAutoAssignLogos();
  const toast = useToast();
  const [mode, setMode] = useState<'missing' | 'all'>('missing');
  const [preview, setPreview] = useState<LogoAssignResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const run = async (apply: boolean) => {
    setError(null);
    try {
      const r = await assign.mutateAsync({ mode, apply });
      if (apply) { toast(t('admin.logos_assigned', { n: r.matched })); onClose(); } else setPreview(r);
    } catch (e) { setError((e as Error).message); }
  };
  return (
    <Modal open onClose={onClose} width={640} title={t('admin.logos_auto_assign')} description={t('admin.logos_auto_assign_sub')}
      footer={<>
        <Button onClick={onClose}>{t('admin.cancel')}</Button>
        {preview ? <Button variant="primary" icon={<Wand2 />} loading={assign.isPending} disabled={preview.matched === 0} onClick={() => run(true)}>{t('admin.logos_apply_n', { n: preview.matched })}</Button>
          : <Button variant="primary" loading={assign.isPending} onClick={() => run(false)}>{t('admin.preview')}</Button>}
      </>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <Segmented<'missing' | 'all'> value={mode} onChange={(v) => { setMode(v); setPreview(null); }} options={[
        { value: 'missing', label: t('admin.logos_mode_missing') }, { value: 'all', label: t('admin.logos_mode_all') },
      ]} />
      <p className="text-[13px] text-muted">{mode === 'missing' ? t('admin.logos_mode_missing_desc') : t('admin.logos_mode_all_desc')}</p>
      {preview && (
        <>
          <p className="text-sm text-text-2">{t('admin.logos_preview', { matched: preview.matched, checked: preview.checked, rehosted: preview.rehosted })}</p>
          <div className="grid max-h-[28rem] grid-cols-2 gap-2 overflow-y-auto sm:grid-cols-3">
            {preview.samples.map((s) => (
              <div key={s.stream} className="flex items-center gap-2 rounded-md border border-border p-2">
                <div className="flex size-10 shrink-0 items-center justify-center rounded bg-[#2a2d33] p-1"><img src={s.logo} alt="" loading="lazy" className="max-h-full max-w-full object-contain" /></div>
                <span className="line-clamp-2 text-xs">{s.stream}</span>
              </div>
            ))}
          </div>
        </>
      )}
    </Modal>
  );
}
