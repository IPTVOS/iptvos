import type { HealthData } from '../lib/types';


export type HealthFilter = 'all' | 'ok' | 'backup' | 'failing' | 'dead' | 'unstable' | 'unknown';



/** Status of a channel for the health filter. */
export function healthOf(d: HealthData | undefined, id: number): Exclude<HealthFilter, 'all'> {
  if (!d) return 'unknown';
  if ((d.recent.get(id) ?? 0) >= d.threshold) return 'unstable';
  return d.records.get(id)?.status ?? 'unknown';
}
