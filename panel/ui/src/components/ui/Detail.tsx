import { createContext, useContext, useEffect, useRef, useState, type ReactNode, type RefObject } from 'react';
import { Link } from 'react-router';
import { ArrowLeft, ChevronDown, ChevronLeft, ChevronRight, Ellipsis } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { fmtRelative } from '../../lib/format';
import { cn } from './cn';
import { Button } from './Button';
import { Card, CardBody, CardHeader } from './Card';
import { IconChip, usePageMeta } from './Accent';
import { Avatar } from './Security';
import { Menu, type MenuItem } from './Menu';
import { useNarrow } from './DataTable';

// The skeleton of a detail page (a customer, a panel, an order, an invoice, a VPS):
//   <BackLink to="/admin/customers">Customers</BackLink>
//   <EntityHeader … />                 (its action bar stays on top while the page scrolls)
//   <Tabs …/> on ?tab=…                (pages with more than one view)
//   <DetailLayout main={…cards, ActivityFeed a page at a time} side={<GlanceCard …/>, …cards} />

/**
 * How far below the window's top a detail page's action bar sticks (px, the height of the
 * shell's own bar); null: it does not stick (the customer area). The vendor panel's shell sets it.
 */
export const StickyTopContext = createContext<number | null>(null);

/** The link back to the list a detail page belongs to, above its header. */
export function BackLink({ to, children, className }: { to: string; /** the list's name; "Back" by default */ children?: ReactNode; className?: string }) {
  const { t } = useI18n();
  return (
    <Link to={to} className={cn('inline-flex items-center gap-1.5 text-sm text-text-2 hover:text-text', className)}>
      <ArrowLeft className="size-4" />{children ?? t('ui.back')}
    </Link>
  );
}

/**
 * The top card of a detail page: an avatar or icon, the name with its badges, one line
 * about it, the one primary button and everything else in "More". Destructive entries go
 * last in `more`, marked `danger`, and ask for the record's ref to be typed (DangerModal,
 * useConfirmAction `typed`). Once the card has scrolled away, a slim bar with the name,
 * the badges, the primary button and "More" stays under the shell's top bar
 * (StickyTopContext); on a phone it docks at the bottom of the screen, within the thumb's reach.
 */
