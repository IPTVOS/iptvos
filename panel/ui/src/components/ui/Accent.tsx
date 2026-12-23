import { createContext, useContext, type ReactNode } from 'react';
import { cn } from './cn';

/** Area colour for icons (menu sections, page and card headers). Status colours stay in Badge/Alert. */
export type Accent = 'blue' | 'violet' | 'teal' | 'orange' | 'pink' | 'slate' | 'green' | 'red' | 'amber';

export const accentClass: Record<Accent, { chip: string; text: string; bar: string }> = {
  blue: { chip: 'bg-primary-soft text-primary', text: 'text-primary', bar: 'bg-primary' },
  violet: { chip: 'bg-violet-soft text-violet', text: 'text-violet', bar: 'bg-violet' },
  teal: { chip: 'bg-teal-soft text-teal', text: 'text-teal', bar: 'bg-teal' },
  orange: { chip: 'bg-orange-soft text-orange', text: 'text-orange', bar: 'bg-orange' },
  pink: { chip: 'bg-pink-soft text-pink', text: 'text-pink', bar: 'bg-pink' },
  slate: { chip: 'bg-slate-soft text-slate', text: 'text-slate', bar: 'bg-slate' },
  green: { chip: 'bg-success-soft text-success', text: 'text-success', bar: 'bg-success' },
  red: { chip: 'bg-danger-soft text-danger', text: 'text-danger', bar: 'bg-danger' },
  amber: { chip: 'bg-warning-soft text-warning', text: 'text-warning', bar: 'bg-warning' },
};

const chipSize = {
  sm: 'size-7 rounded-md [&_svg]:size-4',
  md: 'size-8 rounded-md [&_svg]:size-[17px]',
  lg: 'size-10 rounded-lg [&_svg]:size-5',
};

/** Icon on a tinted square. */
export function IconChip({ icon, accent = 'blue', size = 'md', className }: { icon: ReactNode; accent?: Accent; size?: keyof typeof chipSize; className?: string }) {
  return <span className={cn('flex shrink-0 items-center justify-center', chipSize[size], accentClass[accent].chip, className)}>{icon}</span>;
}

/**
 * The menu entry of the current page: PageHeader and CardHeader take icon and colour from it.
 * `crumbs` (the vendor's staff panel sets them): where the page is in the menu – section ›
 * sub-menu › entry; PageHeader and PageCrumbs show them above the title.
 * `compact` (the staff panel): PageHeader keeps its description to one line, so the content starts high.
 */
export interface PageMeta { icon?: ReactNode; accent: Accent; section?: string; beta?: boolean; alpha?: boolean; crumbs?: { label: string; to?: string }[]; compact?: boolean }

export const PageMetaContext = createContext<PageMeta>({ accent: 'blue' });
export const usePageMeta = () => useContext(PageMetaContext);
