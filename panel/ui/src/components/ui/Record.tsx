import { useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { Check, ChevronRight } from 'lucide-react';
import { cn } from './cn';
import { Skeleton } from './Skeleton';
import { Button } from './Button';
import { usePageMeta } from './Accent';
import { date as fmtDay } from '../../lib/format';

// The parts of a record's page beyond its header and cards (Detail.tsx) – first built for
// Customer 360, meant for every detail page (a panel, a VPS, an order, an invoice, a product):
//   <Breadcrumbs items={[{ label: 'Customers', to: '/admin/customers' }, { label: 'Customer 360' }, { label: name }]} />
//   <EntityHeader … facts={[…]} aside={<><ValueCard …/><ValueCard …/></>} />
//   <RecordColumns left={…} middle={<JourneyStepper …/>…} right={<NextActions …/>…} />

/** Where the page is: the list, the kind of page, the record. The last item is the page itself. */
export function Breadcrumbs({ items, className }: { items: { label: ReactNode; to?: string }[]; className?: string }) {
  return (
    <nav aria-label="Breadcrumb" className={className}>
      <ol className="flex flex-wrap items-center gap-x-1.5 gap-y-1 text-sm text-text-2">
        {items.map((it, i) => {
          const last = i === items.length - 1;
          return (
            <li key={i} className="flex min-w-0 items-center gap-1.5">
              {i > 0 && <ChevronRight className="size-3.5 shrink-0 text-muted" aria-hidden />}
              {it.to && !last ? <Link to={it.to} className="hover:text-text hover:underline">{it.label}</Link>
                : <span aria-current={last ? 'page' : undefined} className={cn('min-w-0 truncate', last && 'max-w-[60vw] font-medium text-text')}>{it.label}</span>}
            </li>
          );
        })}
      </ol>
    </nav>
  );
}

/**
 * The breadcrumbs of a record's page from the menu: section › sub-menu › the list (a link) ›
 * `here` (the kind of page, the record's name). Nothing where the shell gives no crumbs
 * (the customer area, the CMS) – such a page keeps its BackLink.
 */
export function PageCrumbs({ here, className }: { here: ReactNode | ReactNode[]; className?: string }) {
  const { crumbs } = usePageMeta();
  if (!crumbs?.length) return null;
  const more = (Array.isArray(here) ? here : [here]).filter((h) => h !== null && h !== undefined && h !== false && h !== '');
  return <Breadcrumbs className={className} items={[...crumbs, ...more.map((label) => ({ label }))]} />;
}

/**
 * A figure of the record beside its identity (the header's `aside`): what it is, the value,
 * a small mark next to it (a rank, a state) and up to two lines about it. A card says itself
 * when its request failed (`error`) and never shows a figure it does not have.
 */
export function ValueCard({ label, value, mark, sub, icon, to, loading, error }: {
  label: ReactNode; value: ReactNode;
  /** a Badge next to the value */
  mark?: ReactNode;
  sub?: ReactNode; icon?: ReactNode; to?: string; loading?: boolean;
  /** the figure could not be loaded */
  error?: boolean;
}) {
  const body = (
    <>
      <div className="flex items-center gap-2">
        <span className="min-w-0 flex-1 truncate text-[11px] font-semibold tracking-wide text-muted uppercase">{label}</span>
        {icon && <span className="flex shrink-0 items-center text-muted [&_svg]:size-4" aria-hidden>{icon}</span>}
      </div>
      {error ? <p className="mt-1.5 text-sm text-danger">Not loaded</p>
        : loading ? <Skeleton className="mt-2 h-7 w-24" />
        : (
          <div className="mt-1 flex flex-wrap items-center gap-x-2 gap-y-1">
            <span className="tabular min-w-0 truncate text-xl leading-8 font-semibold tracking-tight text-text sm:text-2xl">{value}</span>
            {mark}
          </div>
        )}
      {!loading && !error && sub && <div className="mt-0.5 space-y-0.5 text-xs break-words text-text-2">{sub}</div>}
    </>
  );
  const cls = 'block min-w-0 rounded-lg border border-border bg-surface-2 px-4 py-3';
  return to ? <Link to={to} className={cn(cls, 'transition-colors hover:border-border-strong')}>{body}</Link> : <div className={cls}>{body}</div>;
}

export interface JourneyStep {
  key: string; label: ReactNode;
  /** when it was reached; null or undefined: not reached yet (shown open) */
  at?: string | null;
  /** under the date: a word about it */
  hint?: ReactNode;
}

/**
 * The way of a record as steps in a row: the ones reached are filled and dated, the others
 * stay open. The steps keep their order whatever their dates. On a phone they stand below
 * each other.
 */
export function JourneyStepper({ steps, className }: { steps: JourneyStep[]; className?: string }) {
  return (
    <ol className={cn('flex flex-col gap-0 sm:flex-row', className)}>
      {steps.map((s, i) => {
        const done = !!s.at;
        const nextDone = !!steps[i + 1]?.at;
        return (
          <li key={s.key} className="relative flex min-w-0 flex-1 gap-3 pb-4 last:pb-0 sm:flex-col sm:gap-2 sm:pb-0">
            {/* the line to the next step: filled while the way went on */}
            {i < steps.length - 1 && <>
              <span aria-hidden className={cn('absolute top-6 bottom-0 left-[11px] w-0.5 sm:hidden', done && nextDone ? 'bg-success' : 'bg-border')} />
              <span aria-hidden className={cn('absolute top-[11px] right-0 left-6 hidden h-0.5 sm:block', done && nextDone ? 'bg-success' : 'bg-border')} />
            </>}
            <span className={cn('relative z-[1] flex size-6 shrink-0 items-center justify-center rounded-full border-2',
              done ? 'border-success bg-success text-white' : 'border-border-strong bg-surface text-transparent')}>
              <Check className="size-3.5" strokeWidth={3} aria-hidden />
            </span>
            <div className="min-w-0 sm:pr-3">
              <p className={cn('text-[13px] leading-5 font-medium', done ? 'text-text' : 'text-text-2')}>{s.label}</p>
              <p className="text-xs text-text-2">{done ? fmtDay(s.at) : 'Not yet'}</p>
              {s.hint && <p className="text-xs text-muted">{s.hint}</p>}
            </div>
          </li>
        );
      })}
    </ol>
  );
}

export interface NextAction {
  key: string;
  /** danger: money or a customer waits; warning: soon; info: a note, nothing is due */
  tone?: 'danger' | 'warning' | 'info';
  icon?: ReactNode;
  title: ReactNode;
  detail?: ReactNode;
  /** the buttons that do it (links to the page of the existing action) */
  actions?: ReactNode;
}

const actionTone = { danger: 'bg-danger-soft text-danger', warning: 'bg-warning-soft text-warning', info: 'bg-primary-soft text-primary' } as const;

/**
 * What to do next about a record, worked out by rules from its data – each with its button.
 * Nothing found: `empty`. With `first` a longer list shows that many and "Show all (N)".
 */
export function NextActions({ items, empty = 'Nothing to do', loading, first }: { items?: NextAction[]; empty?: ReactNode; loading?: boolean; first?: number }) {
  const [all, setAll] = useState(false);
  if (loading || !items) return <div className="space-y-2">{[0, 1].map((i) => <Skeleton key={i} className="h-12" />)}</div>;
  if (!items.length) return <p className="flex items-center gap-2 text-sm text-text-2"><Check className="size-4 text-success" aria-hidden />{empty}</p>;
  const long = !!first && items.length > first + 1;
  return (
    <>
    <ul className="divide-y divide-border">
      {(long && !all ? items.slice(0, first) : items).map((a) => (
        <li key={a.key} className="flex gap-3 py-3 first:pt-0 last:pb-0">
          <span className={cn('flex size-8 shrink-0 items-center justify-center rounded-lg [&_svg]:size-4', actionTone[a.tone ?? 'info'])} aria-hidden>{a.icon}</span>
          <div className="min-w-0 flex-1">
            <p className="text-sm font-medium break-words text-text">{a.title}</p>
            {a.detail && <p className="text-xs text-text-2">{a.detail}</p>}
            {a.actions && <div className="mt-2 flex flex-wrap gap-2">{a.actions}</div>}
          </div>
        </li>
      ))}
    </ul>
    {long && <Button size="sm" variant="ghost" className="mt-2" onClick={() => setAll(!all)} aria-expanded={all}>{all ? 'Show fewer' : `Show all (${items.length})`}</Button>}
    </>
  );
}

/**
 * The Overview of a record in three columns – left: what it is and what it has; middle: its
 * way and what happened lately; right: what to do next and where to go. Two columns on a
 * laptop (the middle one below), one on a phone – there the right column comes first: what
 * needs doing is read before the rest.
 */
export function RecordColumns({ left, middle, right }: { left: ReactNode; middle: ReactNode; right: ReactNode }) {
  return (
    <div className="grid items-start gap-5 lg:grid-cols-2 xl:grid-cols-[minmax(0,1fr)_minmax(0,1.5fr)_minmax(0,1fr)]">
      <div className="order-2 min-w-0 space-y-5 lg:order-1">{left}</div>
      <div className="order-3 min-w-0 space-y-5 lg:col-span-2 xl:order-2 xl:col-span-1">{middle}</div>
      <div className="order-1 min-w-0 space-y-5 lg:order-2 xl:order-3">{right}</div>
    </div>
  );
}
