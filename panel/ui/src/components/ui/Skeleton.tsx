import { cn } from './cn';
import { Card, CardBody } from './Card';

export function Skeleton({ className }: { className?: string }) {
  return <div className={cn('animate-pulse rounded-md bg-surface-3', className)} />;
}

/**
 * What a page shows while its data loads – never an empty page (`return null`):
 *   if (!q.data) return <PageSkeleton variant="detail" />;
 * `detail`: a header card and the 2/3 + 1/3 columns; `list`: a title and table rows;
 * `cards`: a title and a grid of cards.
 */
export function PageSkeleton({ variant = 'list', rows = 6 }: { variant?: 'detail' | 'list' | 'cards'; rows?: number }) {
  return (
    <div className="space-y-5" aria-busy="true">
      {variant === 'detail' ? (
        <>
          <Skeleton className="h-4 w-24" />
          <Card><CardBody className="flex items-center gap-4"><Skeleton className="size-12 rounded-full" /><div className="flex-1 space-y-2"><Skeleton className="h-6 w-56" /><Skeleton className="h-4 w-80 max-w-full" /></div></CardBody></Card>
          <div className="grid gap-5 lg:grid-cols-3">
            <div className="space-y-5 lg:col-span-2">{[0, 1].map((i) => <Skeleton key={i} className="h-48" />)}</div>
            <Skeleton className="h-64" />
          </div>
        </>
      ) : (
        <>
          <div className="space-y-2"><Skeleton className="h-7 w-48" /><Skeleton className="h-4 w-96 max-w-full" /></div>
          {variant === 'cards'
            ? <div className="grid gap-5 sm:grid-cols-2 xl:grid-cols-3">{Array.from({ length: rows }, (_, i) => <Skeleton key={i} className="h-36" />)}</div>
            : <Card><CardBody className="space-y-3">{Array.from({ length: rows }, (_, i) => <Skeleton key={i} className="h-9" />)}</CardBody></Card>}
        </>
      )}
    </div>
  );
}
