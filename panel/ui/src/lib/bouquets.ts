import type { Bouquet } from './types';

type T = (key: string, vars?: Record<string, string | number>) => string;

/** What a bouquet gives a line, for pickers: "5 channels · 1 movie · 2 series" (zeros left out). */
export function bouquetHint(t: T, b: Bouquet): string {
  const parts = [
    b.channel_count > 0 && t(b.channel_count === 1 ? 'admin.n_channels_one' : 'admin.n_channels', { n: b.channel_count }),
    b.movie_count > 0 && t('admin.bq_n_movies', { n: b.movie_count }),
    b.series_count > 0 && t('admin.bq_n_series', { n: b.series_count }),
  ].filter(Boolean);
  return parts.length ? parts.join(' · ') : t('admin.bq_empty');
}
