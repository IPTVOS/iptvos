/** A number with a fixed count of decimals, written as in the page's language ("5.2", "5,2"). */
export const fixed = (n: number, d: number) => n.toLocaleString(locale, { minimumFractionDigits: d, maximumFractionDigits: d, useGrouping: false });

export function fmtBytes(n: number | undefined | null): string {
  if (!n) return '0 B';
  const units = ['B', 'KB', 'MB', 'GB', 'TB'];
  // below 1 byte (a rate's average, a chart's tick) and negatives: bytes, never units[-1]
  const i = Math.max(0, Math.min(units.length - 1, Math.floor(Math.log(Math.abs(n)) / Math.log(1024))));
  return `${fixed(n / 1024 ** i, i ? 1 : 0)} ${units[i]}`;
}

export const fmtRate = (n: number) => `${fmtBytes(n)}/s`;

/** A bitrate from kbit/s: "850 kbit/s", "5.2 Mbit/s", "1.3 Gbit/s"; "–" for none. */
/** Data sent, from GB as the statistics count it. */
export const fmtGB = (gb: number) => (gb >= 1000 ? `${fixed(gb / 1000, 1)} TB` : `${fixed(gb, gb < 10 ? 1 : 0)} GB`);

export function fmtKbps(k?: number | null): string {
  if (!k) return '–';
  if (k >= 1_000_000) return `${fixed(k / 1_000_000, 1)} Gbit/s`;
  if (k >= 1000) return `${fixed(k / 1000, k >= 100_000 ? 0 : 1)} Mbit/s`;
  return `${Math.round(k)} kbit/s`;
}

/** Megabit per second from bytes per second (host traffic counters). */
export const mbit = (bytesPerSec: number) => (bytesPerSec * 8) / 1_000_000;

/** A bitrate from bytes per second: "0.08 Mbit/s", "2.5 Mbit/s", "38 Mbit/s". */
export function fmtBitrate(bytesPerSec: number): string {
  const m = mbit(bytesPerSec);
  return `${fixed(m, m >= 10 ? 0 : m >= 1 ? 1 : 2)} Mbit/s`;
}

/** "63 %" of a whole; "–" when there is no whole. */
export const fmtShare = (n: number, of: number) => (of > 0 ? `${Math.round((n / of) * 100)} %` : '–');

/** The host (with port) of a URL, or fallback when it is none – the try/catch every server card carried. */
export function urlHost(u: string | null | undefined, fallback = ''): string {
  try { return new URL(u || '').host || fallback; } catch { return fallback; }
}

export function fmtPct(v: number | undefined | null): string {
  const n = v ?? 0;
  return `${fixed(n, n >= 10 ? 0 : 1)}%`;
}

// ---- one locale for the page ------------------------------------------------------------
// I18nProvider sets it to the page's language before it shows the texts of that language;
// `date`, `dateTime`, `money` and `fmtRelative` without a language use it. For numbers:
// n.toLocaleString(formatLocale()) – without an argument they would follow the browser.

let locale = 'en';
export function setFormatLocale(l: string) { locale = l; }
export const formatLocale = () => locale;

/** "Nov 18, 2026"; "–" for none. */
export function date(v?: string | null): string {
  return v ? new Date(v).toLocaleDateString(locale, { year: 'numeric', month: 'short', day: 'numeric' }) : '–';
}

/** "Nov 18, 2026, 14:05"; "–" for none. */
export function dateTime(v?: string | null): string {
  return v ? new Date(v).toLocaleString(locale, { year: 'numeric', month: 'short', day: 'numeric', hour: '2-digit', minute: '2-digit' }) : '–';
}

/** Prices from cents: "49 €", "12.50 $" – whole amounts without decimals. Pass the amount's currency. */
export function money(cents: number, currency = 'EUR'): string {
  return new Intl.NumberFormat(locale, { style: 'currency', currency, maximumFractionDigits: cents % 100 ? 2 : 0 }).format(cents / 100);
}

export function fmtDate(iso: string | null | undefined, lang: string): string {
  if (!iso) return '';
  return new Date(iso).toLocaleDateString(lang, { year: 'numeric', month: 'short', day: 'numeric' });
}

export function fmtTime(ms: number, lang: string, seconds = false): string {
  return new Date(ms).toLocaleTimeString(lang, { hour: '2-digit', minute: '2-digit', ...(seconds ? { second: '2-digit' } : {}) });
}

/** Relative time ("3 min ago", "in 5 days"); without a language: the page's (setFormatLocale). */
export function fmtRelative(iso: string | null | undefined, lang = locale): string {
  if (!iso) return '–';
  const diff = (new Date(iso).getTime() - Date.now()) / 1000;
  const abs = Math.abs(diff);
  const rtf = new Intl.RelativeTimeFormat(lang, { numeric: 'auto', style: 'short' });
  if (abs < 60) return rtf.format(Math.round(diff), 'second');
  if (abs < 3600) return rtf.format(Math.round(diff / 60), 'minute');
  if (abs < 86400) return rtf.format(Math.round(diff / 3600), 'hour');
  if (abs < 86400 * 45) return rtf.format(Math.round(diff / 86400), 'day');
  return rtf.format(Math.round(diff / (86400 * 30)), 'month');
}

export function fmtUptime(sec: number): string {
  const d = Math.floor(sec / 86400);
  const h = Math.floor((sec % 86400) / 3600);
  const m = Math.floor((sec % 3600) / 60);
  return d ? `${d}d ${h}h` : h ? `${h}h ${m}m` : `${m}m`;
}

/** Short client name from a User-Agent string. */
export function shortUA(ua: string): string {
  if (!ua) return '–';
  const m = ua.match(/(TiviMate|IPTV ?Smarters|VLC|Kodi|ExoPlayer|Lavf|Edg|OPR|Firefox|Chrome|Safari)[/ ]?([\d.]*)/i);
  return m ? `${m[1]}${m[2] ? ' ' + m[2].split('.')[0] : ''}` : ua.slice(0, 24);
}

export const isExpired = (exp: string | null) => !!exp && new Date(exp) < new Date();

/** An amount typed by the staff: "1.234,50", "1,234.50", "100,00" or "100" – the last separator is the decimal one. */
export function parseAmount(raw: string): number | null {
  const v = raw.trim();
  if (!v) return null;
  const lastDot = v.lastIndexOf('.'), lastComma = v.lastIndexOf(',');
  const dec = Math.max(lastDot, lastComma);
  const intPart = (dec >= 0 ? v.slice(0, dec) : v).replace(/[^0-9]/g, '');
  const fracPart = dec >= 0 ? v.slice(dec + 1).replace(/[^0-9]/g, '') : '';
  if (dec >= 0 && fracPart.length > 2) return null;
  const n = Number(`${intPart || '0'}.${fracPart || '0'}`);
  return Number.isNaN(n) ? null : Math.round(n * 100);
}
/** Cents as the page's language writes them: 1.234,50 (de, tr) or 1,234.50 (en). */
export const fmtAmount = (cents: number, locale: string) => new Intl.NumberFormat(locale, { minimumFractionDigits: 2, maximumFractionDigits: 2 }).format(cents / 100);
