import { useEffect, useMemo, useRef, useState } from 'react';
import { SlidersHorizontal } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { parseStrings, readPref, removePref, writePref } from '../../lib/browserPref';
import { Button } from './Button';
import { Checkbox } from './Choice';
import type { Column } from './DataTable';

/** The columns hidden in a list, remembered in this browser under `key`; `defaults` are hidden until something is chosen. */
export function useHiddenColumns(key: string, defaults: readonly string[] = []) {
  const [saved, setSaved] = useState<string[] | null>(() => parseStrings(readPref(key)));
  const hidden = useMemo(() => new Set(saved ?? defaults), [saved, defaults]);
  return {
    hidden,
    toggle: (col: string) => {
      const n = hidden.has(col) ? [...hidden].filter((c) => c !== col) : [...hidden, col];
      writePref(key, JSON.stringify(n));
      setSaved(n);
    },
    reset: () => { removePref(key); setSaved(null); },
  };
}

const BREAKPOINT = { sm: 640, md: 768, lg: 1024, xl: 1280, '2xl': 1536 };

/** "Columns" of a list's Toolbar: a checkbox per column. The title column and the actions always
 *  show; a column this window is too narrow for is not offered. */
export function ColumnsMenu<T>({ columns, state }: { columns: Column<T>[]; state: ReturnType<typeof useHiddenColumns> }) {
  const { t } = useI18n();
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => { if (!box.current?.contains(e.target as Node)) setOpen(false); };
    const onKey = (e: KeyboardEvent) => { if (e.key === 'Escape') { setOpen(false); box.current?.querySelector('button')?.focus(); } };
    document.addEventListener('mousedown', onDown);
    document.addEventListener('keydown', onKey);
    return () => { document.removeEventListener('mousedown', onDown); document.removeEventListener('keydown', onKey); };
  }, [open]);
  const choices = columns.filter((c) => c.key !== 'actions' && c.mobile !== 'title' && (!c.hideBelow || window.innerWidth >= BREAKPOINT[c.hideBelow]));
  const n = choices.filter((c) => state.hidden.has(c.key)).length;
  return (
    <div ref={box} className="relative">
      <Button icon={<SlidersHorizontal />} aria-expanded={open} aria-haspopup="true" onClick={() => setOpen((o) => !o)} title={t('admin.columns')}>
        <span className="hidden md:inline">{t('admin.columns')}</span>{n > 0 && <span className="tabular text-xs text-muted">−{n}</span>}
      </Button>
      {open && (
        <div role="group" aria-label={t('admin.columns')} className="animate-pop absolute left-0 z-30 mt-1 w-52 rounded-lg border border-border bg-surface p-2 shadow-pop sm:right-0 sm:left-auto">
          <div className="space-y-1.5 px-1 py-1">
            {choices.map((c) => <Checkbox key={c.key} checked={!state.hidden.has(c.key)} onChange={() => state.toggle(c.key)} label={<span className="text-[13px]">{c.title ?? c.header}</span>} />)}
          </div>
          <div className="mt-1 border-t border-border pt-1">
            <button type="button" onClick={state.reset} className="w-full rounded-md px-2 py-1 text-left text-[13px] text-text-2 hover:bg-surface-3">{t('admin.columns_reset')}</button>
          </div>
        </div>
      )}
    </div>
  );
}