export function EntityHeader({ title, avatar, icon, badges, meta, actions, more, facts, aside, children }: {
  title: ReactNode;
  /** a name for the round initials avatar (a customer); else `icon` (the page's by default) */
  avatar?: string;
  icon?: ReactNode | false;
  /** StatusBadge / Badge next to the name */
  badges?: ReactNode;
  /** one line under the name: e-mail, plan, since … */
  meta?: ReactNode;
  /** the one primary button (what is done most with the record in its state) */
  actions?: ReactNode;
  /** the rest, in the "More" menu */
  more?: (MenuItem | 'separator')[];
  /** the identity's few facts under the name (number, country, since …): label above, value below */
  facts?: { label: ReactNode; value: ReactNode; hidden?: boolean }[];
  /** the record's value cards (ValueCard), right of the facts; below them on a small screen */
  aside?: ReactNode;
  /** below the title row, inside the card (a progress, an alert) */
  children?: ReactNode;
}) {
  const { t } = useI18n();
  const page = usePageMeta();
  const top = useContext(StickyTopContext);
  const card = useRef<HTMLDivElement>(null);
  const bar = useStuck(card, top);
  const narrow = useNarrow();
  const ic = icon === false ? null : icon ?? page.icon;
  const items = more?.filter((m, i, a) => m !== 'separator' || (i > 0 && i < a.length - 1 && a[i - 1] !== 'separator'));
  const buttons = (actions || !!items?.length) && (
    <div className="flex flex-wrap items-center gap-2">
      {actions}
      {!!items?.length && (
        <Menu label={t('ui.more')} items={items}
          trigger={(p) => <Button icon={<Ellipsis />} {...p}>{t('ui.more')}<ChevronDown className="size-4 text-muted" /></Button>} />
      )}
    </div>
  );
  return (
    <div ref={card} data-entity-header="">
      <Card>
        <CardBody className="space-y-4">
          <div className="flex flex-wrap items-start gap-4">
            {avatar ? <Avatar name={avatar} size={48} /> : ic ? <IconChip icon={ic} accent={page.accent} size="lg" /> : null}
            <div className="min-w-[min(100%,16rem)] flex-1">
              <div className="flex flex-wrap items-center gap-2">
                <h1 className="min-w-0 text-xl font-semibold break-words text-text">{title}</h1>
                {badges}
              </div>
              {meta && <div className="mt-1 text-sm text-text-2">{meta}</div>}
            </div>
            {buttons}
          </div>
          {(facts || aside) && (
            <div className="flex flex-col gap-4 xl:flex-row xl:items-stretch">
              {facts && (
                <dl className="grid grid-cols-2 content-start gap-x-6 gap-y-3 sm:grid-cols-3 xl:w-[38%] xl:grid-cols-2">
                  {facts.filter((f) => !f.hidden).map((f, i) => (
                    <div key={i} className="min-w-0">
                      <dt className="text-xs text-muted">{f.label}</dt>
                      <dd className="mt-0.5 min-w-0 text-sm break-words text-text">{f.value}</dd>
                    </div>
                  ))}
                </dl>
              )}
              {aside && <div className="grid min-w-0 flex-1 grid-cols-[repeat(auto-fit,minmax(min(100%,12rem),1fr))] gap-3">{aside}</div>}
            </div>
          )}
          {children}
        </CardBody>
      </Card>
      {bar && top != null && (
        <div role="toolbar" aria-label={t('ui.more')} style={narrow ? undefined : { top: top + 8, left: bar.left, width: bar.width }}
          className={cn('animate-fade fixed z-10 flex min-h-12 items-center gap-3 border-border bg-surface/95 px-4 py-1.5 shadow-pop backdrop-blur',
            narrow ? 'inset-x-0 bottom-[var(--bb-h,0px)] border-t pb-[calc(0.375rem+var(--bb-safe,env(safe-area-inset-bottom)))]' : 'rounded-lg border')}>
          <div className="flex min-w-0 flex-1 items-center gap-2">
            <span className="min-w-0 truncate text-sm font-semibold text-text">{title}</span>
            <span className="hidden shrink-0 items-center gap-1.5 sm:flex">{badges}</span>
          </div>
          {buttons}
        </div>
      )}
    </div>
  );
}

/** Where the action bar goes once `el` has scrolled under the shell's bar (`top` px); null while it is in sight. */
function useStuck(el: RefObject<HTMLDivElement | null>, top: number | null) {
  const [pos, setPos] = useState<{ left: number; width: number } | null>(null);
  useEffect(() => {
    if (top == null) return;
    let frame = 0;
    const measure = () => {
      frame = 0;
      const r = el.current?.getBoundingClientRect();
      const next = r && r.bottom < top ? { left: Math.round(r.left), width: Math.round(r.width) } : null;
      setPos((p) => (p?.left === next?.left && p?.width === next?.width ? p : next));
    };
    const later = () => { if (!frame) frame = requestAnimationFrame(measure); };
    measure();
    addEventListener('scroll', later, { passive: true, capture: true });
    addEventListener('resize', later);
    return () => { removeEventListener('scroll', later, { capture: true }); removeEventListener('resize', later); cancelAnimationFrame(frame); };
  }, [el, top]);
  return pos;
}

/** The side column's first card: the record's few facts that matter most, label left, value right. */
export function GlanceCard({ items, title, actions, children }: {
  items?: KeyValueItem[];
  /** "At a glance" by default */
  title?: ReactNode;
  actions?: ReactNode;
  /** more rows (KeyValue) or a line under them */
  children?: ReactNode;
}) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader title={title ?? t('ui.at_a_glance')} actions={actions} />
      <CardBody>{items ? <KeyValueList items={items}>{children}</KeyValueList> : children}</CardBody>
    </Card>
  );
}

