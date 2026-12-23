import { useEffect, useMemo, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { RotateCcw, Save } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { SortableList } from './SortableList';
import { Badge, Button, Skeleton, useToast } from './ui';

interface State { own: boolean; bouquets: { id: number; name: string }[] }

/**
 * The bouquet order of one line: the global order unless the line (its
 * customer, the reseller or the team) set its own. `base` is the API path of
 * the line (/api/admin/lines/5 or /api/account/lines/5); `ns` the text keys (admin / account).
 */
export function LineBouquetOrder({ base, ns = 'admin', disabled }: { base: string; ns?: 'admin' | 'account'; disabled?: boolean }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const key = ['line-bouquet-order', base];
  const q = useQuery({ queryKey: key, queryFn: () => api<State>('GET', `${base}/bouquet-order`) });
  const saved = useMemo(() => (q.data?.bouquets ?? []).map((b) => b.id), [q.data]);
  const [order, setOrder] = useState<number[]>([]);
  useEffect(() => setOrder(saved), [saved]);
  const put = useMutation({
    mutationFn: (ids: number[]) => api<State>('PUT', `${base}/bouquet-order`, { ids }),
    onSuccess: (r) => { qc.setQueryData(key, r); toast(t(`${ns}.bq_order_saved`)); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  if (!q.data) return <Skeleton className="h-40" />;
  if (q.data.bouquets.length < 2) return <p className="text-[13px] text-muted">{t(`${ns}.bq_order_few`)}</p>;
  const dirty = order.length !== saved.length || order.some((x, i) => x !== saved[i]);
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center gap-2 text-[13px]">
        {q.data.own ? <Badge tone="info">{t(`${ns}.bq_order_own`)}</Badge> : <Badge>{t(`${ns}.bq_order_global`)}</Badge>}
        <span className="text-muted">{t(`${ns}.bq_order_hint`)}</span>
      </div>
      <SortableList items={q.data.bouquets.map((b) => ({ id: b.id, label: b.name }))} order={order} onChange={setOrder} disabled={disabled} height={320} />
      <div className="flex flex-wrap justify-end gap-2">
        {q.data.own && <Button size="sm" icon={<RotateCcw />} disabled={disabled} loading={put.isPending && put.variables?.length === 0} onClick={() => put.mutate([])}>{t(`${ns}.bq_order_reset`)}</Button>}
        <Button size="sm" variant="primary" icon={<Save />} disabled={disabled || !dirty} loading={put.isPending && (put.variables?.length ?? 0) > 0} onClick={() => put.mutate(order)}>{t(`${ns}.bq_order_save`)}</Button>
      </div>
    </div>
  );
}
