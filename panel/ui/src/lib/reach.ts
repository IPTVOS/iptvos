// The reach watch's settings form (#193, pages/ReachSettings.tsx): ranges as the panel checks them
// (streamlink.ReachSettings.valid).

export interface ReachValues { on: boolean; min_viewers: number; drop_pct: number; min_starts: number; fail_pct: number; min_ips: number }

/** The limits the panel accepts (streamlink.ReachSettings.valid). */
export const REACH_LIMITS: Record<'min_viewers' | 'drop_pct' | 'min_starts' | 'fail_pct' | 'min_ips', [number, number]> = {
  min_viewers: [5, 10000], drop_pct: [50, 100], min_starts: [5, 10000], fail_pct: [10, 100], min_ips: [1, 50],
};

type ReachField = Exclude<keyof ReachValues, 'on'>;

/** A field's text is a whole number in its range. */
export const reachFieldOk = (k: ReachField, s: string) => {
  const [lo, hi] = REACH_LIMITS[k];
  return /^[0-9]+$/.test(s.trim()) && Number(s) >= lo && Number(s) <= hi;
};

/** The form's values as numbers, or null when one is out of its range. */
export function reachParse(f: Record<ReachField, string>, on: boolean): ReachValues | null {
  const out: ReachValues = { on, min_viewers: 0, drop_pct: 0, min_starts: 0, fail_pct: 0, min_ips: 0 };
  for (const k of Object.keys(REACH_LIMITS) as ReachField[]) {
    if (!reachFieldOk(k, f[k])) return null;
    out[k] = Number(f[k].trim());
  }
  return out;
}
