import { useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { Save, Undo2 } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Badge } from './Badge';
import { Button } from './Button';
import { PageBar } from './PageBar';

/**
 * The save bar of every full-page form, in the shell's bottom dock (PageBar): right above the footer, as
 * wide as the content column. Left: what the save means (unsaved changes, cost …); right: extra buttons,
 * Discard / Cancel, then the primary Save. Put it inside the <form>: the bar is drawn in the dock, its
 * buttons still belong to that form (the `form` attribute), so Save and Enter submit it.
 */
export function FormBar({ saveLabel, saveIcon, saving, disabled, dirty, onDiscard, onCancel, cancelLabel, info, extra, saveTitle, className, autoHide }: {
  saveLabel?: ReactNode;
  saveIcon?: ReactNode;
  saving?: boolean;
  disabled?: boolean;
  /** unsaved changes: shows the badge (and Discard when onDiscard is given) */
  dirty?: boolean;
  onDiscard?: () => void;
  onCancel?: () => void;
  cancelLabel?: ReactNode;
  /** left side, e.g. the cost of a new line */
  info?: ReactNode;
  /** buttons before Cancel */
  extra?: ReactNode;
  saveTitle?: string;
  className?: string;
  /** only while there are unsaved changes (a page whose sections save on their own too: Settings) */
  autoHide?: boolean;
}) {
  const { t } = useI18n();
  const anchor = useRef<HTMLSpanElement>(null);
  const own = useId();
  const [form, setForm] = useState<string>();
  useLayoutEffect(() => {
    const f = anchor.current?.closest('form');
    if (!f) return;
    if (!f.id) f.id = `form-${own.replace(/[^a-zA-Z0-9_-]/g, '')}`;
    setForm(f.id);
  }, [own]);
  const show = !autoHide || dirty;
  return (
    <>
      <span ref={anchor} hidden />
      {show && (
        <PageBar className={className}>
          <div className="mr-auto flex min-w-0 items-center gap-2 text-[13px] text-muted">
            {dirty && <Badge tone="warning" dot>{t('ui.unsaved_changes')}</Badge>}
            {info}
          </div>
          {extra}
          {dirty && onDiscard && <Button icon={<Undo2 />} onClick={onDiscard}>{t('ui.discard')}</Button>}
          {onCancel && <Button onClick={onCancel}>{cancelLabel ?? t('admin.cancel')}</Button>}
          <Button type="submit" form={form} variant="primary" icon={saveIcon ?? <Save />} loading={saving} disabled={disabled} title={saveTitle}>{saveLabel ?? t('admin.save')}</Button>
        </PageBar>
      )}
    </>
  );
}
