import { useEffect, useId, useRef, useState, type ReactNode } from 'react';
import { LoaderCircle, Search, X } from 'lucide-react';
import { escapeList } from '../../lib/keys';
import { cn } from './cn';

export interface ComboBoxProps<T> {
  /** The chosen item (null = none). */
  value: T | null;
  onChange: (item: T | null) => void;
  /** Finds items for the typed text; the signal aborts when the text changes (stale answers are dropped anyway). */
  search: (q: string, signal: AbortSignal) => Promise<T[]>;
  getKey: (item: T) => string | number;
  getLabel: (item: T) => string;
  /** One row in the list (default: the label). */
  renderOption?: (item: T) => ReactNode;
  /** The chosen item (default: renderOption, else the label). */
  renderValue?: (item: T) => ReactNode;
  /** Characters needed before searching (default 2). */
  minChars?: number;
  /** Wait after the last key press (ms, default 200). */
  debounceMs?: number;
  /** Rows shown at most (default 30). */
  limit?: number;
  /** id of the text field (pass Field's id so its label points here). */
  id?: string;
  placeholder?: string;
  /** Shown while fewer than minChars characters are typed (e.g. "Type 2 letters"). */
  minCharsLabel?: string;
  emptyLabel?: string;
  loadingLabel?: string;
  /** Shown when the search failed. */
  errorLabel?: string;
  clearLabel?: string;
  disabled?: boolean;
  invalid?: boolean;
}

/**
 * Single choice from a server-side search (type-ahead): once `minChars` are
 * typed the matches show below and narrow as you type. The choice is shown
 * as a value with a clear button.
 * Keyboard: ↑/↓ move, Enter picks, Esc closes.
 */
export function ComboBox<T>({ value, onChange, search, getKey, getLabel, renderOption, renderValue, minChars = 2, debounceMs = 200, limit = 30,
  id, placeholder, minCharsLabel, emptyLabel, loadingLabel, errorLabel, clearLabel, disabled, invalid }: ComboBoxProps<T>) {
  const [q, setQ] = useState('');
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const [items, setItems] = useState<T[]>([]);
  const [loading, setLoading] = useState(false);
  const [failed, setFailed] = useState(false);
  const root = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const clear = useRef<HTMLButtonElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const autoId = useId();
  const inputId = id ?? autoId;
  const listId = `${inputId}-list`;
  const searchRef = useRef(search);
  searchRef.current = search;

  const term = q.trim();
  const ready = term.length >= minChars;

  // Debounced search; a newer text aborts the older request and its answer is ignored.
  useEffect(() => {
    if (!ready) { setItems([]); setLoading(false); setFailed(false); return; }
    const ctrl = new AbortController();
    setLoading(true);
    const timer = setTimeout(() => {
      searchRef.current(term, ctrl.signal).then(
        (r) => { if (!ctrl.signal.aborted) { setItems(r.slice(0, limit)); setFailed(false); setLoading(false); } },
        () => { if (!ctrl.signal.aborted) { setItems([]); setFailed(true); setLoading(false); } },
      );
    }, debounceMs);
    return () => { clearTimeout(timer); ctrl.abort(); };
  }, [term, ready, debounceMs, limit]);

  useEffect(() => setActive(0), [items]);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(false); };
    document.addEventListener('mousedown', close);
    return () => document.removeEventListener('mousedown', close);
  }, [open]);
  useEffect(() => {
    list.current?.querySelector<HTMLElement>(`[data-idx="${active}"]`)?.scrollIntoView({ block: 'nearest' });
  }, [active]);

  const pick = (item: T) => {
    onChange(item);
    setQ('');
    setOpen(false);
    requestAnimationFrame(() => clear.current?.focus());
  };
  const reset = () => {
    onChange(null);
    requestAnimationFrame(() => input.current?.focus());
  };

  const showList = open && !disabled && term.length > 0 && (ready || !!minCharsLabel);
  const onKey = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); setOpen(true); setActive((a) => Math.min(items.length - 1, a + 1)); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => Math.max(0, a - 1)); }
    else if (e.key === 'Enter') { if (showList && ready && items[active]) { e.preventDefault(); pick(items[active]); } }
    else if (e.key === 'Escape') escapeList(e, showList, () => setOpen(false));
  };

  if (value != null) {
    return (
      <div className={cn('flex min-h-9 w-full items-center gap-2 rounded-md border border-border-strong bg-surface py-1 pr-1 pl-2.5 text-sm text-text',
        disabled && 'bg-surface-2 text-muted')}>
        <div className="min-w-0 flex-1 truncate" id={inputId}>{renderValue ? renderValue(value) : renderOption ? renderOption(value) : getLabel(value)}</div>
        {!disabled && (
          <button ref={clear} type="button" onClick={reset} aria-label={`${clearLabel ?? 'Clear'}: ${getLabel(value)}`} title={clearLabel}
            className="flex size-7 shrink-0 items-center justify-center rounded text-muted hover:bg-surface-3 hover:text-text focus-visible:ring-3 focus-visible:ring-[var(--ring)] focus-visible:outline-none">
            <X className="size-4" />
          </button>
        )}
      </div>
    );
  }

  const activeId = showList && ready && items[active] ? `${listId}-${active}` : undefined;
  return (
    <div ref={root} className="relative">
      <div className="relative">
        <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
        <input ref={input} id={inputId} value={q} disabled={disabled} placeholder={placeholder} autoComplete="off" spellCheck={false}
          onChange={(e) => { setQ(e.target.value); setOpen(true); }} onFocus={() => setOpen(true)} onKeyDown={onKey}
          role="combobox" aria-expanded={showList} aria-controls={listId} aria-autocomplete="list" aria-activedescendant={activeId}
          aria-invalid={invalid || undefined} aria-busy={loading || undefined}
          className={cn('h-9 w-full rounded-md border border-border-strong bg-surface pr-9 pl-9 text-sm text-text placeholder:text-muted',
            'transition-shadow focus:border-primary focus:ring-3 focus:ring-[var(--ring)] focus:outline-none',
            'disabled:cursor-not-allowed disabled:bg-surface-2 disabled:text-muted aria-[invalid=true]:border-danger')} />
        {loading && ready && <LoaderCircle className="absolute top-1/2 right-3 size-4 -translate-y-1/2 animate-spin text-muted" aria-hidden />}
      </div>

      {showList && (
        <div ref={list} id={listId} role="listbox" aria-label={placeholder}
          className="animate-pop absolute inset-x-0 top-full z-40 mt-1 max-h-72 overflow-y-auto rounded-lg border border-border bg-surface p-1 shadow-pop">
          {!ready ? (
            <div className="px-3 py-2 text-sm text-muted">{minCharsLabel}</div>
          ) : items.length === 0 ? (
            <div className="px-3 py-2 text-sm text-muted" role="status">
              {loading ? (loadingLabel ?? '…') : failed ? (errorLabel ?? '—') : (emptyLabel ?? '—')}
            </div>
          ) : items.map((o, i) => (
            <div key={getKey(o)} id={`${listId}-${i}`} role="option" aria-selected={i === active} data-idx={i}
              onMouseDown={(e) => e.preventDefault()} onClick={() => pick(o)} onMouseEnter={() => setActive(i)}
              className={cn('flex min-w-0 cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-sm text-text', i === active && 'bg-surface-3',
                loading && 'opacity-60')}>
              {renderOption ? renderOption(o) : <span className="truncate">{getLabel(o)}</span>}
            </div>
          ))}
        </div>
      )}
    </div>
  );
}
