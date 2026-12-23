import type { ReactNode } from 'react';
import { Play } from 'lucide-react';
import { LogoMark } from './LogoMark';
import { useBrand } from '../lib/brand';
import { cn } from './ui';

/**
 * Logo + product name. Under a reseller's own domain it shows the reseller's
 * logo and name (white label); otherwise `fallback` (default: IPTVOS).
 */
export function BrandMark({ size = 'md', fallback = 'IPTVOS', suffix, className, markOnly }: {
  size?: 'sm' | 'md' | 'lg'; fallback?: string; suffix?: ReactNode; className?: string; /** the logo without the name (the menu's icon rail) */ markOnly?: boolean;
}) {
  const brand = useBrand();
  const box = size === 'lg' ? 'size-9 rounded-lg' : size === 'sm' ? 'size-6 rounded-md' : 'size-7 rounded-md';
  const text = size === 'lg' ? 'text-xl' : size === 'sm' ? 'text-sm' : 'text-[15px]';
  return (
    <span className={cn('inline-flex min-w-0 items-center gap-2.5', className)}>
      {brand?.logo
        ? <img src={brand.logo} alt="" className={cn(markOnly ? 'max-w-9 object-contain' : 'max-w-32 object-contain', size === 'lg' ? 'h-9' : size === 'sm' ? 'h-6' : 'h-7')} />
        : brand
          ? <span className={cn('flex shrink-0 items-center justify-center bg-primary text-white', box)}><Play className="size-3.5 fill-current" /></span>
          : <LogoMark className={box} />}
      {!markOnly && <span className={cn('truncate text-text', !brand && fallback === 'IPTVOS' ? 'logo-word' : 'font-semibold tracking-tight', text)}>{brand?.name ?? fallback}</span>}
      {!markOnly && suffix}
    </span>
  );
}
