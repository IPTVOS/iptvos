import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { History, RefreshCcw, Undo2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import type { SettingsValues, Stream } from '../lib/types';
import { Badge, Button, Card, CardBody, CardHeader, Field, Select, useConfirm, useToast } from '../components/ui';

interface NameChange { id: number; at: string; old_name: string; new_name: string; provider_id: number | null; source: 'sync' | 'restore' }
interface SyncResult { checked: number; renamed: { id: number; old_name: string; new_name: string }[] }

/** A channel's name history (title sync) with restore. */
export function NameHistory({ streamId, canWrite, onRestored }: { streamId: number; canWrite: boolean; onRestored: (s: Stream) => void }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const history = useQuery({ queryKey: ['name-history', streamId], queryFn: () => api<NameChange[]>('GET', `/api/admin/streams/${streamId}/name-history`) });
  const restore = useMutation({
    mutationFn: (id: number) => api<Stream>('POST', `/api/admin/streams/${streamId}/name-history/${id}/restore`),
    onSuccess: (s) => {
      onRestored(s);
      toast(t('admin.title_restored'));
      qc.invalidateQueries({ queryKey: ['name-history', streamId] });
      qc.invalidateQueries({ queryKey: ['streams'] });
    },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const list = history.data ?? [];
  if (list.length === 0) return null;
  const ask = async (c: NameChange) => {
    if (await confirm({ title: t('admin.title_restore'), description: t('admin.title_restore_desc', { name: c.old_name }), confirmLabel: t('admin.title_restore'), cancelLabel: t('admin.cancel') })) {
      restore.mutate(c.id);
    }
  };
  return (
    <Card>
      <CardHeader icon={<History />} title={t('admin.title_history')} description={t('admin.title_history_sub')} />
      <ul className="divide-y divide-border text-[13px]">
        {list.map((c) => (
          <li key={c.id} className="flex flex-wrap items-center gap-x-3 gap-y-1 px-5 py-2.5">
            <span className="min-w-0 flex-1">
              <span className="text-muted line-through">{c.old_name}</span>
              <span className="mx-1.5 text-muted">→</span>
              <span className="font-medium text-text">{c.new_name}</span>
            </span>
            <Badge tone={c.source === 'sync' ? 'info' : 'neutral'}>{t(c.source === 'sync' ? 'admin.title_by_provider' : 'admin.title_by_restore')}</Badge>
            <span className="text-xs text-muted">{fmtRelative(c.at, lang)}</span>
            {canWrite && c.source === 'sync' && (
              <Button size="sm" variant="ghost" icon={<Undo2 />} loading={restore.isPending} onClick={() => ask(c)}>{t('admin.title_restore')}</Button>
            )}
          </li>
        ))}
      </ul>
    </Card>
  );
}

/** Provider page: sync the names of its title-synced channels now. */
export function TitleSyncButton({ providerId }: { providerId: number }) {
  const { t } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const run = useMutation({
    mutationFn: () => api<SyncResult>('POST', `/api/admin/providers/${providerId}/title-sync`),
    onSuccess: (r) => {
      qc.invalidateQueries({ queryKey: ['streams'] });
      if (r.checked === 0) toast(t('admin.title_sync_none'));
      else if (r.renamed.length === 0) toast(t('admin.title_sync_unchanged', { n: r.checked }), 'success');
      else toast(t('admin.title_sync_done', { n: r.renamed.length, list: r.renamed.slice(0, 3).map((x) => `${x.old_name} → ${x.new_name}`).join(', ') }), 'success');
    },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  return <Button icon={<RefreshCcw />} loading={run.isPending} onClick={() => run.mutate()}>{t('admin.title_sync_now')}</Button>;
}

/** Settings → General: how often title sync runs. */
export function TitleSyncSettings({ v, set, ro }: { v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader icon={<RefreshCcw />} accent="violet" title={t('admin.title_sync')} description={t('admin.title_sync_desc')} />
      <CardBody>
        <Field label={t('admin.title_sync_every')} hint={t('admin.title_sync_every_hint')}>
          {(id) => (
            <Select id={id} value={v.title_sync_hours} disabled={ro} onChange={(e) => set('title_sync_hours')(Number(e.target.value))}>
              <option value={0}>{t('admin.health_off')}</option>
              {[1, 3, 6, 12, 24].map((h) => <option key={h} value={h}>{t('admin.every_n_hours', { n: h })}</option>)}
            </Select>
          )}
        </Field>
      </CardBody>
    </Card>
  );
}
