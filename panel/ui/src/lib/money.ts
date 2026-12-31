// Money in the panel is stored in cents.

/** "12,50 €" in the UI language. */
export function fmtMoney(cents: number, currency: string, lang: string): string {
  try {
    return new Intl.NumberFormat(lang, { style: 'currency', currency }).format(cents / 100);
  } catch {
    return `${(cents / 100).toFixed(2)} ${currency}`;
  }
}

/** Sums of several currencies: "€30.00 · $12.00" ("" for none); they cannot be added up. */
export interface MoneySum { currency: string; cents: number }
export const fmtMoneySums = (sums: MoneySum[], lang: string): string => sums.map((s) => fmtMoney(s.cents, s.currency, lang)).join(' · ');

/** Adds lists of sums per currency, the largest first. */
export function addMoneySums(lists: MoneySum[][]): MoneySum[] {
  const by = new Map<string, number>();
  for (const s of lists.flat()) by.set(s.currency, (by.get(s.currency) ?? 0) + s.cents);
  return [...by].map(([currency, cents]) => ({ currency, cents })).sort((a, b) => b.cents - a.cents);
}

/** Parses "12,50" or "12.50" into cents (NaN when invalid). */
export function parseMoney(s: string): number {
  const t = s.trim().replace(/\s/g, '').replace(',', '.');
  if (!/^\d+(\.\d{0,2})?$/.test(t)) return NaN;
  return Math.round(parseFloat(t) * 100);
}

/** A price field: 0 when it is empty, NaN when it is no amount (never 0: that would save a price nobody typed). */
export const priceOf = (s: string): number => (s.trim() ? parseMoney(s) : 0);

/** Cents as an input value ("12.50", "" for 0). */
export const centsInput = (cents: number) => (cents ? (cents / 100).toFixed(2) : '');

/**
 * Rounds a converted amount (cents) to a shop price, exactly as the server
 * does (store.RoundPrice): none | 00 = full unit | 49_99 = nearest .49/.99 |
 * 90 | 99. Amounts under one unit stay as they are.
 */
export function roundPrice(cents: number, mode: string): number {
  if (cents < 100) return cents;
  const unit = Math.floor(cents / 100), rest = cents % 100;
  switch (mode) {
    case '00': return (rest >= 50 ? unit + 1 : unit) * 100;
    case '49_99': return rest < 25 ? unit * 100 - 1 : rest < 75 ? unit * 100 + 49 : unit * 100 + 99;
    case '90': return rest < 40 ? unit * 100 - 10 : unit * 100 + 90;
    case '99': return rest < 50 ? unit * 100 - 1 : unit * 100 + 99;
  }
  return cents;
}

/** A base price in another currency: times the operator's rate, rounded to a shop price. */
export const convertPrice = (cents: number, rate: number, mode: string) => roundPrice(Math.round(cents * rate), mode);
