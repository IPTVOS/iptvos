import { useEffect, useRef, useState } from 'react';
import { ChevronRight, Coins, RefreshCw } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { useCurrencies, useCurrencyAction, useSaveCurrencies } from '../lib/queries';
import { fmtDate, fmtTime, fixed } from '../lib/format';
import { centsInput, convertPrice, fmtMoney, parseMoney, roundPrice } from '../lib/money';
import { Alert, Button, Card, CardBody, CardHeader, Field, Input, Select, useConfirm, useToast } from '../components/ui';
import type { Currencies } from '../lib/types';

/** "1.08" or "1,08" as a rate (NaN when it is not a positive number). */
const parseRate = (s: string): number => {
  const v = Number(s.trim().replace(',', '.'));
  return Number.isFinite(v) && v > 0 ? v : NaN;
};

/** The currencies card's values as typed (rates and percentages as text). */
export interface CurrencyForm {
  rates: Record<string, string>; round: string;
  live: Record<string, { live: boolean; markup: string }>; maxMove: string; every: number;
  /** "not offered" picked, or nothing typed yet: the rate field stays away */
  off: Record<string, boolean>;
}

const pctText = (v: number | undefined) => (v ? String(v) : '');

const currencyForm = (d: Currencies): CurrencyForm => {
  const others = d.currencies.filter((c) => c !== d.base);
  const lv = d.live?.currencies ?? {};
  return {
    // a live currency's box keeps the rate in use: switched back to manual, it stays as it was
    rates: Object.fromEntries(others.map((c) => [c, d.fx[c] ? String(d.fx[c]) : ''])),
    round: d.price_round || '99',
    live: Object.fromEntries(others.map((c) => [c, { live: !!lv[c]?.live, markup: pctText(lv[c]?.markup_pct) }])),
    maxMove: pctText(d.live?.max_move_pct),
    every: d.every_hours,
    off: Object.fromEntries(others.map((c) => [c, !lv[c]?.live && !d.fx[c]])),
  };
};

/** "2", "2,5" or "" (= 0) as a percentage (NaN when it is not a number). */
const parsePct = (s: string): number => {
  const raw = s.trim().replace(',', '.');
  if (!raw) return 0;
  const v = Number(raw);
  return Number.isFinite(v) ? v : NaN;
};

/**
 * The currencies card as part of a page's form: what was typed, how many
 * changes there are against the saved setup, and the request that saves
 * them (an error message when a rate is not a number).
 */
export function useCurrencyForm(enabled = true) {
  const cur = useCurrencies(enabled);
  const save = useSaveCurrencies();
  const d = cur.data;
  const [v, setV] = useState<CurrencyForm | null>(null);
  useEffect(() => { if (d) setV(currencyForm(d)); }, [d]);
  const base = d ? currencyForm(d) : null;
  const changes = !v || !base ? 0
    : Object.keys(base.rates).filter((c) => {
      const was = base.live[c], now = v.live[c] ?? was;
      if (v.off[c] !== base.off[c]) return true;
      return now.live !== was.live || (now.live && now.markup.trim() !== was.markup) || (!now.live && (v.rates[c] ?? '').trim() !== base.rates[c]);
    }).length + Number(v.round !== base.round) + Number(v.maxMove.trim() !== base.maxMove) + Number(v.every !== base.every);
  const submit = async (t: (k: string, a?: Record<string, string | number>) => string) => {
    if (!d || !v || changes === 0) return;
    const fx: Record<string, number> = {};
    const live: Record<string, { live: boolean; markup_pct: number }> = {};
    for (const c of d.currencies.filter((x) => x !== d.base)) {
      const l = v.live[c] ?? { live: false, markup: '' };
      const markup = parsePct(l.markup);
      if (Number.isNaN(markup) || markup < -50 || markup > 100) throw new Error(t('admin.fx_markup_invalid', { currency: c }));
      live[c] = { live: l.live, markup_pct: markup };
      const raw = v.off[c] ? '' : (v.rates[c] ?? '').trim();
      if (!raw && !l.live && !v.off[c]) throw new Error(t('admin.sfb_rate_invalid', { currency: c }));
      if (!raw) continue; // not offered (an automatic currency: until its first rate)
      const r = parseRate(raw);
      if (Number.isNaN(r)) {
        if (l.live) continue;
        throw new Error(t('admin.sfb_rate_invalid', { currency: c }));
      }
      fx[c] = r;
    }
    const move = parsePct(v.maxMove);
    if (Number.isNaN(move) || (move !== 0 && (move < 0.5 || move > 50))) throw new Error(t('admin.fx_move_invalid'));
    await save.mutateAsync({ base: d.base, fx, price_round: v.round, live, max_move_pct: move, every_hours: v.every });
  };
  return { data: d, value: v, setValue: setV, changes, reset: () => base && setV(base), submit, saving: save.isPending };
}

