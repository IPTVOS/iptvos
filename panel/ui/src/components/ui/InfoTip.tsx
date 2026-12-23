import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { Info } from 'lucide-react';
import { cn } from './cn';

/**
 * A small (i) next to a setting: hover, focus or click shows what it does,
 * what it brings and the recommendation. Escape or a click elsewhere closes it.
 * `wideOnPhone` (the staff panel's page header): below 640 px the text spans the screen,
 * 16 px from each edge, right under the (i) – wherever the (i) stands; a scroll closes it.
 */
export function InfoTip({ title, children, label, align = 'start', className, wideOnPhone }: {
  title?: ReactNode; children: ReactNode; label: string; align?: 'start' | 'end'; className?: string; wideOnPhone?: boolean;
}) {
  const [open, setOpen] = useState(false);
  const [pinned, setPinned] = useState(false);
  const [top, setTop] = useState<number | null>(null);
  const box = useRef<HTMLSpanElement>(null);
  const id = useId();
  useEffect(() => {
    if (!open) return;
    const close = () => { setOpen(false); setPinned(false); };
    const away = (e: MouseEvent) => { if (box.current && !box.current.contains(e.target as Node)) close(); };
    const esc = (e: KeyboardEvent) => { if (e.key === 'Escape') close(); };
    document.addEventListener('mousedown', away);
    document.addEventListener('keydown', esc);
    if (top !== null) window.addEventListener('scroll', close, { passive: true });
    return () => { document.removeEventListener('mousedown', away); document.removeEventListener('keydown', esc); window.removeEventListener('scroll', close); };
  }, [open, top]);
  // a phone: the panel's place on the screen, under the (i)
  useLayoutEffect(() => {
    if (!open || !wideOnPhone || !window.matchMedia('(max-width: 639.98px)').matches) { setTop(null); return; }
    setTop((box.current?.getBoundingClientRect().bottom ?? 0) + 6);
  }, [open, wideOnPhone]);
  return (
    <span ref={box} className={cn('relative inline-flex align-middle', className)}
      onMouseEnter={() => setOpen(true)} onMouseLeave={() => { if (!pinned) setOpen(false); }}>
      <button type="button" aria-label={label} aria-expanded={open} aria-describedby={open ? id : undefined}
        onClick={() => { setPinned(!pinned); setOpen(!pinned); }} onFocus={() => setOpen(true)} onBlur={() => { if (!pinned) setOpen(false); }}
        className="flex size-5 items-center justify-center rounded-full text-muted transition-colors hover:bg-surface-3 hover:text-primary focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none">
        <Info className="size-4" />
      </button>
      {open && (
        <span role="tooltip" id={id} style={top !== null ? { top } : undefined}
          className={cn('z-40 rounded-lg border border-border bg-surface p-3 text-left text-[13px] leading-relaxed font-normal text-text-2 shadow-xl',
            top !== null ? 'fixed inset-x-4' : cn('absolute top-full mt-1.5 w-80 max-w-[85vw]', align === 'end' ? 'right-0' : 'left-0'))}>
          {title && <span className="mb-1 block font-semibold text-text">{title}</span>}
          {children}
        </span>
      )}
    </span>
  );
}

/** A labelled part of an InfoTip: "What it does", "What it brings", "Recommended". */
export function TipPart({ label, children }: { label: string; children: ReactNode }) {
  return (
    <span className="mt-2 block first:mt-0">
      <span className="block text-[11px] font-semibold tracking-wide text-muted uppercase">{label}</span>
      <span className="block">{children}</span>
    </span>
  );
}
