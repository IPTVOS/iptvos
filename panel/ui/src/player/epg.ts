import type { EPGEntry } from './api';

/**
 * What runs at a moment (unix seconds) and what comes after it. The panel sends the next programmes: in a
 * gap of the guide the first of them has not started, and nothing runs.
 */
export function nowAndNext(list: EPGEntry[], now: number): { cur?: EPGEntry; next: EPGEntry[] } {
  const ahead = list.filter((e) => Number(e.stop_timestamp) > now);
  const running = !!ahead[0] && Number(ahead[0].start_timestamp) <= now;
  return { cur: running ? ahead[0] : undefined, next: running ? ahead.slice(1) : ahead };
}
