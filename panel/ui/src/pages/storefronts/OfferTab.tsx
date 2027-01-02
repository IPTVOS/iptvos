import { useState } from 'react';
import { Link } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { Boxes, CalendarRange, CreditCard, Gift, Percent, Puzzle, Radio, RotateCcw, Tags } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { centsInput, fmtMoney, parseMoney } from '../../lib/money';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Checkbox, EmptyState, Field, Input, NumberInput, MultiSelect, Skeleton, Switch } from '../../components/ui';
import { sfApi, type OfferAddon, type OfferPackage, type OfferPeriod, type OfferRestream } from './api';
import type { EditorApi } from './shared';

// Offer: which packages (line and restream), periods, categories and trials
// the storefront sells and at what price. Every package is sold for the
// periods picked here – 1 to 12 months and 2 years –, each at its own price
// or the automatic one (the package's price for its own term scaled to the
// period; restream: the monthly price less the package's discount for the
// period). The operator's storefronts change the panel's prices by a
// percentage; a reseller's never go under the operator's minimum and pay the
// package's credits for the period on every sale.

type Kind = 'line' | 'restream';

/** A period's name: "3 months", "2 years", "45 days" (0 = the package's own term of days). */
export function periodLabel(t: (k: string, v?: Record<string, string | number>) => string, months: number, days = 0): string {
  if (months === 0) return t('admin.n_days', { n: days });
  if (months === 24) return t('admin.n_years', { n: 2 });
  return months === 1 ? t('admin.sf_period_month') : t('admin.n_months', { n: months });
}