/**
 * Shop & payment › Payment setup: the currencies storefronts can sell in
 * besides the main currency. Per currency a rate the panel reads from
 * Frankfurter every 12 or 24 hours (Automatic, with a markup), one typed by
 * hand (Manual), or none (Not offered); and how converted prices are rounded. The card has no save of its
 * own: its changes are the page's (one save bar).
 */
export function CurrenciesCard({ form }: { form: ReturnType<typeof useCurrencyForm> }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const action = useCurrencyAction();
  const toast = useToast();
  const confirm = useConfirm();
  const { data: d, value: v, setValue } = form;
  // Settings › Shop & Payment leads here (#currencies); the card comes with its data, after the browser looked for it
  const top = useRef<HTMLDivElement>(null);
  const shown = !!d && !!v;
  useEffect(() => { if (shown && window.location.hash === '#currencies') top.current?.scrollIntoView({ block: 'start' }); }, [shown]);
  if (!d || !v) return null;
  const others = d.currencies.filter((c) => c !== d.base);
  const lv = d.live?.currencies ?? {};
  const savedLive = others.some((c) => lv[c]?.live);
  const anyLive = others.some((c) => v.live[c]?.live);
  const setRate = (c: string, raw: string) => setValue({ ...v, rates: { ...v.rates, [c]: raw } });
  const setLive = (c: string, x: Partial<CurrencyForm['live'][string]>) => setValue({ ...v, live: { ...v.live, [c]: { ...(v.live[c] ?? { live: false, markup: '' }), ...x } } });
  const run = (a: Parameters<typeof action.mutateAsync>[0]) => action.mutateAsync(a).catch((e) => toast((e as Error).message, 'error'));
  const setMode = (c: string, m: string) => setValue({ ...v, off: { ...v.off, [c]: m === 'off' }, live: { ...v.live, [c]: { ...(v.live[c] ?? { markup: '' }), live: m === 'live' } } });
  const setMain = async (c: string) => {
    if (await confirm({ title: t('admin.fx_main_title', { currency: c }), description: t('admin.fx_main_confirm', { from: d.base, to: c }), confirmLabel: t('admin.fx_main_do', { currency: c }), cancelLabel: t('admin.cancel'), danger: true })) void run({ action: 'main', currency: c });
  };
  const mains = d.currencies.includes(d.base) ? d.currencies : [d.base, ...d.currencies]; // an older setup could have any code
  const sample = 999; // what a typical plan price becomes in each currency
  return (
    <div ref={top} id="currencies" className="scroll-mt-20">
    <Card>
      <CardHeader icon={<Coins />} accent="teal" title={t('admin.sfb_currencies')} description={t('admin.sfb_currencies_sub', { base: d.base })}
        actions={canWrite && savedLive && (
          <Button size="sm" icon={<RefreshCw />} loading={action.isPending && action.variables?.action === 'refresh'} onClick={() => run({ action: 'refresh' })}>{t('admin.fx_refresh')}</Button>
        )} />
      <CardBody className="space-y-4">
        {d.live?.error && savedLive && <Alert tone="warning" title={t('admin.fx_failed')}>{t('admin.fx_failed_desc', { error: d.live.error })}</Alert>}
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.fx_main')} hint={t(form.changes > 0 ? 'admin.fx_main_dirty' : 'admin.fx_main_hint')}>
            {(id) => (
              <Select id={id} value={d.base} disabled={!canWrite || action.isPending || form.changes > 0} onChange={(e) => void setMain(e.target.value)}>
                {mains.map((c) => <option key={c} value={c}>{c}</option>)}
              </Select>
            )}
          </Field>
          <Field label={t('admin.fx_every')} hint={d.live?.checked_at && savedLive ? t('admin.fx_checked', { time: `${fmtDate(d.live.checked_at, lang)}, ${fmtTime(Date.parse(d.live.checked_at), lang)}` }) : t('admin.fx_every_hint')}>
            {(id) => (
              <Select id={id} value={v.every} disabled={!canWrite || !anyLive} onChange={(e) => setValue({ ...v, every: Number(e.target.value) })}>
                {d.hours.map((h) => <option key={h} value={h}>{t('admin.fx_every_n', { n: h })}</option>)}
              </Select>
            )}
          </Field>
        </div>
        <div className="grid gap-3 lg:grid-cols-2">
          {others.map((c) => {
            const l = v.live[c] ?? { live: false, markup: '' };
            const st = lv[c];
            const mode = l.live ? 'live' : v.off[c] ? 'off' : 'manual';
            const raw = v.rates[c] ?? '';
            const markup = parsePct(l.markup);
            // the rate in use: live = the last fetched rate with the markup typed now
            const rate = l.live ? (st?.rate ? st.rate * (1 + (Number.isNaN(markup) ? 0 : markup) / 100) : NaN) : parseRate(raw);
            return (
              <div key={c} className="space-y-1.5 rounded-lg border border-border px-4 py-3">
                <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
                  <span className="w-10 text-sm font-semibold text-text">{c}</span>
                  <Select aria-label={t('admin.fx_mode_for', { currency: c })} value={mode} disabled={!canWrite} className="w-40!"
                    onChange={(e) => setMode(c, e.target.value)}>
                    <option value="live">{t('admin.fx_live')}</option>
                    <option value="manual">{t('admin.fx_manual')}</option>
                    <option value="off">{t('admin.fx_off')}</option>
                  </Select>
                  {mode === 'off' ? null : l.live ? (
                    <span className="flex items-center gap-2">
                      <span className="text-sm text-text-2" aria-hidden>{t('admin.fx_markup')}</span>
                      <Input aria-label={t('admin.fx_markup_for', { currency: c })} inputMode="decimal" value={l.markup} disabled={!canWrite} placeholder="0" className="tabular w-28!"
                        onChange={(e) => setLive(c, { markup: e.target.value })} trailing={<span className="pr-2 text-xs text-muted">%</span>} />
                    </span>
                  ) : (
                    <span className="flex items-center gap-2">
                      <span className="text-sm text-text-2 tabular" aria-hidden>1 {d.base} =</span>
                      <Input aria-label={t('admin.fx_rate_for', { base: d.base, currency: c })} inputMode="decimal" value={raw} disabled={!canWrite} placeholder="–" className="tabular w-28!"
                        onChange={(e) => setRate(c, e.target.value)} />
                    </span>
                  )}
                  {mode !== 'off' && <span className="text-xs text-muted tabular">
                    {!l.live && raw.trim() === '' ? t('admin.fx_type_rate')
                      : l.live && !st?.rate ? t('admin.fx_first_on_save')
                        : Number.isNaN(rate) ? t('admin.sfb_rate_invalid', { currency: c })
                          : `1 ${d.base} = ${fixed(rate, 4)} ${c} · ${fmtMoney(sample, d.base, lang)} → ${fmtMoney(convertPrice(sample, rate, v.round), c, lang)}`}
                  </span>}
                </div>
                {l.live && st?.rate && (
                  <p className="text-xs text-muted tabular">
                    {t('admin.fx_rate_line', { rate: st.rate, date: st.date ? fmtDate(st.date, lang) : '–' })}
                    {st.failed && <span className="text-warning"> · {t('admin.fx_cur_failed')}</span>}
                  </p>
                )}
                {l.live && st?.held && (
                  <Alert tone="warning" action={canWrite && (
                    <Button size="sm" loading={action.isPending && action.variables?.action === 'confirm'} onClick={() => run({ action: 'confirm', currency: c })}>{t('admin.fx_take')}</Button>
                  )}>
                    {t('admin.fx_held', { currency: c, rate: st.held.rate, pct: st.held.move_pct, date: fmtDate(st.held.date, lang), old: st.rate ?? '–' })}
                  </Alert>
                )}
              </div>
            );
          })}
        </div>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.sfb_round')} hint={t('admin.sfb_round_hint', { from: fixed(12.37, 2), to: fixed(roundPrice(1237, v.round) / 100, 2) })}>
            {(id) => (
              <Select id={id} value={v.round} disabled={!canWrite} onChange={(e) => setValue({ ...v, round: e.target.value })}>
                {d.rounds.map((m) => <option key={m} value={m}>{t(`admin.sfb_round_${m}`)}</option>)}
              </Select>
            )}
          </Field>
          {anyLive && (
            <Field label={t('admin.fx_max_move')} hint={t('admin.fx_max_move_hint', { n: d.max_move_default })}>
              {(id) => <div className="w-28"><Input id={id} inputMode="decimal" value={v.maxMove} disabled={!canWrite} placeholder={String(d.max_move_default)} className="tabular"
                onChange={(e) => setValue({ ...v, maxMove: e.target.value })} trailing={<span className="pr-2 text-xs text-muted">%</span>} /></div>}
            </Field>
          )}
        </div>
        <p className="text-[13px] text-muted">{t('admin.sfb_currencies_note')}</p>
        {anyLive && <p className="text-[13px] text-muted">{t('admin.fx_privacy')} <a href="https://frankfurter.dev" target="_blank" rel="noopener noreferrer" className="font-medium text-primary underline">frankfurter.dev</a></p>}
      </CardBody>
    </Card>
    </div>
  );
}

