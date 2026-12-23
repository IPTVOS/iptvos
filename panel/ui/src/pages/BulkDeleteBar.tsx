import type { ReactNode } from 'react';
import { Trash2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import type { BulkDeleteResult } from '../lib/queries';
import { BulkBar, Button, errorMessage, useConfirm, useToast } from '../components/ui';

/**
 * The bar under a list with selected rows (categories, bouquets): "n selected · Delete".
 * Asks, deletes, then tells what was deleted and what was not (and why); the rows not
 * deleted stay selected (`onDone` gets their ids).
 */
export function BulkDeleteBar({ rows, title, description, remove, busy, onDone, onClear }: {
  rows: { id: number; name: string }[];
  title: string; description?: ReactNode;
  remove: (ids: number[]) => Promise<BulkDeleteResult>;
  busy: boolean;
  onDone: (failed: number[]) => void;
  onClear: () => void;
}) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const toast = useToast();

  const ask = async () => {
    if (!await confirm({ title, description, danger: true, confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel') })) return;
    let r: BulkDeleteResult;
    try {
      r = await remove(rows.map((x) => x.id));
    } catch (e) {
      toast(errorMessage(e), 'error');
      return;
    }
    onDone(r.failed.map((f) => f.id));
    if (!r.failed.length) {
      toast(t('admin.bulk_deleted', { n: r.deleted.length }));
      return;
    }
    const name = new Map(rows.map((x) => [x.id, x.name]));
    const names = r.failed.slice(0, 5).map((f) => name.get(f.id) ?? `#${f.id}`).join(', ') + (r.failed.length > 5 ? ' …' : '');
    toast(`${t('admin.bulk_delete_partial', { n: r.deleted.length, m: r.failed.length })} ${names}. ${r.failed[0].message}`, 'error');
  };

  return (
    <BulkBar count={rows.length} label={t('admin.bulk_selected', { n: rows.length })} clearLabel={t('admin.bulk_clear')} onClear={onClear}>
      <Button size="sm" variant="danger" icon={<Trash2 />} loading={busy} onClick={ask}>{t('admin.delete')}</Button>
    </BulkBar>
  );
}
