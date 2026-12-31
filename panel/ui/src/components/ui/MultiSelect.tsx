import { useEffect, useId, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from 'react';
import { Check, ChevronDown, Lock, Star, X } from 'lucide-react';
import { escapeList } from '../../lib/keys';
import { cn } from './cn';

export interface MultiOption {
  id: number;
  label: string;
  /** Group heading in the dropdown (e.g. the "DE" of "DE | SPORT"). */
  group?: string;
  hint?: ReactNode;
  /** Shown as a fixed chip that cannot be removed (e.g. inherited). */
  locked?: boolean;
  lockedHint?: string;
}

/**
 * Compact multi-select: chosen items are chips, more are added by typing.
 * Scales to hundreds of options without long checkbox lists.
 * Keyboard: ↑/↓ move, Enter toggles, Backspace removes the last chip, Esc closes.
 * With `primary`, the first chip is marked and any chip can be made primary.
 * Closed, the field is one line, as high as every other field (#149): the chips that fit, then "+N" for
 * the rest; open (clicked or focused) it shows every chip.
 */
export function MultiSelect({ options, value, onChange, placeholder, emptyLabel, primaryLabel, makePrimaryLabel, removeLabel, disabled, primary }: {
  options: MultiOption[];
  value: number[];
  onChange: (ids: number[]) => void;
  placeholder?: string;
  emptyLabel?: string;
  primaryLabel?: string;
  makePrimaryLabel?: string;
  removeLabel?: string;
  disabled?: boolean;
  primary?: boolean;
}) {
  const [q, setQ] = useState('');
  const [open, setOpen] = useState(false);
  const [active, setActive] = useState(0);
  const root = useRef<HTMLDivElement>(null);
  const input = useRef<HTMLInputElement>(null);
  const list = useRef<HTMLDivElement>(null);
  const listId = useId();

  const byId = useMemo(() => new Map(options.map((o) => [o.id, o])), [options]);
  const locked = options.filter((o) => o.locked && !value.includes(o.id));
  const chosen = value.map((id) => byId.get(id)).filter((o): o is MultiOption => !!o);

  const filtered = useMemo(() => {
    const n = q.trim().toLowerCase();
    const hits = options.filter((o) => !o.locked && (!n || o.label.toLowerCase().includes(n) || (o.group ?? '').toLowerCase() === n));
    return hits.slice(0, 200);
  }, [options, q]);

  useEffect(() => setActive(0), [q, open]);
  useEffect(() => {
    if (!open) return;
    const close = (e: MouseEvent) => { if (!root.current?.contains(e.target as Node)) setOpen(false); };
    document.addEventListener('mousedown', close);
    return () => document.removeEventListener('mousedown', close);
  }, [open]);
  useEffect(() => {
    list.current?.querySelector<HTMLElement>(`[data-idx="${active}"]`)?.scrollIntoView({ block: 'nearest' });
  }, [active]);

  const toggle = (id: number) => {
    onChange(value.includes(id) ? value.filter((x) => x !== id) : [...value, id]);
    setQ('');
    input.current?.focus();
  };
  const makePrimary = (id: number) => onChange([id, ...value.filter((x) => x !== id)]);

  const onKey = (e: React.KeyboardEvent<HTMLInputElement>) => {
    if (e.key === 'ArrowDown') { e.preventDefault(); setOpen(true); setActive((a) => Math.min(filtered.length - 1, a + 1)); }
    else if (e.key === 'ArrowUp') { e.preventDefault(); setActive((a) => Math.max(0, a - 1)); }
    else if (e.key === 'Enter') { e.preventDefault(); if (open && filtered[active]) toggle(filtered[active].id); }
    else if (e.key === 'Escape') escapeList(e, open, () => setOpen(false));
    else if (e.key === 'Backspace' && !q && value.length) { onChange(value.slice(0, -1)); }
  };

  // Closed: the chips that do not fit in the one line are hidden behind "+N" (measured, so a long name counts too).
  const box = useRef<HTMLDivElement>(null);
  const [fit, setFit] = useState<number | null>(null);
  const total = locked.length + chosen.length;
  useLayoutEffect(() => {
    const el = box.current;
    if (!el || open) { setFit(null); return; }
    const measure = () => {
      const chips = Array.from(el.querySelectorAll<HTMLElement>('[data-chip]'));
      const room = el.clientWidth - 72; // the "+N" and the chevron
      const all = chips.every((c) => c.offsetLeft + c.offsetWidth <= el.clientWidth - 32);
      const n = all ? chips.length : chips.findIndex((c) => c.offsetLeft + c.offsetWidth > room);
      setFit(n < 0 ? chips.length : Math.max(1, n));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, [open, total, value, options]);
  const hiddenFrom = !open && fit !== null && fit < total ? fit : null;
  const chipLabels = [...locked.map((o) => o.label), ...chosen.map((o) => o.label)];

  // Group headings for the visible options (in their given order).
  let lastGroup: string | undefined;

  return (
    <div ref={root} className="relative">
      <div
        ref={box}
        onClick={() => { if (!disabled) { setOpen(true); input.current?.focus(); } }}
        className={cn(
          'relative flex w-full items-center gap-1.5 rounded-md border border-border-strong bg-surface py-1 pr-8 pl-2 transition-shadow',
          open ? 'min-h-9 flex-wrap border-primary ring-3 ring-[var(--ring)]' : 'h-9 flex-nowrap overflow-hidden',
          disabled ? 'cursor-not-allowed bg-surface-2' : 'cursor-text',
        )}
      >
        {locked.map((o, i) => (
          <span key={`l${o.id}`} data-chip title={o.lockedHint} className={cn('inline-flex max-w-full shrink-0 items-center gap-1 rounded-md border border-border bg-surface-2 px-2 py-0.5 text-[13px] text-text-2',
            hiddenFrom !== null && i >= hiddenFrom && 'invisible')}>
            <Lock className="size-3 shrink-0 text-muted" /><span className="truncate">{o.label}</span>
          </span>
        ))}
        {chosen.map((o, i) => {
          const isPrimary = primary && i === 0;
          return (
            <span key={o.id} data-chip className={cn('group inline-flex max-w-full shrink-0 items-center gap-1 rounded-md px-2 py-0.5 text-[13px]',
              isPrimary ? 'bg-primary text-primary-fg' : 'bg-primary-soft text-primary',
              hiddenFrom !== null && locked.length + i >= hiddenFrom && 'invisible')}>
              {primary && !disabled && (
                <button type="button" title={isPrimary ? primaryLabel : makePrimaryLabel} aria-label={isPrimary ? primaryLabel : makePrimaryLabel}
                  onClick={(e) => { e.stopPropagation(); makePrimary(o.id); }} className={cn('shrink-0', !isPrimary && 'opacity-50 hover:opacity-100')}>
                  <Star className={cn('size-3', isPrimary && 'fill-current')} />
                </button>
              )}
              <span className="truncate">{o.label}</span>
              {!disabled && (
                <button type="button" aria-label={`${removeLabel ?? 'Remove'} ${o.label}`} onClick={(e) => { e.stopPropagation(); toggle(o.id); }}
                  className="shrink-0 rounded opacity-70 hover:opacity-100"><X className="size-3.5" /></button>
              )}
            </span>
          );
        })}
        {!disabled && (
          <input ref={input} value={q} onChange={(e) => { setQ(e.target.value); setOpen(true); }} onFocus={() => setOpen(true)} onKeyDown={onKey}
            role="combobox" aria-expanded={open} aria-controls={listId} aria-autocomplete="list"
            placeholder={chosen.length + locked.length ? '' : placeholder}
            className="h-6 min-w-32 flex-1 bg-transparent text-sm text-text outline-none placeholder:text-muted" />
        )}
        {hiddenFrom !== null && (
          <span title={chipLabels.slice(hiddenFrom).join(', ')} aria-label={chipLabels.slice(hiddenFrom).join(', ')}
            className="tabular absolute top-1/2 right-8 -translate-y-1/2 rounded-md bg-surface-3 px-1.5 py-0.5 text-[13px] font-medium text-text-2">
            +{total - hiddenFrom}
          </span>
        )}
        {!disabled && <ChevronDown className="pointer-events-none absolute top-1/2 right-2.5 size-4 -translate-y-1/2 text-muted" />}
      </div>

      {open && !disabled && (
        <div ref={list} id={listId} role="listbox" aria-multiselectable
          className="animate-pop absolute inset-x-0 top-full z-40 mt-1 max-h-72 overflow-y-auto rounded-lg border border-border bg-surface p-1 shadow-pop">
          {filtered.length === 0 && <div className="px-3 py-2 text-sm text-muted">{emptyLabel ?? '—'}</div>}
          {filtered.map((o, i) => {
            const heading = o.group && o.group !== lastGroup ? o.group : null;
            lastGroup = o.group;
            const sel = value.includes(o.id);
            return (
              <div key={o.id}>
                {heading && <div className="px-2.5 pt-2 pb-1 text-[11px] font-semibold tracking-wide text-muted uppercase">{heading}</div>}
                <div role="option" aria-selected={sel} data-idx={i}
                  onMouseDown={(e) => e.preventDefault()} onClick={() => toggle(o.id)} onMouseEnter={() => setActive(i)}
                  className={cn('flex cursor-pointer items-center gap-2 rounded-md px-2.5 py-1.5 text-sm', i === active && 'bg-surface-3')}>
                  <span className={cn('flex size-4 shrink-0 items-center justify-center rounded-[4px] border',
                    sel ? 'border-primary bg-primary text-primary-fg' : 'border-border-strong')}>
                    {sel && <Check className="size-3" strokeWidth={3} />}
                  </span>
                  <span className="flex-1 truncate">{o.label}</span>
                  {o.hint && <span className="shrink-0 text-xs text-muted">{o.hint}</span>}
                </div>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}