/** Prices per currency as form values ({"USD": 1600} -> {"USD": "16.00"}). */
export const pricesInput = (m?: Record<string, number> | null): Record<string, string> =>
  Object.fromEntries(Object.entries(m ?? {}).filter(([, v]) => v > 0).map(([c, v]) => [c, centsInput(v)]));

/** The form values back as cents; empty entries are left out, null when one is not an amount. */
export function pricesValue(m: Record<string, string>): Record<string, number> | null {
  const out: Record<string, number> = {};
  for (const [c, raw] of Object.entries(m)) {
    if (!raw.trim()) continue;
    const v = parseMoney(raw);
    if (Number.isNaN(v) || v < 0) return null;
    if (v > 0) out[c] = v;
  }
  return out;
}

/**
 * A package form's prices beyond the base price: an exact price per further
 * currency (empty = the base price times the rate, rounded) and – line
 * packages – the lowest price a reseller may ask in its own storefronts.
 * The further currencies show once the operator has set a rate for one.
 */
export function CurrencyPrices({ base, baseCents, prices, onPrices, minPrices, onMinPrices }: {
  base: string; baseCents: number;
  prices: Record<string, string>; onPrices: (v: Record<string, string>) => void;
  /** Line packages only. */
  minPrices?: Record<string, string>; onMinPrices?: (v: Record<string, string>) => void;
}) {
  const { t, lang } = useI18n();
  const d = useCurrencies().data;
  const offered = d ? d.currencies.filter((c) => c !== d.base && d.fx[c] > 0) : [];
  const withMin = !!minPrices && !!onMinPrices;
  const [open, setOpen] = useState(() => Object.values(prices).some((v) => v.trim()) || Object.entries(minPrices ?? {}).some(([c, v]) => c !== base && v.trim()));
  const baseMin = withMin ? parseMoney(minPrices[base] ?? '') : NaN;
  return (
    <>
      {withMin && (
        <Field label={t('admin.sfb_min_price', { currency: base })} hint={t('admin.sfb_min_price_hint')}>
          {(id) => <Input id={id} inputMode="decimal" value={minPrices[base] ?? ''} onChange={(e) => onMinPrices({ ...minPrices, [base]: e.target.value })} placeholder="–" className="tabular w-32!" />}
        </Field>
      )}
      {d && offered.length > 0 && (
        <details className="group rounded-lg border border-border px-4 py-3" open={open} onToggle={(e) => setOpen(e.currentTarget.open)}>
          <summary className="flex cursor-pointer list-none items-center gap-1.5 text-xs font-semibold tracking-wide text-muted uppercase select-none">
            <ChevronRight className="size-3.5 transition-transform group-open:rotate-90" />{t('admin.sfb_other_currencies')}
          </summary>
          <div className="space-y-4 pt-3">
            <p className="text-[13px] text-muted">{t('admin.sfb_other_currencies_hint')}</p>
            {offered.map((c) => {
              const conv = baseCents > 0 ? convertPrice(baseCents, d.fx[c], d.price_round) : 0;
              const minConv = baseMin > 0 ? Math.round(baseMin * d.fx[c]) : 0;
              return (
                <div key={c} className={withMin ? 'grid grid-cols-2 gap-4' : undefined}>
                  <Field label={t('admin.price_money', { currency: c })} hint={conv > 0 ? t('admin.sfb_price_converted', { price: fmtMoney(conv, c, lang) }) : undefined}>
                    {(id) => <Input id={id} inputMode="decimal" value={prices[c] ?? ''} onChange={(e) => onPrices({ ...prices, [c]: e.target.value })} placeholder={conv > 0 ? centsInput(conv) : '–'} className="tabular" />}
                  </Field>
                  {withMin && (
                    <Field label={t('admin.sfb_min_price', { currency: c })} hint={minConv > 0 ? t('admin.sfb_price_converted', { price: fmtMoney(minConv, c, lang) }) : undefined}>
                      {(id) => <Input id={id} inputMode="decimal" value={minPrices[c] ?? ''} onChange={(e) => onMinPrices({ ...minPrices, [c]: e.target.value })} placeholder={minConv > 0 ? centsInput(minConv) : '–'} className="tabular" />}
                    </Field>
                  )}
                </div>
              );
            })}
          </div>
        </details>
      )}
    </>
  );
}