/** A detail page's body: the main column (2/3) and the side column (1/3); one column on small screens. */
export function DetailLayout({ main, side, className }: { main: ReactNode; side?: ReactNode; className?: string }) {
  if (!side) return <div className={cn('space-y-5', className)}>{main}</div>;
  return (
    <div className={cn('grid items-start gap-5 lg:grid-cols-3', className)}>
      <div className="min-w-0 space-y-5 lg:col-span-2">{main}</div>
      <div className="min-w-0 space-y-5">{side}</div>
    </div>
  );
}

export interface KeyValueItem { label: ReactNode; value: ReactNode; /** a code, an address, an IP */ mono?: boolean; hidden?: boolean }

/**
 * Label left, value right, one row each – the facts of a card. Give `items`, or
 * KeyValue rows as children (for a row that edits itself).
 */
export function KeyValueList({ items, children, className }: { items?: KeyValueItem[]; children?: ReactNode; className?: string }) {
  return (
    <dl className={cn('divide-y divide-border', className)}>
      {items?.filter((i) => !i.hidden).map((i, n) => <KeyValue key={n} label={i.label} mono={i.mono}>{i.value}</KeyValue>)}
      {children}
    </dl>
  );
}

export function KeyValue({ label, children, mono }: { label: ReactNode; children: ReactNode; mono?: boolean }) {
  return (
    <div className="flex items-baseline justify-between gap-3 py-1.5 text-sm">
      <dt className="shrink-0 text-text-2">{label}</dt>
      <dd className={cn('min-w-0 truncate text-right text-text', mono && 'font-mono text-xs')}>{children ?? '–'}</dd>
    </div>
  );
}

export interface ActivityItem { at: string; title: ReactNode; detail?: ReactNode; actor?: ReactNode }

/** A server's page of a list: `page` of `pages`, `onPage` asks for another. */
export interface ActivityPaging { page: number; pages: number; onPage: (page: number) => void; loading?: boolean }

/**
 * What happened, newest first: the time, the event, who did it. With `paging` the items are
 * one page of the server's (Newer / Older below them, nothing is cut off); without it a long
 * list opens with "Show more".
 */
export function ActivityFeed({ items, initial = 10, step = 20, empty, paging }: {
  items: ActivityItem[]; initial?: number; step?: number; empty?: ReactNode; paging?: ActivityPaging;
}) {
  const { t, lang } = useI18n();
  const [shown, setShown] = useState(initial);
  if (!items.length && (!paging || paging.page <= 1)) return <p className="text-sm text-text-2">{empty ?? t('ui.nothing_yet')}</p>;
  const visible = paging ? items : items.slice(0, shown);
  return (
    <div>
      <ul className={cn('space-y-1.5 text-sm', paging?.loading && 'opacity-60')}>
        {visible.map((a, i) => (
          <li key={i} className="flex gap-2">
            <time dateTime={a.at} title={new Date(a.at).toLocaleString(lang)} className="w-20 shrink-0 text-xs text-text-2">{fmtRelative(a.at, lang)}</time>
            <span className="min-w-0 flex-1">{a.title}{a.detail != null && a.detail !== '' && <span className="text-text-2"> · {a.detail}</span>}</span>
            {a.actor && <span className="max-w-32 shrink-0 truncate text-xs text-text-2">{a.actor}</span>}
          </li>
        ))}
      </ul>
      {paging && paging.pages > 1 && (
        <div className="mt-3 flex items-center justify-between gap-2 border-t border-border pt-2 text-xs text-text-2">
          <Button size="sm" variant="ghost" icon={<ChevronLeft />} disabled={paging.page <= 1} onClick={() => paging.onPage(paging.page - 1)}>{t('ui.newer')}</Button>
          <span className="tabular">{paging.page} / {paging.pages}</span>
          <Button size="sm" variant="ghost" disabled={paging.page >= paging.pages} onClick={() => paging.onPage(paging.page + 1)}>{t('ui.older')}<ChevronRight className="size-4" /></Button>
        </div>
      )}
      {!paging && items.length > shown && (
        <Button size="sm" variant="ghost" className="mt-2" onClick={() => setShown((n) => n + step)}>
          {t('ui.show_more')} <span className="tabular text-muted">({items.length - shown})</span>
        </Button>
      )}
    </div>
  );
}
