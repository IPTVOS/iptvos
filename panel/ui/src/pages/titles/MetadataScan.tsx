import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Clapperboard, LoaderCircle, Square } from 'lucide-react';
import { Link } from 'react-router';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { Alert, Button, Menu, useConfirm, useToast } from '../../components/ui';
import { formatLocale } from '../../lib/format';

type Kind = 'movie' | 'series';
interface Queue { queued: number; new: number; rate: number }

/** What waits for TMDB among the movies or series (#516): polled while something does. */
function useMetadataQueue(kind: Kind) {
  return useQuery({
    queryKey: ['titles-metadata', kind],
    queryFn: () => api<Queue>('GET', `/api/admin/titles/metadata?kind=${kind}`),
    refetchInterval: (q) => (q.state.data && q.state.data.queued + q.state.data.new > 0 ? 5000 : false),
  });
}

/** Header menu: fetch the metadata of the titles without it, or of every title, again.
 *  A new title gets it once by itself; these are the scans by hand. */
export function MetadataMenu({ kind, disabled }: { kind: Kind; disabled?: boolean }) {
  const { t } = useI18n();
  const toast = useToast();
  const confirm = useConfirm();
  const qc = useQueryClient();
  const q = useMetadataQueue(kind);
  const start = async (scope: 'missing' | 'all') => {
    if (scope === 'all' && !(await confirm({
      title: t('admin.t_meta_all'), description: t('admin.t_meta_all_confirm', { rate: q.data?.rate ?? 10 }),
      confirmLabel: t('admin.t_meta_start'), cancelLabel: t('admin.cancel'),
    }))) return;
    try {
      const r = await api<{ queued: number }>('POST', '/api/admin/titles/metadata', { kind, scope });
      toast(r.queued ? t('admin.t_meta_queued', { n: r.queued.toLocaleString(formatLocale()) }) : t('admin.t_meta_none'), 'success');
      qc.invalidateQueries({ queryKey: ['titles-metadata', kind] });
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Menu label={t('admin.t_meta')} trigger={(p) => <Button {...p} icon={<Clapperboard />} disabled={disabled}>{t('admin.t_meta')}</Button>} items={[
      { label: t('admin.t_meta_missing'), onSelect: () => start('missing') },
      { label: t('admin.t_meta_all'), onSelect: () => start('all') },
    ]} />
  );
}

/** The running scan: how many are left, at what rate, and a stop. Without a TMDB key nothing
 *  runs (the page asks for the key instead). */
export function MetadataProgress({ kind, canStop, configured }: { kind: Kind; canStop: boolean; configured: boolean }) {
  const { t } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const q = useMetadataQueue(kind).data;
  if (!configured || !q || q.queued + q.new === 0) return null;
  const stop = async () => {
    try {
      await api('DELETE', `/api/admin/titles/metadata?kind=${kind}`);
      qc.invalidateQueries({ queryKey: ['titles-metadata', kind] });
      qc.invalidateQueries({ queryKey: ['titles'] });
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Alert tone="info" className="mb-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <LoaderCircle className="size-4 animate-spin" aria-hidden />
        <span className="flex-1">
          {t('admin.t_meta_progress', { n: (q.queued + q.new).toLocaleString(formatLocale()), rate: q.rate })}
          {q.new > 0 && <> {t('admin.t_meta_progress_new', { n: q.new.toLocaleString(formatLocale()) })}</>}
          {' '}<Link to="/settings#integrations" className="font-medium text-primary hover:underline">{t('admin.t_meta_rate_link')}</Link>
        </span>
        {canStop && q.queued > 0 && <Button size="sm" icon={<Square />} onClick={stop}>{t('admin.t_meta_stop')}</Button>}
      </div>
    </Alert>
  );
}
