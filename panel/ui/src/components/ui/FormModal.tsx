import { useState, type ReactNode } from 'react';
import { useI18n } from '../../lib/i18n';
import { ApiError } from '../../lib/api';
import { Modal } from './Modal';
import { FieldError, FieldErrorContext } from './Form';
import { Button } from './Button';
import { Alert } from './Security';
import { useToast } from './Toast';
import { errorMessage } from './Actions';

/**
 * A modal with a form: Cancel + Save in the footer, the submit's error as an alert on top,
 * "Saved." and close on success – the skeleton of every edit drawer. `onSubmit` validates
 * and saves; it throws (or rejects) to show a message and stay open, and may return `false`
 * to stay open without one (it showed the problem itself). A thrown FieldError – or an API
 * error whose code `fields` maps to a field – shows under that Field `name` instead.
 * Enter in a field, or ⌘/Ctrl+Enter anywhere (a textarea), saves (Modal).
 */
export function FormModal({ open = true, onClose, title, description, width, children, onSubmit, saving, submitLabel, cancelLabel, extraFooter, error: shown, success, submitDisabled, submitIcon, submitVariant = 'primary', fields }: {
  open?: boolean;
  onClose: () => void;
  title: ReactNode;
  description?: ReactNode;
  width?: number;
  children: ReactNode;
  onSubmit: () => Promise<unknown> | unknown;
  /** a pending mutation (the Save button spins) – the submit itself spins anyway */
  saving?: boolean;
  submitLabel?: string;
  cancelLabel?: string;
  /** more buttons left of Cancel (a "Test" button) */
  extraFooter?: ReactNode;
  /** an error the caller shows itself (field validation), above the form */
  error?: string | null;
  /** the toast on success ("Saved."; false: none) */
  success?: string | false;
  /** the Save button while the form is not complete */
  submitDisabled?: boolean;
  submitIcon?: ReactNode;
  /** 'danger' for a destructive confirmation (switching VOD off) */
  submitVariant?: 'primary' | 'danger';
  /** the API's error codes that belong to one field: { bad_amount: 'amount' } (Field name="amount") */
  fields?: Record<string, string>;
}) {
  const { t } = useI18n();
  const toast = useToast();
  const [error, setError] = useState<string | null>(null);
  const [fieldError, setFieldError] = useState<{ field: string; message: string } | null>(null);
  const [busy, setBusy] = useState(false);
  const submit = async () => {
    setError(null);
    setFieldError(null);
    setBusy(true);
    try {
      if ((await onSubmit()) === false) return;
      if (success !== false) toast(success ?? t('admin.saved'));
      onClose();
    } catch (e) {
      const field = e instanceof FieldError ? e.field : e instanceof ApiError ? fields?.[e.code] : undefined;
      if (field) setFieldError({ field, message: errorMessage(e) });
      else setError(errorMessage(e));
    } finally {
      setBusy(false);
    }
  };
  return (
    <Modal open={open} onClose={onClose} onSubmit={submit} onInvalid={() => setError(t('ui.check_marked'))} width={width} title={title} description={description}
      footer={<>
        {extraFooter}
        <Button onClick={onClose}>{cancelLabel ?? t('admin.cancel')}</Button>
        <Button type="submit" variant={submitVariant} icon={submitIcon} loading={saving || busy} disabled={submitDisabled} title={t('ui.save_shortcut')}>{submitLabel ?? t('admin.save')}</Button>
      </>}>
      {(shown || error) && <Alert tone="danger">{shown || error}</Alert>}
      <FieldErrorContext.Provider value={fieldError}>
        <div className="space-y-5" onInput={() => fieldError && setFieldError(null)}>{children}</div>
      </FieldErrorContext.Provider>
    </Modal>
  );
}
