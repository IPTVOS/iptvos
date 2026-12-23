import type { ReactNode } from 'react';
import { cn } from './cn';
import { Tabs } from './Tabs';

export interface SubNavItem<T extends string> { value: T; label: ReactNode; icon?: ReactNode; count?: number; alert?: boolean }
export interface SubNavGroup<T extends string> { label?: ReactNode; hint?: ReactNode; items: SubNavItem<T>[] }

/**
 * Second level navigation inside a page tab: a sticky list on the left on
 * wide screens (grouped, with icons and counters), tabs on small screens.
 * The chosen section is shown alone on the right.
 */
export function SubNav<T extends string>({ value, onChange, groups, children, label, heading }: {
  value: T; onChange: (v: T) => void; groups: SubNavGroup<T>[]; children: ReactNode; label: string;
  /** the chosen section's name (with its group) above it: where you are after scrolling or a search */
  heading?: boolean;
}) {
  const all = groups.flatMap((g) => g.items);
  const group = groups.find((g) => g.items.some((i) => i.value === value));
  const current = group?.items.find((i) => i.value === value);
  return (
    <div className="lg:grid lg:grid-cols-[230px_minmax(0,1fr)] lg:items-start lg:gap-6">
      <div className="mb-4 lg:hidden">
        <Tabs<T> value={value} onChange={onChange} items={all.map((i) => ({ value: i.value, label: i.label, icon: i.icon, count: i.count, alert: i.alert }))} />
      </div>
      <nav aria-label={label} className="sticky top-[calc(var(--th-h,3.5rem)+1.5rem)] -mx-1 hidden max-h-[calc(100vh-3rem-var(--th-h,3.5rem)-var(--bb-h,0px))] space-y-5 overflow-y-auto px-1 pb-4 lg:block">
        {groups.map((g, gi) => (
          <div key={gi}>
            {g.label && <div className="mb-1.5 px-3 text-[11px] font-semibold tracking-wider text-muted uppercase">{g.label}</div>}
            <ul className="space-y-0.5">
              {g.items.map((i) => {
                const on = i.value === value;
                return (
                  <li key={i.value}>
                    <button type="button" onClick={() => onChange(i.value)} aria-current={on ? 'page' : undefined}
                      className={cn('flex w-full items-center gap-2.5 rounded-md px-3 py-2 text-left text-sm font-medium transition-colors [&_svg]:size-4 [&_svg]:shrink-0',
                        on ? 'bg-primary-soft text-primary' : 'text-text-2 hover:bg-surface-2 hover:text-text')}>
                      <span className={on ? 'text-primary' : 'text-muted'}>{i.icon}</span>
                      <span className="min-w-0 flex-1 truncate">{i.label}</span>
                      {i.alert && <span className="size-2 rounded-full bg-danger" />}
                      {i.count !== undefined && i.count > 0 && (
                        <span className={cn('rounded-full px-1.5 text-xs tabular', on ? 'bg-primary text-primary-fg' : 'bg-surface-3 text-text-2')}>{i.count}</span>
                      )}
                    </button>
                  </li>
                );
              })}
            </ul>
            {g.hint && <p className="mt-1.5 px-3 text-xs text-muted">{g.hint}</p>}
          </div>
        ))}
      </nav>
      <div className="min-w-0">
        {heading && current && (
          <div className="mb-4 hidden items-center gap-2 lg:flex">
            <span className="text-muted [&_svg]:size-4">{current.icon}</span>
            {group?.label && <span className="text-sm text-muted">{group.label} /</span>}
            <h2 className="text-sm font-semibold text-text">{current.label}</h2>
          </div>
        )}
        {children}
      </div>
    </div>
  );
}
