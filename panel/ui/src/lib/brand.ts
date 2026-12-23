import { useEffect } from 'react';
import { useQuery } from '@tanstack/react-query';

/** Brand of a reseller's own domain (white label); empty under the panel's address. */
export interface Brand { name?: string; logo?: string; color?: string; support?: string; operator?: boolean }

export function useBrand() {
  const q = useQuery<Brand>({
    queryKey: ['brand'],
    queryFn: () => fetch('/api/brand', { credentials: 'same-origin' }).then((r): Promise<Brand> | Brand => (r.ok ? r.json() : {})),
    staleTime: 10 * 60_000,
  });
  const b = q.data;
  // The reseller's colour replaces the primary colour of the page.
  useEffect(() => {
    const root = document.documentElement.style;
    if (b?.color) {
      root.setProperty('--primary', b.color);
      root.setProperty('--primary-hover', `color-mix(in oklab, ${b.color} 82%, black)`);
      root.setProperty('--primary-soft', `color-mix(in oklab, ${b.color} 13%, transparent)`);
      root.setProperty('--ring', `color-mix(in oklab, ${b.color} 35%, transparent)`);
    }
  }, [b?.color]);
  return b?.name ? b : undefined;
}

/** "Brand | Area" tab title when the page is opened under a reseller domain. */
export function useBrandTitle(area: string, brand?: Brand) {
  useEffect(() => {
    if (brand?.name) document.title = `${brand.name} | ${area}`;
  }, [brand?.name, area]);
}

/** Background of the checkout's order box: the shop colour, darkened for white text (default dark blue). */
export function orderTileBackground(color?: string): string {
  if (!color || !/^#[0-9a-fA-F]{6}$/.test(color)) return 'linear-gradient(135deg, #0b1730, #0d1f42 50%, #122a5c)';
  return `linear-gradient(135deg, color-mix(in oklab, ${color} 45%, #050a18), color-mix(in oklab, ${color} 80%, #050a18))`;
}
