import type { ReactNode } from 'react';
import { Link } from 'react-router';
import { ArrowRight, FolderTree, Package } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Badge, cn } from '../components/ui';

/**
 * Categories and bouquets side by side, on both pages (#329): a category is
 * how viewers find channels, a bouquet is what a line may watch. The page one
 * is on is marked; the other tile links to its page.
 */
export function CatalogTerms({ here }: { here: 'categories' | 'bouquets' }) {
  const { t } = useI18n();
  const tile = (k: 'categories' | 'bouquets', icon: ReactNode) => (
    <div className={cn('rounded-lg border p-4', here === k ? 'border-primary/40 bg-primary-soft/40' : 'border-border bg-surface')}>
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-primary [&>svg]:size-4" aria-hidden>{icon}</span>
        <h2 className="font-semibold text-text">{t(`admin.terms_${k}`)}</h2>
        {here === k
          ? <Badge tone="info">{t('admin.terms_here')}</Badge>
          : <Link to={`/${k}`} className="ml-auto inline-flex min-h-6 items-center gap-1 text-[13px] font-medium text-primary hover:underline">{t(`admin.nav_${k}`)}<ArrowRight className="size-3.5" aria-hidden /></Link>}
      </div>
      <p className="mt-2 text-[13px] text-text-2">{t(`admin.terms_${k}_text`)}</p>
    </div>
  );
  return (
    <section aria-label={t('admin.terms_title')} className="mb-4">
      <div className="grid gap-3 md:grid-cols-2">
        {tile('categories', <FolderTree />)}
        {tile('bouquets', <Package />)}
      </div>
      <p className="mt-2 text-[13px] text-muted">{t('admin.terms_chain')}</p>
    </section>
  );
}
