import { AlphaBadge, BetaBadge } from './Badge';
import { useEffect, useId, useLayoutEffect, useRef, useState, type ReactNode } from 'react';
import { ChevronDown, Ellipsis, RefreshCw, Search, X } from 'lucide-react';
import { useIsFetching, useQueryClient } from '@tanstack/react-query';
import { useI18n } from '../../lib/i18n';
import { cn } from './cn';
import { Button } from './Button';
import { Input } from './Form';
import { UsageBar } from './UsageBar';
import { accentClass, IconChip, usePageMeta, type Accent } from './Accent';
import { InfoTip } from './InfoTip';
import { Menu, type MenuItem } from './Menu';
import { ToolbarContext } from './toolbar';
import { Breadcrumbs } from './Record';

/**
 * Reloads a page's data without F5: invalidates the given query keys (their first
 * element) and spins while any of them is fetching. One button, the same on every list.
 */
export function RefreshButton({ keys, className }: { keys: string[]; className?: string }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const fetching = useIsFetching({ predicate: (q) => keys.includes(String(q.queryKey[0])) }) > 0;
  return (
    <Button size="icon" variant="secondary" className={className} aria-label={t('ui.refresh')} title={t('ui.refresh')}
      icon={<RefreshCw className={cn(fetching && 'animate-spin')} />}
      onClick={() => keys.forEach((k) => qc.invalidateQueries({ queryKey: [k] }))} />
  );
}

/**
 * The title row every list and settings page opens with: title, description, the
 * actions on the right, optional tabs below. Icon, colour and the section label come
 * from the page's menu entry (PageMetaContext: AdminShell, the customer area, the
 * CMS) – a page passes them only to differ. Detail pages use EntityHeader instead.
 * Where the shell gives breadcrumbs (the vendor's staff panel) they stand above the
 * title in place of the section label. The one primary button goes into `actions`,
 * what is used less into `more` (the "More" menu, as on a record's page).
 */
export function PageHeader({ title, description, actions, more, tabs, icon, accent, section, beta, alpha, help, helpLabel }: {
  title: ReactNode; description?: ReactNode; actions?: ReactNode; icon?: ReactNode | false; accent?: Accent; section?: ReactNode | false;
  /** the rest of the page's actions, in a "More" menu right of `actions` */
  more?: (MenuItem | 'separator' | false | null | undefined)[];
  /** page tabs under the title row (<Tabs>) */
  tabs?: ReactNode;
  /** marks the page BETA / ALPHA; by default the page's menu entry decides */
  beta?: boolean; alpha?: boolean;
  /** a longer explanation of the page: behind a "How this works" button, opened under the header */
  help?: ReactNode;
  /** the button's words instead of "How this works" */
  helpLabel?: string;
}) {
  const { t } = useI18n();
  const page = usePageMeta();
  const ic = icon === false ? null : icon ?? page.icon;
  const ac = accent ?? page.accent;
  // the menu's path above the title (a page alone in its section has none: its title says it)
  const crumbs = section === false || (page.crumbs?.length ?? 0) < 2 ? null : page.crumbs!.map((c, i, a) => (i === a.length - 1 ? { label: c.label } : c));
  const sec = section === false || page.crumbs ? null : section ?? page.section;
  const items = more?.filter((m): m is MenuItem | 'separator' => !!m).filter((m, i, a) => m !== 'separator' || (i > 0 && i < a.length - 1 && a[i - 1] !== 'separator'));
  if (page.compact) return <CompactHeader {...{ title, description, actions, tabs, help, helpLabel, crumbs, sec, ic, ac, items }} badges={<>{(beta ?? page.beta) && <BetaBadge className="text-[11px]" />}{(alpha ?? page.alpha) && <AlphaBadge className="text-[11px]" />}</>} />;
  const row = (
    <div data-page-header={tabs ? undefined : ''} className={cn('flex flex-wrap items-center gap-x-4 gap-y-3', !tabs && 'mb-6')}>
      {ic && <IconChip icon={ic} accent={ac} size="lg" className="hidden sm:flex" />}
      <div className="min-w-[min(100%,18rem)] flex-1">
        {crumbs && <Breadcrumbs items={crumbs} className="mb-0.5 [&_ol]:text-[13px]" />}
        {sec && <p className={cn('text-[11px] leading-4 font-semibold tracking-wide uppercase', accentClass[ac].text)}>{sec}</p>}
        <h1 className="flex flex-wrap items-center gap-2 text-[22px] leading-8 font-semibold tracking-tight text-text">{title}{(beta ?? page.beta) && <BetaBadge className="text-[11px]" />}{(alpha ?? page.alpha) && <AlphaBadge className="text-[11px]" />}</h1>
        {description && <p className={cn('mt-0.5 text-sm text-muted', page.crumbs && 'max-w-3xl')}>{description}</p>}
        {help && <details className="mt-1 max-w-3xl text-sm text-text-2"><summary className="cursor-pointer font-medium text-primary">{helpLabel ?? 'How this works'}</summary><div className="mt-2 space-y-2">{help}</div></details>}
      </div>
      {(actions || !!items?.length) && (
        <div className="flex max-w-full flex-wrap items-center gap-2">
          {actions}
          {!!items?.length && (
            <Menu label={t('ui.more')} items={items}
              trigger={(p) => <Button icon={<Ellipsis />} {...p}>{t('ui.more')}<ChevronDown className="size-4 text-muted" /></Button>} />
          )}
        </div>
      )}
    </div>
  );
  return tabs ? <div data-page-header="" className="mb-5 space-y-4">{row}{tabs}</div> : row;
}

