// Credits have one decimal place (panel/internal/credit, the owner's decision of 19 Dec 2026:
// "at least 0.1 credit"). The API sends and takes them as JSON numbers in credits (2.5); the
// page reads what people type ("2.5" or "2,5"), refuses a second decimal place instead of
// rounding it, and adds or subtracts in tenths so that no float noise (0.30000000000000004)
// reaches the screen or a request.

/** The smallest price: 0.1 credit. */
export const MIN_CREDITS = 0.1;

/** The largest amount the panel takes (internal/credit Max: one billion credits). */
export const MAX_CREDITS = 1_000_000_000;

/**
 * Credits as typed, read as the panel's credit.Parse reads them: "2.5", "2,5", "3", "2.50", ".5", "-1.5", "+2"
 * → the number; null when empty, not a number, past MAX_CREDITS or with a second decimal place that is not 0
 * ("2.55" is refused, never rounded; "2.50" is 2.5).
 */
export function parseCredits(raw: string): number | null {
  const s = raw.trim().replace(',', '.');
  const m = /^([-+]?)(\d*)(?:\.(\d)0*)?$/.exec(s);
  if (!m || (m[2] === '' && m[3] === undefined) || (s.includes('.') && m[3] === undefined)) return null;
  const whole = m[2] === '' ? 0 : Number(m[2]);
  if (!Number.isSafeInteger(whole) || whole > MAX_CREDITS) return null;
  const tenths = whole * 10 + (m[3] === undefined ? 0 : Number(m[3]));
  return (m[1] === '-' ? -tenths : tenths) / 10 || 0;
}

/**
 * A credit field's text: its value (clamped to min/max; an empty field is `fallback`, else 0) or null when the
 * text is no amount of credits – the field is then marked invalid and keeps its value as it was.
 */
export function creditField(text: string, opts: { min?: number; max?: number; fallback?: number } = {}): number | null {
  let n: number | null = text.trim() === '' ? (opts.fallback ?? 0) : parseCredits(text);
  if (n === null) return null;
  if (opts.min !== undefined) n = Math.max(opts.min, n);
  if (opts.max !== undefined) n = Math.min(opts.max, n);
  return n;
}

/** n rounded to one decimal place (for values the page computed itself). */
export const roundCredits = (n: number) => Math.round(n * 10) / 10 || 0;

/** a + b without float noise. */
export const addCredits = (a: number, b: number) => (Math.round(a * 10) + Math.round(b * 10)) / 10;

/** a − b without float noise. */
export const subCredits = (a: number, b: number) => (Math.round(a * 10) - Math.round(b * 10)) / 10;

/** Credits as the page's language writes them: "2.5" / "2,5", "3", "1,234.5". */
export const fmtCredits = (n: number, lang?: string) =>
  new Intl.NumberFormat(lang, { maximumFractionDigits: 1 }).format(roundCredits(n));
