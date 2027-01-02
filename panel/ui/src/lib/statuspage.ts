import { fixed } from './format.ts';
// The status page (#187): types of /api/status, /api/maintenance and the
// admin API (/api/admin/status-page, /api/admin/maintenance), and pure
// helpers (tested in scripts/statuspage.test.mjs).

export type CompState = 'ok' | 'degraded' | 'outage' | 'maintenance';
export interface StatusDay { date: string; state: CompState; degraded?: number; outage?: number; maintenance?: number }
export interface StatusComponentView { key: string; name: string; state: CompState; uptime: number; days: StatusDay[] }
export interface MaintenanceView {
  id: number; title: string; body: string; state: 'scheduled' | 'running'; starts_at: string; ends_at: string; components: string[]; emergency?: boolean;
  /** While it runs the reseller panel changes nothing. */
  reseller_read_only?: boolean;
}
export interface IncidentUpdate { id: number; incident_id: number; body: string; created_by?: string; created_at: string }

/** Maintenance as the team sees it. */
export interface Maintenance {
  id: number; title: string; body: string; components: string[]; starts_at: string; ends_at: string; announce_from?: string | null;
  state: 'scheduled' | 'running' | 'done' | 'cancelled'; broadcast: boolean; reseller_read_only: boolean; emergency: boolean; created_by: string; created_at: string;
  started_at?: string | null; ended_at?: string | null;
}

/** A component as Settings › Status page shows it. */
export interface StatusComponentAdmin {
  key: string; kind: string; public_name: string; default_name: string; team_name: string; name: string; hidden: boolean; shown: boolean;
  position: number; state: CompState; last_result: 'ok' | 'degraded' | 'down'; fails: number; goods: number; fail_since?: string;
  last_check?: string; why?: string; ops_incident_id?: number; incident_id?: number;
}
export interface StatusPageAdmin {
  components: StatusComponentAdmin[]; next_check: string; enabled: boolean; check_minutes: number; outage_minutes: number; group_servers: boolean;
}

/** The rank of a state: how bad it is (maintenance is planned, below an outage). */
export const stateRank: Record<CompState, number> = { ok: 0, degraded: 1, maintenance: 2, outage: 3 };

/**
 * Parts of the time until `to` from `now` (ms): days, hours, minutes,
 * seconds; all 0 once it passed.
 */
export function countdown(to: number, now: number) {
  const s = Math.max(0, Math.floor((to - now) / 1000));
  return { d: Math.floor(s / 86400), h: Math.floor((s % 86400) / 3600), m: Math.floor((s % 3600) / 60), s: s % 60, over: s === 0 };
}

/** The uptime as text: "100 %" for a perfect one, else two decimals (never rounded up to 100). */
export function uptimeText(pct: number): string {
  if (pct >= 100) return '100 %';
  const v = Math.floor(pct * 100) / 100;
  return `${fixed(v, 2)} %`;
}

/** The value of a datetime-local input for an ISO time, in the browser's zone. */
export function toLocalInput(iso?: string | null): string {
  if (!iso) return '';
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) return '';
  const p = (n: number) => String(n).padStart(2, '0');
  return `${d.getFullYear()}-${p(d.getMonth() + 1)}-${p(d.getDate())}T${p(d.getHours())}:${p(d.getMinutes())}`;
}

/** An ISO time from a datetime-local input (the browser's zone); null when empty or invalid. */
export function fromLocalInput(v: string): string | null {
  if (!v) return null;
  const d = new Date(v);
  return Number.isNaN(d.getTime()) ? null : d.toISOString();
}