/**
 * The staff panel's page head (PageMeta.compact): the description stays on one line – cut with "…",
 * the whole of it on hover and behind an (i) for the keyboard – and a page's longer explanation
 * opens under the head ("How this works") instead of standing between the head and the content.
 * Tabs follow right under the title row.
 */
function CompactHeader({ title, description, actions, tabs, help, helpLabel, crumbs, sec, ic, ac, items, badges }: {
  title: ReactNode; description?: ReactNode; actions?: ReactNode; tabs?: ReactNode; help?: ReactNode; helpLabel?: string;
  crumbs: { label: string; to?: string }[] | null; sec: ReactNode; ic: ReactNode; ac: Accent; items?: (MenuItem | 'separator')[]; badges: ReactNode;
}) {
  const { t } = useI18n();
  const desc = useRef<HTMLParagraphElement>(null);
  const [cut, setCut] = useState(false);
  const [open, setOpen] = useState(false);
  const helpId = useId();
  const [full, setFull] = useState('');
  useLayoutEffect(() => {
    const el = desc.current;
    if (!el) { setCut(false); return; }
    const check = () => { setCut(el.scrollWidth > el.clientWidth + 1); setFull(el.textContent ?? ''); };
    check();
    const ro = new ResizeObserver(check);
    ro.observe(el);
    // the web font widens the text, not the box: measure again once it is in
    void document.fonts?.ready.then(check);
    return () => ro.disconnect();
  }, [description]);
  const helpButton = help ? (
    <button type="button" aria-expanded={open} aria-controls={helpId} onClick={() => setOpen(!open)}
      className="inline-flex shrink-0 items-center gap-1 rounded text-sm font-medium whitespace-nowrap text-primary hover:underline focus-visible:ring-2 focus-visible:ring-ring focus-visible:outline-none">
      {helpLabel ?? 'How this works'}<ChevronDown className={cn('size-4 transition-transform', open && 'rotate-180')} />
    </button>
  ) : null;
  return (
    <div data-page-header="" className={cn(tabs && 'space-y-2')}>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2">
        {ic && <IconChip icon={ic} accent={ac} size="lg" className="hidden sm:flex" />}
        <div className="min-w-0 flex-1 basis-[min(100%,18rem)] max-sm:basis-auto">
          {crumbs && <Breadcrumbs items={crumbs} className="mb-0.5 [&_ol]:text-[13px]" />}
          {sec && <p className={cn('text-[11px] leading-4 font-semibold tracking-wide uppercase', accentClass[ac].text)}>{sec}</p>}
          <div className="flex items-center gap-2">
            <h1 className="flex flex-wrap items-center gap-2 text-[22px] leading-8 font-semibold tracking-tight text-text">{title}{badges}</h1>
            {/* a phone: the description behind the (i) beside the title – its line is the first screen's */}
            {description && <InfoTip label="Description" className="sm:hidden" wideOnPhone><span className="block">{description}</span></InfoTip>}
          </div>
          {(description || helpButton) && (
            <div className={cn('mt-0.5 min-w-0 items-center gap-2', helpButton ? 'flex' : 'hidden sm:flex')}>
              {description && <p ref={desc} title={cut ? full : undefined} className="hidden min-w-0 truncate text-sm text-muted sm:block">{description}</p>}
              {description && cut && <InfoTip label="Full description" align="end" className="max-sm:hidden"><span className="block">{description}</span></InfoTip>}
              {helpButton}
            </div>
          )}
        </div>
        {(actions || !!items?.length) && (
          <div className="flex max-w-full flex-wrap items-center gap-2">
            {actions}
            {!!items?.length && (
              <Menu label={t('ui.more')} items={items}
                trigger={(p) => <Button icon={<Ellipsis />} {...p}>{t('ui.more')}<ChevronDown className="size-4 text-muted" /></Button>} />
            )}
          </div>
        )}
      </div>
      {help && <div id={helpId} hidden={!open} className="mt-2 max-w-3xl space-y-2 rounded-lg border border-border bg-surface-2 p-3 text-sm text-text-2">{help}</div>}
      {tabs}
    </div>
  );
}

