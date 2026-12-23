import { useState, type ReactNode } from 'react';
import { AlertTriangle } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { FormModal } from './FormModal';
import { Field, Input } from './Form';

/**
 * A destructive action that needs more than yes/no: a reason, a note, an option
 * (suspend, terminate, refund). FormModal with a red button that stays off until
 * `typed.text` (the e-mail, the name, the IP) is typed. A plain yes/no – with or
 * without typing – is `useConfirmAction({ danger: true, typed })`.
 */
export function DangerModal({ open = true, onClose, title, description, confirmLabel, typed, onConfirm, success, submitDisabled, children }: {
  open?: boolean;
  onClose: () => void;
  title: ReactNode;
  description?: ReactNode;
  confirmLabel: string;
  /** the text to type; `accept`: other texts that confirm as well (a VPS: its name or its IP) */
  typed?: { text: string; accept?: string[] };
  /** does it; throws to show the message and stay open (FormModal) */
  onConfirm: () => Promise<unknown> | unknown;
  /** the toast when done (false: none) */
  success?: string | false;
  /** the form's own fields are not complete (a reason is required) */
  submitDisabled?: boolean;
  /** the form's fields: a reason, a note to the customer … */
  children?: ReactNode;
}) {
  const { t } = useI18n();
  const [value, setValue] = useState('');
  const norm = (v: string) => v.trim().toLowerCase();
  const typedOK = !typed || [typed.text, ...(typed.accept ?? [])].some((x) => norm(x) !== '' && norm(value) === norm(x));
  return (
    <FormModal open={open} onClose={onClose} title={title} description={description} onSubmit={onConfirm} success={success}
      submitLabel={confirmLabel} submitVariant="danger" submitIcon={<AlertTriangle />} submitDisabled={!typedOK || submitDisabled}>
      {children}
      {typed && (
        <Field label={<>{t('ui.type_to_confirm')} <b className="font-mono">{typed.text}</b></>}>
          {(id) => <Input id={id} value={value} onChange={(e) => setValue(e.target.value)} autoComplete="off" spellCheck={false} placeholder={typed.text} className="font-mono" />}
        </Field>
      )}
    </FormModal>
  );
}
