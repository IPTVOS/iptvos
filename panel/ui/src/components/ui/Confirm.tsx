import { createContext, useCallback, useContext, useEffect, useId, useRef, useState, type KeyboardEvent, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { AlertTriangle } from 'lucide-react';
import { Button } from './Button';

interface ConfirmOptions {
  title: ReactNode;
  description?: ReactNode;
  confirmLabel: string;
  cancelLabel: string;
  danger?: boolean;
  /**
   * A second confirmation for actions that are hard to take back: the button stays off until
   * `text` is typed (e.g. the customer's e-mail address); `label` says what to type.
   */
  typed?: { text: string; label: ReactNode; /** other texts that confirm as well (a VPS: its name or its IP) */ accept?: string[] };
}

const ConfirmContext = createContext<((o: ConfirmOptions) => Promise<boolean>) | null>(null);

/** Promise-based confirmation dialog: `if (await confirm({...})) doIt()`. */
export function ConfirmProvider({ children }: { children: ReactNode }) {
  const [state, setState] = useState<(ConfirmOptions & { resolve: (v: boolean) => void }) | null>(null);
  const [typedValue, setTypedValue] = useState('');
  const typedInput = useRef<HTMLInputElement>(null);
  const confirmBtn = useRef<HTMLButtonElement>(null);
  const cancelBtn = useRef<HTMLButtonElement>(null);

  const confirm = useCallback((o: ConfirmOptions) => new Promise<boolean>((resolve) => { setTypedValue(''); setState({ ...o, resolve }); }), []);
  const norm = (v: string) => v.trim().toLowerCase();
  const typedOK = !state?.typed || [state.typed.text, ...(state.typed.accept ?? [])].some((x) => norm(x) !== '' && norm(typedValue) === norm(x));
  const titleId = useId();
  const descId = useId();
  // Tab stays in the dialog: the page behind it is covered.
  const keepFocus = (e: KeyboardEvent<HTMLDivElement>) => {
    if (e.key !== 'Tab') return;
    const all = [...e.currentTarget.querySelectorAll<HTMLElement>('button:not(:disabled), input:not(:disabled), a[href]')];
    const edge = e.shiftKey ? all[0] : all[all.length - 1];
    if (document.activeElement !== edge) return;
    e.preventDefault();
    (e.shiftKey ? all[all.length - 1] : all[0])?.focus();
  };
  const close = (v: boolean) => { state?.resolve(v); setState(null); };

  useEffect(() => {
    if (!state) return;
    const back = document.activeElement as HTMLElement | null;
    // Danger: Enter must not delete by accident – start on Cancel.
    (state.typed ? typedInput : state.danger ? cancelBtn : confirmBtn).current?.focus();
    // Capture phase: a Modal below listens for Escape on document too; only this dialog closes.
    const onKey = (e: globalThis.KeyboardEvent) => {
      if (e.key !== 'Escape') return;
      e.stopImmediatePropagation();
      e.stopPropagation();
      state.resolve(false);
      setState(null);
    };
    document.addEventListener('keydown', onKey, true);
    return () => { document.removeEventListener('keydown', onKey, true); back?.focus?.(); };
  }, [state]);

  return (
    <ConfirmContext.Provider value={confirm}>
      {children}
      {state && createPortal(
        <div className="fixed inset-0 z-50 flex items-center justify-center p-4">
          <div className="animate-fade absolute inset-0 bg-[var(--overlay)]" onClick={() => close(false)} />
          <div role="alertdialog" aria-modal="true" aria-labelledby={titleId} aria-describedby={state.description ? descId : undefined} onKeyDown={keepFocus} className="animate-pop relative w-full max-w-md rounded-lg border border-border bg-surface p-5 shadow-pop">
            <div className="flex gap-3">
              {state.danger && (
                <div className="flex size-9 shrink-0 items-center justify-center rounded-full bg-danger-soft text-danger">
                  <AlertTriangle className="size-4.5" />
                </div>
              )}
              <div className="min-w-0">
                <h2 id={titleId} className="text-base font-semibold text-text">{state.title}</h2>
                {state.description && <p id={descId} className="mt-1 text-sm text-text-2">{state.description}</p>}
              </div>
            </div>
            {state.typed && (
              <label className="mt-4 block">
                <span className="text-sm text-text-2">{state.typed.label}</span>
                <input ref={typedInput} value={typedValue} onChange={(e) => setTypedValue(e.target.value)} autoComplete="off" spellCheck={false}
                  onKeyDown={(e) => { if (e.key === 'Enter' && typedOK) close(true); }}
                  placeholder={state.typed.text}
                  className="mt-1.5 h-9 w-full rounded-md border border-border-strong bg-surface px-3 font-mono text-sm text-text outline-none focus:border-primary" />
              </label>
            )}
            <div className="mt-5 flex justify-end gap-2">
              <Button ref={cancelBtn} onClick={() => close(false)}>{state.cancelLabel}</Button>
              <Button ref={confirmBtn} variant={state.danger ? 'danger' : 'primary'} disabled={!typedOK} onClick={() => close(true)}>{state.confirmLabel}</Button>
            </div>
          </div>
        </div>,
        document.body,
      )}
    </ConfirmContext.Provider>
  );
}

export function useConfirm() {
  const ctx = useContext(ConfirmContext);
  if (!ctx) throw new Error('useConfirm outside ConfirmProvider');
  return ctx;
}
