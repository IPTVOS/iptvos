import { useCallback, type ReactNode } from 'react';
import { useI18n } from '../../lib/i18n';
import { useConfirm } from './Confirm';
import { useToast } from './Toast';

/** The message of a thrown value: an Error's, or the value as text (API errors are Errors). */
export const errorMessage = (e: unknown) => (e instanceof Error ? e.message : String(e));

/** The one way an error reaches the person: the same red toast everywhere – `toastError(e)`. */
export function useToastError() {
  const toast = useToast();
  return useCallback((e: unknown) => toast(errorMessage(e), 'error'), [toast]);
}

export interface ConfirmActionOptions {
  title: ReactNode;
  description?: ReactNode;
  /** the confirming button ("Delete" for danger, "Confirm" otherwise) */
  confirmLabel?: string;
  danger?: boolean;
  /** hard to take back: the button waits until `text` is typed (ConfirmProvider) */
  typed?: { text: string; label: ReactNode; accept?: string[] };
  /** what happens on yes; a thrown error becomes the toast */
  action: () => Promise<unknown> | unknown;
  /** the toast on success ("Deleted." for danger, "Saved." otherwise; false: none) */
  success?: string | false;
}

/**
 * Ask, run, tell: the confirm dialog, the action, then "Saved." / "Deleted." or the error as a
 * toast – the flow every page used to spell out by hand. Resolves to whether the action ran
 * and succeeded.
 */
export function useConfirmAction() {
  const confirm = useConfirm();
  const toast = useToast();
  const { t } = useI18n();
  return useCallback(async (o: ConfirmActionOptions): Promise<boolean> => {
    const ok = await confirm({
      title: o.title, description: o.description, danger: o.danger, typed: o.typed,
      confirmLabel: o.confirmLabel ?? t(o.danger ? 'admin.delete' : 'admin.confirm'), cancelLabel: t('admin.cancel'),
    });
    if (!ok) return false;
    try {
      await o.action();
      if (o.success !== false) toast(o.success ?? t(o.danger ? 'admin.deleted' : 'admin.saved'));
      return true;
    } catch (e) {
      toast(errorMessage(e), 'error');
      return false;
    }
  }, [confirm, toast, t]);
}

/** Delete with the standard dialog: `const del = useDeleteAction(); del({ title, description, action })`. */
export function useDeleteAction() {
  const run = useConfirmAction();
  return useCallback((o: Omit<ConfirmActionOptions, 'danger' | 'confirmLabel'>) => run({ ...o, danger: true }), [run]);
}