export function OfferTab({ ed }: { ed: EditorApi }) {
  const { t, lang } = useI18n();
  const { sf, ro, own } = ed;
  const q = useQuery({ queryKey: ['storefront-offer', sf.id], queryFn: () => sfApi.offer(sf.id) });
  const [open, setOpen] = useState<string | null>(null);
  const o = q.data;
  const cur = o?.currency || sf.currency;
  const money = (c: number) => fmtMoney(c, cur, lang);
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!o) return <Skeleton className="h-80" />;

  const packages = o.packages ?? [];
  const all = sf.package_ids.length === 0;
  const sells = (p: OfferPackage) => (all ? p.in_shop || p.sold : sf.package_ids.includes(p.id));
  const toggle = (p: OfferPackage, v: boolean) => {
    const ids = all ? packages.filter(sells).map((x) => x.id) : sf.package_ids;
    ed.patch({ package_ids: v ? [...new Set([...ids, p.id])] : ids.filter((x) => x !== p.id) });
  };
  const restream = o.restream ?? [];
  const allRs = sf.restream_package_ids.length === 0;
  const sellsRs = (p: OfferRestream) => (allRs ? p.in_shop : sf.restream_package_ids.includes(p.id));
  const toggleRs = (p: OfferRestream, v: boolean) => {
    const ids = allRs ? restream.filter(sellsRs).map((x) => x.id) : sf.restream_package_ids;
    ed.patch({ restream_package_ids: v ? [...new Set([...ids, p.id])] : ids.filter((x) => x !== p.id) });
  };
  const adjusted = (c: number) => Math.round((c * (100 + sf.price_adjust_pct)) / 100);
  const example = packages.find((p) => sells(p) && p.operator_cents > 0);
  const methods = sf.pay_methods ?? [];
  const ipDays = sf.options.trial?.ip_days ?? 0;
  const head = 'px-3 py-2 font-medium';

  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<Boxes />} title={t('admin.sf_offer_packages')} description={t(own ? 'admin.sf_offer_packages_sub_reseller' : 'admin.sf_offer_packages_sub', { currency: cur })} />
        <CardBody className="border-b border-border">
          <Switch checked={all} disabled={ro} label={t('admin.sf_offer_all')} description={t('admin.sf_offer_all_hint')}
            onChange={(v) => ed.patch({ package_ids: v ? [] : packages.filter(sells).map((p) => p.id) })} />
        </CardBody>
        {packages.length === 0
          ? <EmptyState icon={<Boxes />} title={t('admin.sf_offer_none')} description={t('admin.sf_offer_none_desc')} />
          : (
            <div className="relative overflow-x-auto">
              <table className="w-full text-sm">
                <thead className="bg-surface-2 text-left text-xs text-muted">
                  <tr>
                    <th className="w-10 px-3 py-2" />
                    <th className={head}>{t('admin.col_package')}</th>
                    {own ? <>
                      <th className={`${head} text-right`}>{t('admin.sf_offer_credits')}</th>
                      <th className={`${head} text-right`}>{t('admin.sf_offer_min')}</th>
                    </> : <th className={`${head} text-right`}>{t('admin.sf_offer_panel_price')}</th>}
                    <th className={head}>{t('admin.sf_offer_periods')}</th>
                    <th className="w-px px-3 py-2"><span className="sr-only">{t('admin.actions')}</span></th>
                  </tr>
                </thead>
                <tbody className="divide-y divide-border">
                  {packages.map((p) => {
                    const on = sells(p);
                    const key = `line:${p.id}`;
                    return (
                      <PackageRows key={p.id} open={open === key} onOpen={() => setOpen(open === key ? null : key)} on={on} cols={own ? 6 : 5}
                        lead={<>
                          <td className="px-3 py-2 align-top"><Checkbox checked={on} disabled={ro || all} onChange={(v) => toggle(p, v)} /></td>
                          <td className="min-w-40 px-3 py-2 align-top">
                            <span className="font-medium text-text">{p.name}</span>
                            <span className="block text-xs text-muted">{t('admin.sf_offer_pkg_meta', { days: p.duration_days, conns: p.max_connections })}{!p.in_shop && <> · {t('admin.sf_offer_not_in_shop')}</>}</span>
                          </td>
                          {own ? <>
                            <td className="tabular px-3 py-2 text-right align-top">{p.credits}</td>
                            <td className="tabular px-3 py-2 text-right align-top">{p.min_cents > 0 ? money(p.min_cents) : '–'}</td>
                          </> : <td className="tabular px-3 py-2 text-right align-top">{p.operator_cents > 0 ? money(p.operator_cents) : '–'}</td>}
                        </>}
                        summary={<PeriodSummary ed={ed} kind="line" id={p.id} rows={p.periods ?? []} days={p.duration_days} currency={cur} on={on} />}
                        editor={<PeriodEditor ed={ed} kind="line" id={p.id} name={p.name} rows={p.periods ?? []} days={p.duration_days} currency={cur} />} />
                    );
                  })}
                </tbody>
              </table>
            </div>
          )}
        <CardBody className="border-t border-border text-[13px] text-muted">{t(own ? 'admin.sf_offer_credits_hint' : 'admin.sf_offer_periods_hint')}</CardBody>
      </Card>

      {(o.line_addons ?? []).length > 0 && (
        <Card>
          <CardHeader icon={<Puzzle />} title={t('admin.sf_offer_addons')} description={t(own ? 'admin.sf_offer_addons_sub_reseller' : 'admin.sf_offer_addons_sub', { currency: cur })} />
          <div className="relative overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="bg-surface-2 text-left text-xs text-muted">
                <tr>
                  <th className={head}>{t('admin.sf_offer_addon')}</th>
                  {own && <th className={`${head} text-right`}>{t('admin.sf_offer_addon_credits')}</th>}
                  {own && <th className={`${head} text-right`}>{t('admin.sf_offer_min')}</th>}
                  <th className={`${head} text-right`}>{t('admin.sf_offer_panel_price')}</th>
                  <th className={head}>{t('admin.sf_offer_addon_own')}</th>
                  <th className={`${head} text-right`}>{t('admin.sf_offer_addon_here')}</th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {(o.line_addons ?? []).map((a) => <AddonRow key={a.id} ed={ed} a={a} currency={cur} own={own} />)}
              </tbody>
            </table>
          </div>
        </Card>
      )}

      {!own && restream.length > 0 && (
        <Card>
          <CardHeader icon={<Radio />} title={t('admin.sf_offer_restream')} description={t('admin.sf_offer_restream_sub', { currency: cur })} />
          <CardBody className="border-b border-border">
            <Switch checked={allRs} disabled={ro} label={t('admin.sf_offer_restream_all')} description={t('admin.sf_offer_all_hint')}
              onChange={(v) => ed.patch({ restream_package_ids: v ? [] : restream.filter(sellsRs).map((p) => p.id) })} />
          </CardBody>
          <div className="relative overflow-x-auto">
            <table className="w-full text-sm">
              <thead className="bg-surface-2 text-left text-xs text-muted">
                <tr>
                  <th className="w-10 px-3 py-2" />
                  <th className={head}>{t('admin.col_package')}</th>
                  <th className={`${head} text-right`}>{t('admin.sf_offer_monthly')}</th>
                  <th className={head}>{t('admin.sf_offer_periods')}</th>
                  <th className="w-px px-3 py-2"><span className="sr-only">{t('admin.actions')}</span></th>
                </tr>
              </thead>
              <tbody className="divide-y divide-border">
                {restream.map((p) => {
                  const on = sellsRs(p);
                  const key = `restream:${p.id}`;
                  return (
                    <PackageRows key={p.id} open={open === key} onOpen={p.trial_days > 0 ? undefined : () => setOpen(open === key ? null : key)} on={on} cols={5}
                      lead={<>
                        <td className="px-3 py-2 align-top"><Checkbox checked={on} disabled={ro || allRs} onChange={(v) => toggleRs(p, v)} /></td>
                        <td className="min-w-40 px-3 py-2 align-top">
                          <span className="font-medium text-text">{p.name}</span>
                          <span className="block text-xs text-muted">{t(p.kind === 'vod' ? 'admin.restream_kind_vod' : 'admin.restream_kind_live')} · {t('admin.sf_offer_conns', { n: p.max_connections })}{!p.in_shop && <> · {t('admin.sf_offer_not_in_shop')}</>}</span>
                        </td>
                        <td className="tabular px-3 py-2 text-right align-top">{p.price_cents > 0 ? money(p.price_cents) : '–'}</td>
                      </>}
                      summary={p.trial_days > 0
                        ? <span className="text-xs text-muted">{t('admin.sf_offer_rs_trial', { n: p.trial_days })}</span>
                        : <PeriodSummary ed={ed} kind="restream" id={p.id} rows={p.periods ?? []} currency={cur} on={on} />}
                      editor={<PeriodEditor ed={ed} kind="restream" id={p.id} name={p.name} rows={p.periods ?? []} currency={cur} discounts={p.discounts ?? {}} />} />
                  );
                })}
              </tbody>
            </table>
          </div>
          <CardBody className="border-t border-border text-[13px] text-muted">
            {t('admin.sf_offer_restream_hint2')} <Link to="/packages?tab=restream" className="font-medium text-primary underline">{t('admin.restream_title')}</Link>
          </CardBody>
        </Card>
      )}

      {!own && (
        <Card>
          <CardHeader icon={<Percent />} title={t('admin.sf_offer_adjust')} description={t('admin.sf_offer_adjust_sub')} />
          <CardBody className="flex flex-wrap items-end gap-x-6 gap-y-3">
            <Field label={t('admin.sf_offer_adjust_pct')} hint={t('admin.sf_offer_adjust_hint')}>
              {(id) => <NumberInput id={id} min={-90} max={500} step={1} integer disabled={ro} className="w-28" value={sf.price_adjust_pct}
                onChange={(v) => ed.patch({ price_adjust_pct: v })} trailing={<span className="pr-2 text-sm text-muted">%</span>} />}
            </Field>
            {example && (
              <p className="pb-6 text-sm text-text-2" aria-live="polite">
                {t('admin.sf_offer_adjust_example', { name: example.name, from: money(example.operator_cents), to: money(adjusted(example.operator_cents)) })}
              </p>
            )}
          </CardBody>
        </Card>
      )}

      <Card>
        <CardHeader icon={<Gift />} title={t('admin.sf_offer_trials')} description={t('admin.sf_offer_trial_sub')} />
        <CardBody className="space-y-5">
          <Field label={t('admin.sf_offer_trial_packages')} hint={t('admin.sf_offer_trials_hint')}>
            {() => <MultiSelect disabled={ro} options={(o.trials ?? []).map((c) => ({ id: c.id, label: c.name }))} value={sf.trial_package_ids} onChange={(ids) => ed.patch({ trial_package_ids: ids })} placeholder={t('admin.sf_offer_trials_none')} />}
          </Field>
          {(o.trials ?? []).length === 0 && <p className="text-[13px] text-muted">{t('admin.trial_no_package')}</p>}
          {sf.trial_package_ids.length > 0 && (
            <Field label={t('admin.sf_offer_trial_ip')} hint={t('admin.sf_offer_trial_ip_hint')}>
              {(id) => <div className="w-32"><NumberInput id={id} min={1} max={365} fallback={30} integer disabled={ro} value={ipDays || 30}
                onChange={(v) => ed.patch({ options: { ...sf.options, trial: { ...sf.options.trial, ip_days: v === 30 ? 0 : v } } })}
                trailing={<span className="pr-2 text-xs text-muted">{t('admin.sf_offer_days_unit')}</span>} /></div>}
            </Field>
          )}
          <p className="text-[13px] text-muted">{t('admin.sf_offer_trial_rules')}</p>
        </CardBody>
      </Card>

      <Card>
        <CardHeader icon={<Tags />} title={t('admin.f_categories')} description={t('admin.sf_offer_more_sub')} />
        <CardBody>
          <Field label={t('admin.f_categories')} hint={t('admin.sf_offer_cats_hint')}>
            {() => <MultiSelect disabled={ro} options={(o.categories ?? []).map((c) => ({ id: c.id, label: c.name }))} value={sf.category_ids} onChange={(ids) => ed.patch({ category_ids: ids })} placeholder={t('admin.sf_all_categories')} />}
          </Field>
        </CardBody>
      </Card>

      <Card>
        <CardHeader icon={<CreditCard />} title={t('admin.sf_offer_pay')} description={t(own ? 'admin.sf_offer_pay_sub_reseller' : 'admin.sf_offer_pay_sub')} />
        <CardBody className="space-y-3">
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            {(['11pay', 'manual'] as const).map((m) => (
              <Checkbox key={m} checked={methods.length === 0 || methods.includes(m)} disabled={ro || (methods.length === 1 && methods.includes(m))} label={t(`admin.pay_method_${m}`)}
                onChange={(v) => {
                  const cur2 = methods.length === 0 ? ['11pay', 'manual'] : methods;
                  const next = v ? [...new Set([...cur2, m])] : cur2.filter((x) => x !== m);
                  ed.patch({ pay_methods: next.length === 2 ? [] : next });
                }} />
            ))}
          </div>
          {methods.length === 1 && <p className="text-xs text-muted">{t('admin.sf_offer_pay_one')}</p>}
          <p className="text-[13px] text-muted">
            {t('admin.sf_offer_pay_setup')} <Link to={own && !ed.staff ? '/billing/sell?tab=setup' : '/storefronts?tab=setup'} className="font-medium text-primary underline">{t(own && !ed.staff ? 'admin.sell_credits' : 'admin.billing_setup')}</Link>
          </p>
        </CardBody>
      </Card>
    </div>
  );
}

