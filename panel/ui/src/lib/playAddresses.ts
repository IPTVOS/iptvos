// A stream server's play addresses (#190) and proxy servers (#191) as the server page
// edits them (panel/internal/streamlink/addresses.go, proxies.go), Main's own names included
// (maindomains.go: stored as http://name, Caddy adds HTTPS once it holds a certificate). Pure
// helpers: tested in scripts/playaddresses.test.mjs.

export type AddrState = 'pending' | 'ok' | 'failed';
export type AddrStep = '' | 'dns' | 'port' | 'tls' | 'cert';

export interface AddrCert { state: 'waiting' | 'ok' | 'failed' | 'play' | 'off'; not_after?: string; issuer?: string; last_error?: string; at?: string }

export interface PlayAddress {
  id: number; server_id: number; position: number; url: string; enabled: boolean;
  reseller_id: number | null; reseller?: string; countries: string[];
  state: AddrState; failed_step?: AddrStep; last_error?: string; checked_at?: string; failing_since?: string;
  /** a certificate (off: HTTP only, none is requested) */
  tls: boolean;
  /** Main only: the admin and reseller panels answer on the name too */
  panel: boolean;
  cert?: AddrCert | null;
}
export type AddrDistribution = 'failover' | 'round_robin';
export interface AddressesView {
  distribution: AddrDistribution; addresses: PlayAddress[]; point_to: string[];
  /** Main only: viewers' address while the list is empty, the panel's own address, whether Caddy's certificates are seen */
  default?: string; panel_url?: string; certs_known?: boolean;
}

/** One row of the editor (an address not saved yet has no id). */
export interface AddrRow { id?: number; url: string; enabled: boolean; scope: AddrScope; reseller_id: number | null; countries: string; tls: boolean; panel: boolean }
export type AddrScope = 'all' | 'reseller' | 'country';

export interface ServerProxy { proxy_id: number; countries: string[] }
export interface ProxyView extends ServerProxy { name: string; usable: boolean }
export interface ProxiesView { direct: boolean; proxies: ProxyView[] }
export interface FrontView { id: number; name: string; failures: number; last_error?: string }
export interface ProxyTraffic { forwarded: number; failed: number; bytes: number; upstreams?: { lb: number; failures: number; last_error?: string; last_ok?: string }[] }

/** Who an address is for. */
export function scopeOf(a: Pick<PlayAddress, 'reseller_id' | 'countries'>): AddrScope {
  if (a.reseller_id != null) return 'reseller';
  return a.countries.length > 0 ? 'country' : 'all';
}

/** An editor row of a stored address (Main's rows show the name only: Caddy answers HTTP and HTTPS for it). */
export function toRow(a: PlayAddress, main = false): AddrRow {
  return { id: a.id, url: main ? hostPart(a.url) : a.url, enabled: a.enabled, scope: scopeOf(a), reseller_id: a.reseller_id,
    countries: a.countries.join(', '), tls: a.tls ?? true, panel: a.panel ?? false };
}

