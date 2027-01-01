// The dashboard's "Last 24 hours" and "Waiting for you": plain logic (scripts/daycard.test.mjs).

interface Point { t: string; viewers: number; tx_kbps: number }

/** The day in `slots` equal parts for a sparkline: the most viewers (main) and the average rate sent by all servers; null = no sample. */
export function daySeries(servers: { id: string; points: Point[] }[], since: string, slots = 48): { viewers: (number | null)[]; tx: (number | null)[] } {
  const start = new Date(since).getTime(), len = 86_400_000 / slots;
  const slot = (t: string) => Math.max(0, Math.min(slots - 1, Math.floor((new Date(t).getTime() - start) / len)));
  const viewers: (number | null)[] = Array(slots).fill(null);
  const sent = new Map<string, number>(); // all servers at one time
  for (const s of servers) {
    for (const p of s.points) {
      sent.set(p.t, (sent.get(p.t) ?? 0) + p.tx_kbps);
      if (s.id === 'main') { const i = slot(p.t); viewers[i] = Math.max(viewers[i] ?? 0, p.viewers); }
    }
  }
  const sum: number[] = Array(slots).fill(0), n: number[] = Array(slots).fill(0);
  for (const [t, v] of sent) { const i = slot(t); sum[i] += v; n[i]++; }
  return { viewers, tx: sum.map((v, i) => (n[i] ? v / n[i] : null)) };
}

/** The change to the day before in whole percent; null when there is nothing to compare with. */
export function changePct(now: number, before: number | undefined | null): number | null {
  if (!before || before <= 0) return null;
  return Math.round(((now - before) / before) * 100);
}

interface ProviderLike {
  id: number; name: string; enabled: boolean; max_connections: number; in_use: string[];
  account?: { exp_date: string | null; unlimited?: boolean } | null;
}
export interface Waiting { key: string; tone: 'danger' | 'warning' | 'info'; text: string; args: Record<string, string | number>; to: string }

const DAY = 86_400_000;

/** One entry for the one provider (its page), or for several (the list). */
function providerItem(list: ProviderLike[], key: string, tone: Waiting['tone'], args: (p: ProviderLike) => Record<string, string | number> = () => ({})): Waiting[] {
  if (list.length === 0) return [];
  if (list.length === 1) return [{ key, tone, text: `admin.wait_${key}_one`, args: { name: list[0].name, ...args(list[0]) }, to: `/providers/${list[0].id}` }];
  return [{ key, tone, text: `admin.wait_${key}`, args: { n: list.length }, to: '/providers' }];
}

/**
 * What waits for a person, the most urgent first, only what the account may open (`sees`). Technical problems
 * are not here: the banner above lists them.
 */
export function waitingWork(d: {
  providers?: ProviderLike[]; tickets?: number; inbox?: { requests?: number; reports?: number; orders?: number; due?: number };
}, sees: (path: string) => boolean, now = Date.now()): Waiting[] {
  const out: Waiting[] = [];
  const count = (key: string, tone: Waiting['tone'], n: number | undefined, to: string) => {
    if (n && n > 0 && sees(to.split('?')[0])) out.push({ key, tone, text: n === 1 ? `admin.wait_${key}_one` : `admin.wait_${key}`, args: { n }, to });
  };
  const on = sees('/providers') ? (d.providers ?? []).filter((p) => p.enabled) : [];
  const ends = (p: ProviderLike) => (p.account?.exp_date && !p.account.unlimited ? new Date(p.account.exp_date).getTime() - now : Infinity);
  out.push(...providerItem(on.filter((p) => ends(p) <= 0), 'prov_expired', 'danger'));
  out.push(...providerItem(on.filter((p) => ends(p) > 0 && ends(p) < 7 * DAY), 'prov_expiring', 'warning', (p) => ({ days: Math.max(1, Math.ceil(ends(p) / DAY)) })));
  out.push(...providerItem(on.filter((p) => p.max_connections > 0 && p.in_use.length >= p.max_connections), 'prov_full', 'warning', (p) => ({ max: p.max_connections })));
  count('orders', 'warning', d.inbox?.orders, '/orders');
  count('tickets', 'warning', d.tickets, '/tickets');
  count('reports', 'warning', d.inbox?.reports, '/reports');
  count('due', 'info', d.inbox?.due, '/lines?f=due');
  count('requests', 'info', d.inbox?.requests, '/requests');
  return out;
}
