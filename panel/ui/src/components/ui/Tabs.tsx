import { useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { ChevronDown } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Menu } from './Menu';
import { cn } from './cn';

export interface TabItem<T extends string> {
  value: T;
  label: ReactNode;
  icon?: ReactNode;
  /** Small counter next to the label. */
  count?: number;
  /** Red dot, e.g. a validation error inside the tab. */
  alert?: boolean;
}

const GAP = 4; // gap-1 between tabs

const tabClass = (on: boolean) => cn(
  '-mb-px flex shrink-0 items-center gap-2 border-b-2 px-3 py-2.5 text-sm font-medium whitespace-nowrap transition-colors [&_svg]:size-4',
  on ? 'border-primary text-primary' : 'border-transparent text-text-2 hover:border-border-strong hover:text-text',
);

function TabContent<T extends string>({ it, on }: { it: TabItem<T>; on: boolean }) {
  return (
    <>
      {it.icon}
      {it.label}
      {it.count !== undefined && (
        <span className={cn('tabular rounded-full px-1.5 text-xs', on ? 'bg-primary-soft' : 'bg-surface-3 text-muted')}>{it.count}</span>
      )}
      {it.alert && <span className="size-1.5 rounded-full bg-danger" />}
    </>
  );
}

/**
 * Underlined page tabs (Cloudflare style). Controlled; the caller renders the panel.
 * Always one row: tabs that do not fit move into a "More" menu, and the active
 * tab is always shown in the row.
 */
export function Tabs<T extends string>({ value, onChange, items, className }: {
  value: T; onChange: (v: T) => void; items: TabItem<T>[]; className?: string;
}) {
  const { t } = useI18n();
  const box = useRef<HTMLDivElement>(null);
  const ruler = useRef<HTMLDivElement>(null);
  // Measured widths: every tab, the More button and the room in the row (null until measured).
  const [m, setM] = useState<{ widths: number[]; more: number; avail: number } | null>(null);

  // Measure every tab once in an invisible row, then keep as many as fit.
  useLayoutEffect(() => {
    const el = box.current, r = ruler.current;
    if (!el || !r) return;
    const measure = () => {
      const kids = Array.from(r.children) as HTMLElement[];
      const more = kids.pop()?.offsetWidth ?? 0;
      setM({ widths: kids.map((k) => k.offsetWidth), more, avail: el.clientWidth });
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    ro.observe(r);
    return () => ro.disconnect();
  }, [items]);

  // As many tabs as fit; the active tab always stays in the row, its own width counted.
  let shown = items;
  if (m && m.widths.reduce((a, w) => a + w + GAP, -GAP) > m.avail) {
    const ai = items.findIndex((it) => it.value === value);
    let used = m.more + (ai >= 0 ? m.widths[ai] + GAP : 0);
    shown = [];
    items.forEach((it, i) => {
      if (i === ai) { shown.push(it); return; }
      if (used + m.widths[i] + GAP <= m.avail) { used += m.widths[i] + GAP; shown.push(it); } else used = Infinity; // keep the order: stop at the first that does not fit
    });
  }
  const hidden = items.filter((it) => !shown.includes(it));

  return (
    <div ref={box} className={cn('relative', className)}>
      {/* Invisible copy of all tabs (and the More button) for measuring – clipped, so it never
          widens the page on a phone. */}
      <div aria-hidden className="pointer-events-none invisible fixed top-0 left-0 h-0 w-0 overflow-hidden">
        <div ref={ruler} className="flex w-max gap-1 whitespace-nowrap">
          {items.map((it) => <span key={it.value} className={tabClass(false)}><TabContent it={it} on={false} /></span>)}
          <span className={tabClass(false)}>{t('ui.more')}<ChevronDown /></span>
        </div>
      </div>
      <div role="tablist" className="flex gap-1 border-b border-border">
        {shown.map((it) => {
          const on = it.value === value;
          return (
            <button key={it.value} type="button" role="tab" aria-selected={on} onClick={() => onChange(it.value)} className={tabClass(on)}>
              <TabContent it={it} on={on} />
            </button>
          );
        })}
        {hidden.length > 0 && (
          <Menu align="end" label={t('ui.more')} items={hidden.map((it) => ({
            label: <span className="flex items-center gap-2">{it.label}{it.count !== undefined && <span className="tabular rounded-full bg-surface-3 px-1.5 text-xs text-muted">{it.count}</span>}{it.alert && <span className="size-1.5 rounded-full bg-danger" />}</span>,
            icon: it.icon,
            onSelect: () => onChange(it.value),
          }))} trigger={(p) => (
            <button type="button" {...p} className={cn(tabClass(false), 'ml-auto')}>
              {t('ui.more')}
              {hidden.some((it) => it.alert) && <span className="size-1.5 rounded-full bg-danger" />}
              <ChevronDown />
            </button>
          )} />
        )}
      </div>
    </div>
  );
}
