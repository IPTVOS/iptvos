import type { UserInput } from './queries';
import type { User } from './types';

// What saving a line's form sends: only the fields changed in it. The form is
// compared with the line as it was opened, never with the line of now – a
// renewal that came in meanwhile stays, and the time of the expiry stays
// unless its date is changed.

/** The day of an expiry in the operator's time zone, as a date field shows it. */
export const dateField = (iso: string | null) => {
  if (!iso) return '';
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 10);
};

/** A chosen day as an expiry: its end, in the operator's time zone. */
export const endOfDay = (day: string) => new Date(`${day}T23:59:59`).toISOString();

/** The end of the day in a date field; null while the field has no complete date (emptied, half typed). */
export const endOfPickedDay = (day: string): string | null => (day && !Number.isNaN(new Date(`${day}T23:59:59`).getTime()) ? endOfDay(day) : null);

/** Owner of a line as the form's choice: r:<reseller>, c:<customer> or '' = the operator. */
export const ownerKeyOf = (u?: Pick<User, 'owner_id' | 'customer_id'>) =>
  u?.customer_id ? `c:${u.customer_id}` : u?.owner_id ? `r:${u.owner_id}` : '';

export const ownerInput = (key: string): Pick<UserInput, 'owner_id' | 'customer_id'> => {
  const [kind, id] = key.split(':');
  return { owner_id: kind === 'r' ? Number(id) : 0, customer_id: kind === 'c' ? Number(id) : 0 };
};

export interface LineFields {
  username: string; notes: string; admin_notes: string; status: string; lang_preference: string;
  max_connections: number; exp: string; is_trial: boolean; bouquet_ids: number[]; owner: string; vod_mode: string; adult_mode: string; vod_language: string; vod_listing: string;
  allowed_ips: string[]; allowed_countries: string[]; allowed_uas: string[]; isp_lock: boolean; allow_vpn: boolean; play_scheme: string; parent_pin: string;
  age_pin: number; age_unrated: boolean; age_leave_out: boolean;
}

/** A line as the form shows it. */
export const lineFields = (u: User): LineFields => ({
  username: u.username, notes: u.notes, admin_notes: u.admin_notes ?? '', status: u.status, lang_preference: u.lang_preference,
  max_connections: u.max_connections, exp: dateField(u.exp_date), is_trial: u.is_trial, bouquet_ids: u.bouquet_ids, owner: ownerKeyOf(u),
  vod_mode: u.vod_mode ?? 'auto', adult_mode: u.adult_mode, vod_language: u.vod_language ?? '', vod_listing: u.vod_listing ?? '', allowed_ips: u.allowed_ips ?? [], allowed_countries: u.allowed_countries ?? [],
  allowed_uas: u.allowed_uas ?? [], isp_lock: u.isp_lock, allow_vpn: u.allow_vpn, play_scheme: u.play_scheme ?? 'auto', parent_pin: u.parent_pin ?? '',
  age_pin: u.age_pin ?? 0, age_unrated: u.age_unrated ?? false, age_leave_out: u.age_leave_out ?? false,
});

const same = (a: unknown, b: unknown): boolean => Array.isArray(a) && Array.isArray(b)
  ? a.length === b.length && [...a].sort().join('\n') === [...b].sort().join('\n')
  : a === b;

/** The changes from the line as opened to the form. */
export function linePatch(opened: User, form: LineFields): UserInput {
  const was = lineFields(opened);
  const out: Record<string, unknown> = {};
  for (const k of Object.keys(was) as (keyof LineFields)[]) {
    if (same(was[k], form[k])) continue;
    if (k === 'exp') out.exp_date = form.exp ? endOfDay(form.exp) : null;
    else if (k === 'owner') Object.assign(out, ownerInput(form.owner));
    else out[k] = form[k];
  }
  return out as UserInput;
}