/** An add-on's row: what a month costs here – the storefront's own price, else the panel's (a reseller's never under the minimum). */
function AddonRow({ ed, a, currency, own }: { ed: EditorApi; a: OfferAddon; currency: string; own: boolean }) {
  const { t, lang } = useI18n();
  const stored = ed.sf.periods?.line_addons?.[String(a.id)]?.[currency] ?? 0;
  const [text, setText] = useState(stored > 0 ? centsInput(stored) : '');
  const cents = text.trim() === '' ? 0 : parseMoney(text);
  const error = Number.isNaN(cents) ? t('admin.sf_offer_price_bad') : cents > 0 && cents < a.min_cents ? t('admin.sf_offer_price_low', { min: fmtMoney(a.min_cents, currency, lang) }) : null;
  const change = (v: string) => {
    setText(v);
    const c = v.trim() === '' ? 0 : parseMoney(v);
    if (Number.isNaN(c) || (c > 0 && c < a.min_cents)) return;
    const all = { ...(ed.sf.periods?.line_addons ?? {}) };
    const byCur = { ...(all[String(a.id)] ?? {}) };
    if (c > 0) byCur[currency] = c; else delete byCur[currency];
    if (Object.keys(byCur).length > 0) all[String(a.id)] = byCur; else delete all[String(a.id)];
    ed.patch({ periods: { ...ed.sf.periods, line_addons: all } });
  };
  const money = (c: number) => fmtMoney(c, currency, lang);
  const here = stored > 0 ? Math.max(stored, a.min_cents) : a.auto_cents;
  return (
    <tr>
      <td className="min-w-40 px-3 py-2 align-top font-medium text-text">{a.name}</td>
      {own && <td className="tabular px-3 py-2 text-right align-top">{a.credits}</td>}
      {own && <td className="tabular px-3 py-2 text-right align-top">{a.min_cents > 0 ? money(a.min_cents) : '–'}</td>}
      <td className="tabular px-3 py-2 text-right align-top">{a.operator_cents > 0 ? money(a.operator_cents) : '–'}</td>
      <td className="px-3 py-2 align-top">
        <div className="w-32">
          <Input aria-label={t('admin.sf_offer_addon_own_of', { name: a.name })} inputMode="decimal" disabled={ed.ro} value={text} aria-invalid={!!error}
            placeholder={a.auto_cents > 0 ? centsInput(a.auto_cents) : ''} onChange={(e) => change(e.target.value)} trailing={<span className="pr-2 text-xs text-muted">{currency}</span>} />
        </div>
        {error && <p className="mt-1 text-xs text-danger">{error}</p>}
      </td>
      <td className="tabular px-3 py-2 text-right align-top">{here > 0 ? money(here) : <span className="text-muted">{t('admin.sf_offer_addon_unsold')}</span>}</td>
    </tr>
  );
}

