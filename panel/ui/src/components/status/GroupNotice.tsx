import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import type { GroupNotice } from '../../lib/types';
import { Alert, Button } from '../ui';

/**
 * The notice of the signed-in reseller's group (Settings › Reseller groups), above the pages of
 * its panel until it ends or the reseller dismisses it (when it may).
 */
export function GroupNoticeStrip({ className }: { className?: string }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const q = useQuery({
    queryKey: ['group-notice'], refetchInterval: 5 * 60_000, retry: false, staleTime: 60_000,
    queryFn: () => api<{ notice: GroupNotice | null }>('GET', '/api/auth/notice'),
  });
  const dismiss = useMutation({
    mutationFn: () => api('POST', '/api/auth/notice/dismiss'),
    onSuccess: () => qc.setQueryData(['group-notice'], { notice: null }),
  });
  const n = q.data?.notice;
  if (!n) return null;
  return (
    <Alert tone="info" title={t('admin.gn_title')} className={className}
      action={n.dismissable ? <Button size="sm" loading={dismiss.isPending} onClick={() => dismiss.mutate()}>{t('admin.gn_dismiss')}</Button> : undefined}>
      <p className="whitespace-pre-line break-words">{n.text}</p>
    </Alert>
  );
}