/** An address without its scheme ("http://tv.example.com:8080" → "tv.example.com:8080"). */
export function hostPart(url: string): string {
  return url.replace(/^[a-z]+:\/\//i, '');
}

/** A new editor row: for everyone, enabled, with a certificate. */
export function newRow(url = ''): AddrRow {
  return { url, enabled: true, scope: 'all', reseller_id: null, countries: '', tls: true, panel: false };
}

/**
 * Several names typed at once ("Add domains", as in XUI): separated by commas, semicolons, spaces or new
 * lines; each a domain or IP address (http(s):// and a port allowed). names: normalised, each once, the
 * ones already in rows left out; bad: the ones that are not an address.
 */
export function parseNames(raw: string, rows: AddrRow[], main = false): { names: string[]; bad: string[] } {
  const key = (u: string) => hostPart(u).toLowerCase();
  const have = new Set(rows.map((r) => normAddress(r.url)).filter((u): u is string => !!u).map(key));
  const names: string[] = [];
  const bad: string[] = [];
  for (const tok of raw.split(/[\s,;]+/).filter(Boolean)) {
    const u = normAddress(tok);
    if (!u) {
      if (!bad.includes(tok)) bad.push(tok);
      continue;
    }
    if (have.has(key(u))) continue;
    have.add(key(u));
    names.push(main ? hostPart(u) : u);
  }
  return { names, bad };
}

/**
 * A play address as typed: http(s)://host[:port] without a path; a bare host gets https://. Lower case,
 * no trailing slash. null: not one.
 */
export function normAddress(raw: string): string | null {
  let s = raw.trim().replace(/\/+$/, '');
  if (!s) return null;
  if (!/^[a-z][a-z0-9+.-]*:\/\//i.test(s)) s = `https://${s}`;
  let u: URL;
  try { u = new URL(s); } catch { return null; }
  if ((u.protocol !== 'http:' && u.protocol !== 'https:') || !u.hostname || u.username || u.password || u.search || u.hash
    || (u.pathname !== '/' && u.pathname !== '')) return null;
  const host = u.hostname.toLowerCase().replace(/\.$/, '');
  if (!/^(\[[0-9a-f:.]+\]|[a-z0-9.-]+)$/.test(host) || host.startsWith('-') || host.includes('..')) return null;
  return `${u.protocol}//${host}${u.port ? `:${u.port}` : ''}`;
}

/** Country codes as typed ("de, TR"): upper case, each once; null: one is not two letters. */
export function parseCountries(raw: string): string[] | null {
  const out: string[] = [];
  for (const p of raw.split(/[\s,;]+/).filter(Boolean)) {
    const c = p.toUpperCase();
    if (!/^[A-Z]{2}$/.test(c)) return null;
    if (!out.includes(c)) out.push(c);
  }
  return out;
}

export interface AddrBody { id?: number; url: string; enabled: boolean; reseller_id: number | null; countries: string[]; tls: boolean; panel: boolean }

/**
 * The request body of the editor's rows, or the index of the first row that is not valid. An address
 * without a certificate is HTTP; only Main's addresses for everyone may serve the panels (main).
 */
export function addressesBody(rows: AddrRow[], main = false): { addresses: AddrBody[] } | { bad: number } {
  const seen = new Set<string>();
  const out: AddrBody[] = [];
  for (const [i, r] of rows.entries()) {
    let url = normAddress(r.url);
    if (url && (main || !r.tls)) url = url.replace(/^https:/, 'http:'); // Main's rows are http://name (the panel stores them so)
    const countries = r.scope === 'country' ? parseCountries(r.countries) : [];
    const key = url && main ? hostPart(url) : url ?? '';
    if (!url || seen.has(key) || !countries || (r.scope === 'country' && countries.length === 0) || (r.scope === 'reseller' && r.reseller_id == null)) return { bad: i };
    seen.add(key);
    out.push({ ...(r.id ? { id: r.id } : {}), url, enabled: r.enabled, reseller_id: r.scope === 'reseller' ? r.reseller_id : null, countries,
      tls: r.tls, panel: main && r.scope === 'all' && r.panel });
  }
  return { addresses: out };
}

/** The tone of an address's health on the page. */
export function addrTone(a: Pick<PlayAddress, 'enabled' | 'state'>): 'success' | 'warning' | 'danger' | 'neutral' {
  if (!a.enabled) return 'neutral';
  return a.state === 'ok' ? 'success' : a.state === 'failed' ? 'danger' : 'warning';
}

/** Moves item i by d places (–1 up, +1 down); the same list when it cannot move. */
export function move<T>(list: T[], i: number, d: -1 | 1): T[] {
  const j = i + d;
  if (i < 0 || i >= list.length || j < 0 || j >= list.length) return list;
  const out = [...list];
  [out[i], out[j]] = [out[j], out[i]];
  return out;
}