/** A package's row and, opened, its periods below it. */
function PackageRows({ lead, summary, editor, open, onOpen, on, cols }: {
  lead: React.ReactNode; summary: React.ReactNode; editor: React.ReactNode; open: boolean; onOpen?: () => void; on: boolean; cols: number;
}) {
  const { t } = useI18n();
  return (
    <>
      <tr className={on ? undefined : 'text-muted'}>
        {lead}
        <td className="px-3 py-2 align-top">{summary}</td>
        <td className="px-3 py-2 text-right align-top">
          {onOpen && <Button size="sm" icon={<CalendarRange />} aria-expanded={open} onClick={onOpen}>{t('admin.sf_offer_edit_periods')}</Button>}
        </td>
      </tr>
      {open && onOpen && <tr><td colSpan={cols} className="bg-surface-2/50 px-3 py-4">{editor}</td></tr>}
    </>
  );
}

/** The periods picked for a package: the stored ones, else the server's default. */
function usePeriods(ed: EditorApi, kind: Kind, id: number, rows: OfferPeriod[]) {
  const map = ed.sf.periods?.[kind]?.[String(id)];
  const custom = !!map && Object.keys(map).length > 0;
  const valid = new Set(rows.map((r) => r.months));
  const picked = custom ? Object.keys(map!).map(Number).filter((m) => valid.has(m)) : rows.filter((r) => r.picked).map((r) => r.months);
  return { map: map ?? {}, custom, picked: new Set(picked) };
}

