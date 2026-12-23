import { createContext, useCallback, useContext, useEffect, useState, type ReactNode } from 'react';
import { createPortal } from 'react-dom';
import { useI18n } from '../../lib/i18n';
import { CircleAlert, CircleCheck, X } from 'lucide-react';
import { cn } from './cn';

type ToastKind = 'success' | 'error';
/** A button in the toast (e.g. "Undo"); clicking it runs onClick and closes the toast. */
export interface ToastAction { label: string; onClick: () => void }
interface ToastItem { id: number; kind: ToastKind; message: string; action?: ToastAction }

const ToastContext = createContext<((message: string, kind?: ToastKind, action?: ToastAction) => void) | null>(null);
let nextId = 1;
/** How long an error or a toast with an action stays (ms). */
export const TOAST_LONG_MS = 6000;

export function ToastProvider({ children }: { children: ReactNode }) {
  const { t } = useI18n();
  const [items, setItems] = useState<ToastItem[]>([]);
  // the toast area comes after the first render (pages rendered on the server stay identical)
  const [mounted, setMounted] = useState(false);
  useEffect(() => setMounted(true), []);
  const dismiss = (id: number) => setItems((xs) => xs.filter((x) => x.id !== id));

  const toast = useCallback((message: string, kind: ToastKind = 'success', action?: ToastAction) => {
    const id = nextId++;
    setItems((xs) => [...xs.slice(-3), { id, kind, message, action }]);
    setTimeout(() => dismiss(id), kind === 'error' || action ? TOAST_LONG_MS : 3000);
  }, []);

  return (
    <ToastContext.Provider value={toast}>
      {children}
      {mounted && createPortal(
        <div aria-live="polite" className="pointer-events-none fixed right-4 bottom-[calc(var(--bb-h,0px)+1rem)] z-[60] flex w-[min(380px,calc(100vw-2rem))] flex-col gap-2">
          {items.map((x) => (
            <div key={x.id} className="animate-pop pointer-events-auto flex items-start gap-3 rounded-lg border border-border bg-surface px-4 py-3 shadow-pop">
              {x.kind === 'success'
                ? <CircleCheck className="mt-0.5 size-4 shrink-0 text-success" />
                : <CircleAlert className="mt-0.5 size-4 shrink-0 text-danger" />}
              <p className={cn('min-w-0 flex-1 text-sm', x.kind === 'error' ? 'text-danger' : 'text-text')}>{x.message}</p>
              {x.action && (
                <button type="button" onClick={() => { x.action!.onClick(); dismiss(x.id); }}
                  className="-my-0.5 shrink-0 rounded px-1.5 py-0.5 text-sm font-semibold text-primary hover:bg-primary-soft">{x.action.label}</button>
              )}
              <button type="button" onClick={() => dismiss(x.id)} className="text-muted hover:text-text" aria-label={t('ui.dismiss')}>
                <X className="size-4" />
              </button>
            </div>
          ))}
        </div>,
        document.body,
      )}
    </ToastContext.Provider>
  );
}

export function useToast() {
  const ctx = useContext(ToastContext);
  if (!ctx) throw new Error('useToast outside ToastProvider');
  return ctx;
}