export function EmptyState({ icon, title, description, action }: {
  icon?: ReactNode; title: ReactNode; description?: ReactNode; action?: ReactNode;
}) {
  return (
    <div className="flex flex-col items-center px-6 py-12 text-center">
      {icon && <div className="mb-3 flex size-11 items-center justify-center rounded-full bg-surface-3 text-muted [&_svg]:size-5">{icon}</div>}
      <p className="text-sm font-medium text-text">{title}</p>
      {description && <p className="mt-1 max-w-sm text-[13px] text-muted">{description}</p>}
      {action && <div className="mt-4">{action}</div>}
    </div>
  );
}

/** Search box with clear button. */
export function SearchInput({ value, onChange, placeholder, className, id }: {
  value: string; onChange: (v: string) => void; placeholder?: string; className?: string; /** e.g. for a key that focuses it */ id?: string;
}) {
  const { t } = useI18n();
  // Its own text while typing: a search kept in the address arrives a moment later, and the
  // cursor would jump. Another value from outside (Back, "Reset filter") replaces it.
  const [text, setText] = useState(value);
  const sent = useRef(value);
  useEffect(() => { if (value !== sent.current) { sent.current = value; setText(value); } }, [value]);
  const change = (v: string) => { sent.current = v; setText(v); onChange(v); };
  return (
    <div className={cn('w-full sm:w-64', className)}>
      <Input
        id={id}
        type="search"
        className="[&::-webkit-search-cancel-button]:appearance-none" // the button below clears it
        value={text}
        onChange={(e) => change(e.target.value)}
        placeholder={placeholder}
        leading={<Search />}
        trailing={text ? (
          <button type="button" onClick={() => change('')} className="flex size-7 items-center justify-center rounded text-muted hover:text-text" aria-label={t('ui.clear')}>
            <X className="size-4" />
          </button>
        ) : undefined}
      />
    </div>
  );
}

/** Horizontal usage bar; turns amber at 80% and red at 100%. */
/** A short usage bar with its figure beside it (table cells: connections of a line). */
export function Meter({ value, max, label, className, tone }: {
  value: number; max: number; label?: ReactNode; className?: string;
  /** usage (default) for limits; progress for progress and coverage, where full is good */
  tone?: 'usage' | 'progress';
}) {
  return (
    <div className={cn('flex items-center gap-2.5', className)}>
      <UsageBar value={value} max={max} unlimitedFill={20} className="w-16" tone={tone} />
      <span className="tabular text-[13px] whitespace-nowrap text-text-2">{label}</span>
    </div>
  );
}

export function Kbd({ children }: { children: ReactNode }) {
  return <kbd className="rounded border border-border-strong bg-surface-2 px-1.5 py-px font-sans text-[11px] font-medium text-muted">{children}</kbd>;
}

/** Toolbar row above a table: filters left, actions right; every control in it is 36 px high (toolbar.ts). */
export function Toolbar({ children }: { children: ReactNode }) {
  return <ToolbarContext.Provider value><div className="flex flex-wrap items-center gap-2 border-b border-border px-5 py-3">{children}</div></ToolbarContext.Provider>;
}
