// The reach watch (#193): Monitor › Reach (pages/ReachPage.tsx) and its settings form (pages/ReachSettings.tsx), ranges as the panel checks them
// (streamlink.ReachSettings.valid).

export interface ReachValues { on: boolean; min_viewers: number; drop_pct: number; min_sent: number; fail_pct: number; min_lines: number }

/** The limits the panel accepts (streamlink.ReachSettings.valid). */
export const REACH_LIMITS: Record<'min_viewers' | 'drop_pct' | 'min_sent' | 'fail_pct' | 'min_lines', [number, number]> = {
  min_viewers: [5, 10000], drop_pct: [50, 100], min_sent: [5, 10000], fail_pct: [10, 100], min_lines: [1, 50],
};

type ReachField = Exclude<keyof ReachValues, 'on'>;

/** A field's text is a whole number in its range. */
export const reachFieldOk = (k: ReachField, s: string) => {
  const [lo, hi] = REACH_LIMITS[k];
  return /^[0-9]+$/.test(s.trim()) && Number(s) >= lo && Number(s) <= hi;
};

/** The form's values as numbers, or null when one is out of its range. */
export function reachParse(f: Record<ReachField, string>, on: boolean): ReachValues | null {
  const out: ReachValues = { on, min_viewers: 0, drop_pct: 0, min_sent: 0, fail_pct: 0, min_lines: 0 };
  for (const k of Object.keys(REACH_LIMITS) as ReachField[]) {
    if (!reachFieldOk(k, f[k])) return null;
    out[k] = Number(f[k].trim());
  }
  return out;
}

// ---- Monitor › Reach ----------------------------------------------------------------

export type ReachState = 'gone' | 'worse' | 'fine' | '';
export interface ReachPlace { server: number; name: string }
export interface ReachChecks {
  at: string; verdict: string; address?: string; fine: number; places: ReachPlace[]; silent?: string[]; differ?: string[]; unknown?: string[]; unused?: string[];
}
export interface ReachFinding {
  id: number; server_id: number; server: string; asn: number; country: string; network: string; state: ReachState; since: string; ended_at: string | null; ended_why?: string;
  sent: number; arrived: number; lines: number; more: boolean; others: { server: number; name: string; sent: number; arrived: number }[]; checks: ReachChecks | null;
}
export interface ReachServer {
  id: number; name: string; follows: boolean; connected: boolean; sent: number; arrived: number; usual_sent: number; usual_arrived: number; state: ReachState;
}
export interface ReachOverview { findings: ReachFinding[]; servers: ReachServer[]; on: boolean; judged_from: number; networks_known: boolean }
export interface ReachNetwork {
  server_id: number; server: string; asn: number; country: string; network: string; sent: number; arrived: number; delay_ms: number;
  usual_sent: number; usual_arrived: number; state: ReachState;
}
export interface ReachNetworks { rows: ReachNetwork[]; more: boolean; countries: string[] }
export interface ReachHistory { step: number; points: { t: string; sent: number; arrived: number }[] }
export interface StatusNote {
  id: number; texts: Record<string, string>; asn: number; country: string; network: string; audience: 'all' | 'network'; ends_at: string;
  finding_id: number | null; created_by: string; created_at: string;
}

/** The share that arrived in percent, rounded down below 100 (one missing line is no 100 %); null without lines. */
export function reachShare(arrived: number, sent: number): number | null {
  if (sent <= 0) return null;
  const pct = (arrived / sent) * 100;
  return pct >= 100 ? 100 : Math.floor(pct);
}

/** The colour of a state. */
export const reachTone = (s: ReachState) => (s === 'gone' ? 'danger' : s === 'worse' ? 'warning' : s === 'fine' ? 'success' : 'neutral');

/** A network's name: what the database calls it, else its number. */
export const networkName = (n: { network: string; asn: number }) => n.network || `AS${n.asn}`;

/** The key of the sentence that says where the trouble is. finding: the state of the finding it belongs to (none: a look on its own). */
export function verdictKey(verdict: string, finding?: ReachState): string {
  if (verdict !== 'fine') return `admin.re_where_${verdict}`;
  if (!finding) return 'admin.re_chk_fine';
  return finding === 'gone' ? 'admin.re_where_fine' : 'admin.re_where_fine_worse';
}
