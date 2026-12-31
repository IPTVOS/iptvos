// The channel editor's pure helpers (tested in scripts/channelform.test.mjs).

/** One row of the sources table: row 0 is the main source, the rest are backups. hlsMax: the highest HLS
 *  variant the 2.0 stream servers take from a master playlist, in kbit/s (0 = the highest). */
export interface SourceRow { url: string; providerId: number; hlsMax: number }

/** The main source's request headers ("Name: value" per line in extra). */
export interface SourceHeaders { ua: string; referer: string; extra: string }

const same = (a: unknown, b: unknown) => JSON.stringify(a) === JSON.stringify(b);

/**
 * Data that arrives after the form was opened (the backups, the bouquets, a refetch after a check) goes into
 * the fields the operator has not touched; edited ones stay. initial: the form as last loaded.
 */
export function foldIn<F extends object>(form: F, initial: F, part: Partial<F>): F {
  const out = { ...form };
  for (const k of Object.keys(part) as (keyof F)[]) {
    if (same(form[k], initial[k])) out[k] = part[k] as F[keyof F];
  }
  return out;
}

const hostOf = (u: string) => { try { return new URL(u.trim()).host.toLowerCase(); } catch { return ''; } };
const sameHost = (a: string, b: string) => hostOf(a) !== '' && hostOf(a) === hostOf(b);

/**
 * The request headers of a new main source: the ones known for it (its playlist entry's, or its own from
 * before it was moved), else none. The extra headers stay with the old main source's host.
 */
export function headersFor(url: string, old: { url: string; headers: SourceHeaders }, known?: Partial<SourceHeaders>): SourceHeaders {
  return { ua: known?.ua ?? '', referer: known?.referer ?? '', extra: known?.extra ?? (sameHost(url, old.url) ? old.headers.extra : '') };
}

/** What a stream server gets of source i: the provider's user agent, the main source's own headers. */
function spec(rows: SourceRow[], headers: SourceHeaders, i: number, providerUA: (id: number) => string) {
  const r = rows[i];
  const main = i === 0;
  return [r.url.trim(), r.hlsMax, (main && headers.ua.trim()) || providerUA(r.providerId), main ? headers.referer.trim() : '', sameHost(r.url, rows[0].url) ? headers.extra.trim() : ''];
}

/**
 * Whether a running channel goes on through a save: the source it plays (row `playing` of the saved list) is
 * still in the new one as it was. With `direct` (direct source, direct stream) only the main source counts.
 */
export function playsOn(saved: { rows: SourceRow[]; headers: SourceHeaders }, now: { rows: SourceRow[]; headers: SourceHeaders },
  playing: number, direct: boolean, providerUA: (id: number) => string): boolean {
  if (!saved.rows[playing]) return same(saved, now);
  const was = spec(saved.rows, saved.headers, playing, providerUA);
  return (direct ? now.rows.slice(0, 1) : now.rows).some((_, i) => same(spec(now.rows, now.headers, i, providerUA), was));
}
