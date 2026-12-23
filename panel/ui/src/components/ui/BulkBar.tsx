import type { ReactNode } from 'react';
import { X } from 'lucide-react';
import { cn } from './cn';

/**
 * Floating action bar for the selected rows of a table: count, actions,
 * clear. Sits at the bottom of the viewport while something is selected.
 */
export function BulkBar({ count, label, clearLabel, onClear, children, className }: {
  count: number; label: ReactNode; clearLabel: string; onClear: () => void; children: ReactNode; className?: string;
}) {
  if (count === 0) return null;
  return (
    <div className={cn('pointer-events-none fixed inset-x-0 bottom-[calc(var(--bb-h,0px)+1rem)] z-30 flex justify-center pr-4 pl-[calc(var(--sb-w,0px)+1rem)]', className)}>
      <div role="toolbar" aria-label={typeof label === 'string' ? label : undefined}
        className="animate-fade pointer-events-auto flex max-w-full flex-wrap items-center gap-1.5 rounded-xl border border-border bg-surface px-3 py-2 shadow-pop">
        <span className="px-1 text-[13px] font-semibold text-text tabular">{label}</span>
        <span className="mx-1 h-5 w-px bg-border" />
        {children}
        <button type="button" onClick={onClear} aria-label={clearLabel} title={clearLabel}
          className="ml-1 flex size-7 items-center justify-center rounded-md text-muted hover:bg-surface-2 hover:text-text"><X className="size-4" /></button>
      </div>
    </div>
  );
}
