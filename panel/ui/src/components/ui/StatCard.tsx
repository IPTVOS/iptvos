import type { ReactNode } from 'react';
import { Link } from 'react-router';
import { cn } from './cn';
import { Skeleton } from './Skeleton';
import { accentClass, usePageMeta, type Accent } from './Accent';

/** KPI tile: label, big value, optional sub-line, icon and link. */
export function StatCard({ label, value, sub, icon, accent, to, loading, children, size = 'md', wrap }: {
  label: ReactNode;
  value: ReactNode;
  sub?: ReactNode;
  icon?: ReactNode;
  accent?: Accent;
  to?: string;
  loading?: boolean;
  children?: ReactNode;
  /** md: the dashboard tile; sm: a smaller tile inside a card; xs: one line of text as the value */
  size?: 'md' | 'sm' | 'xs';
  /** the sub-line is a sentence: it wraps instead of being cut off (in the staff panel two lines at most from 1280 px, where a row of many tiles stays low, the sentence whole on hover); the label wraps too */
  wrap?: boolean;
}) {
  const page = usePageMeta();
  const small = size !== 'md';
  // the staff panel (PageMeta.compact): the dashboard tile is lower, so a page's list starts in the first screen
  const tight = size === 'md' && !!page.compact;
  const body = (
    <>
      <div className="flex items-center gap-2">
        <span title={tight && typeof label === 'string' ? label : undefined} className={cn('min-w-0 flex-1 font-semibold tracking-wide text-muted uppercase', tight && wrap ? 'leading-4' : 'truncate', small ? 'text-[10px]' : 'text-[11px]')}>{label}</span>
        {icon && <span className={cn('flex shrink-0 items-center justify-center text-muted/70 [&_svg]:size-4', accentClass[accent ?? page.accent].text)}>{icon}</span>}
      </div>
      {loading ? (
        <Skeleton className={cn('w-20', tight ? 'mt-1 h-6' : 'mt-2 h-7')} />
      ) : (
        <div className={cn('tabular font-semibold text-text', tight ? 'mt-0.5 truncate text-xl leading-7 tracking-tight' : size === 'md' ? 'mt-1.5 text-2xl leading-8 tracking-tight' : size === 'sm' ? 'truncate text-lg' : 'text-[13px] leading-6')}>{value}</div>
      )}
      {sub && <div title={tight && typeof sub === 'string' ? sub : undefined} className={cn('text-muted', !wrap ? 'truncate' : tight && 'xl:line-clamp-2', tight ? 'text-[11px] leading-4' : small ? 'text-[11px]' : 'mt-0.5 text-xs')}>{sub}</div>}
      {children}
    </>
  );
  const cls = small ? 'block rounded-md border border-border bg-surface-2 px-3 py-2' : cn('block rounded-lg border border-border bg-surface shadow-[var(--card-shadow,0_0_#0000)]', tight ? 'min-w-0 px-3.5 py-2' : 'px-4 py-3');
  return to ? (
    <Link to={to} className={cn(cls, 'transition-colors hover:border-border-strong hover:bg-surface-2')}>{body}</Link>
  ) : (
    <div className={cls}>{body}</div>
  );
}