/** What a period costs here: the storefront's own price, else the automatic one. */
const priceOf = (r: OfferPeriod, map: Record<string, Record<string, number>>, currency: string) => map[String(r.months)]?.[currency] || r.auto_cents;

function PeriodSummary({ ed, kind, id, rows, days = 0, currency, on }: { ed: EditorApi; kind: Kind; id: number; rows: OfferPeriod[]; days?: number; currency: string; on: boolean }) {
  const { t, lang } = useI18n();
  const { map, picked } = usePeriods(ed, kind, id, rows);
  const list = rows.filter((r) => picked.has(r.months));
  if (!list.length) return <Badge tone="warning">{t('admin.sf_offer_no_price')}</Badge>;
  return (
    <ul className="flex flex-wrap gap-1.5">
      {list.map((r) => {
        const c = priceOf(r, map, currency);
        return (
          <li key={r.months} className="rounded-md border border-border px-2 py-0.5 text-xs whitespace-nowrap">
            <span className="text-muted">{periodLabel(t, r.months, days)}</span>{' '}
            <span className={on ? 'tabular font-medium text-text' : 'tabular'}>{c > 0 ? fmtMoney(c, currency, lang) : '–'}</span>
          </li>
        );
      })}
    </ul>
  );
}

/** The periods of one package: tick the ones sold here and, if wanted, give one its own price. */
function PeriodEditor({ ed, kind, id, name, rows, days = 0, currency, discounts }: {
  ed: EditorApi; kind: Kind; id: number; name: string; rows: OfferPeriod[]; days?: number; currency: string; discounts?: Record<string, number>;
}) {
  const { t, lang } = useI18n();
  const { map, custom, picked } = usePeriods(ed, kind, id, rows);
  const write = (next: Record<string, Record<string, number>> | null) => {
    const all = { ...(ed.sf.periods?.[kind] ?? {}) };
    if (next) all[String(id)] = next; else delete all[String(id)];
    ed.patch({ periods: { ...ed.sf.periods, [kind]: all } });
  };
  // the stored entry, or the default periods made explicit
  const base = (): Record<string, Record<string, number>> =>
    custom ? Object.fromEntries(Object.entries(map).map(([m, v]) => [m, { ...v }])) : Object.fromEntries([...picked].map((m) => [String(m), {}]));
  const toggle = (m: number, on: boolean) => {
    const next = base();
    if (on) next[String(m)] = next[String(m)] ?? {};
    else {
      if (Object.keys(next).length <= 1) return; // a package sold here keeps one period
      delete next[String(m)];
    }
    write(next);
  };
  const setPrice = (m: number, cents: number) => {
    const next = base();
    const byCur = { ...(next[String(m)] ?? {}) };
    if (cents > 0) byCur[currency] = cents; else delete byCur[currency];
    next[String(m)] = byCur;
    write(next);
  };
  return (
    <div className="space-y-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <p className="text-[13px] text-text-2">{t(kind === 'restream' ? 'admin.sf_offer_periods_rs_help' : 'admin.sf_offer_periods_help', { name })}</p>
        {custom && !ed.ro && <Button size="sm" variant="ghost" icon={<RotateCcw />} onClick={() => write(null)}>{t('admin.sf_offer_periods_reset')}</Button>}
      </div>
      <div className="grid gap-2 sm:grid-cols-2 lg:grid-cols-3 2xl:grid-cols-4">
        {rows.map((r) => (
          <PeriodTile key={r.months} r={r} label={periodLabel(t, r.months, days)} on={picked.has(r.months)} ro={ed.ro} currency={currency}
            own={map[String(r.months)]?.[currency] ?? 0} discount={kind === 'restream' ? tierOf(discounts, r.months) : 0}
            onToggle={(v) => toggle(r.months, v)} onPrice={(c) => setPrice(r.months, c)} lang={lang} name={name} />
        ))}
      </div>
    </div>
  );
}

/** The discount tier of a restream period (as store.PeriodDiscount). */
function tierOf(tiers: Record<string, number> | undefined, months: number): number {
  let best = 0, at = 0;
  for (const [k, v] of Object.entries(tiers ?? {})) {
    const m = Number(k);
    if (m <= months && m >= at) { best = v; at = m; }
  }
  return best;
}

function PeriodTile({ r, label, on, ro, currency, own, discount, onToggle, onPrice, lang, name }: {
  r: OfferPeriod; label: string; on: boolean; ro: boolean; currency: string; own: number; discount: number;
  onToggle: (v: boolean) => void; onPrice: (cents: number) => void; lang: string; name: string;
}) {
  const { t } = useI18n();
  const [text, setText] = useState(own > 0 ? centsInput(own) : '');
  const cents = text.trim() === '' ? 0 : parseMoney(text);
  const error = Number.isNaN(cents) ? t('admin.sf_offer_price_bad')
    : cents > 0 && cents < r.min_cents ? t('admin.sf_offer_price_low', { min: fmtMoney(r.min_cents, currency, lang) }) : null;
  const change = (v: string) => {
    setText(v);
    const c = v.trim() === '' ? 0 : parseMoney(v);
    if (Number.isNaN(c) || (c > 0 && c < r.min_cents)) return;
    onPrice(c);
  };
  const price = own || r.auto_cents;
  const per = r.months > 1 && price > 0 ? fmtMoney(Math.round(price / r.months), currency, lang) : '';
  return (
    <div className={on ? 'rounded-lg border border-border bg-surface p-3' : 'rounded-lg border border-dashed border-border p-3'}>
      <Checkbox checked={on} disabled={ro} onChange={onToggle} label={<span className="font-medium">{label}</span>} />
      <div className="mt-2 flex items-center gap-2">
        <Input aria-label={t('admin.sf_offer_period_price_for', { name, period: label })} inputMode="decimal" disabled={ro || !on} className="w-28!" value={text} aria-invalid={!!error}
          placeholder={r.auto_cents > 0 ? centsInput(r.auto_cents) : ''} onChange={(e) => change(e.target.value)} trailing={<span className="pr-2 text-xs text-muted">{currency}</span>} />
        <span className="min-w-0 text-xs text-muted tabular">
          {own > 0 ? t('admin.sf_offer_period_own') : t('admin.sf_offer_period_auto')}
          {per && <span className="block">{t('admin.sf_offer_per_month', { price: per })}</span>}
        </span>
      </div>
      {error && <p className="mt-1 text-xs text-danger">{error}</p>}
      {(discount > 0 || r.credits || r.min_cents > 0) && (
        <p className="mt-1 text-xs text-muted tabular">
          {[discount > 0 && t('admin.sf_offer_period_discount', { n: discount }), r.min_cents > 0 && t('admin.sf_offer_period_min', { min: fmtMoney(r.min_cents, currency, lang) }),
            r.credits && t('admin.sf_offer_period_credits', { n: r.credits })].filter(Boolean).join(' · ')}
        </p>
      )}
    </div>
  );
}
