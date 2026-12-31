import { useMemo, useState, type ReactNode } from 'react';
import { Link, useNavigate } from 'react-router';
import {
  Activity, ArrowRight, Check, CheckCircle2, Coins, HelpCircle, LifeBuoy, MessageCircle, MonitorPlay, Palette, Radio, Search, Users, Zap,
} from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { fmtMoney } from '../lib/money';
import { Button, buttonClass, cn } from '../components/ui';
import { FAQ, ShopFrame, defaultFAQ, useShop, type ShopCategory, type ShopInfo } from './ShopPage';

// The heroes of the other shop pages – each page has its own look:
//   IPTV packages  dark cinema with the posters of the library (ShopPage)
//   restream       a wall of live feeds on a dark grid
//   reseller       the partner panel as floating cards
// all in the brand colour (styles.css .shop-theme).
//   FAQ            light, with a search over the questions

/** Restream category: live feeds with signal bars, the cheapest price per connection. */
export function RestreamHero({ shop, cat, onPlans }: { shop?: ShopInfo; cat: ShopCategory; onPlans: () => void }) {
  const { t, lang } = useI18n();
  const tiers = cat.plans.filter((p) => p.kind === 'restream' && !(p.trial_days ?? 0));
  const from = tiers.length ? Math.min(...tiers.map((p) => p.price_cents / Math.max(1, p.max_connections))) : 0;
  const trial = cat.plans.some((p) => (p.trial_days ?? 0) > 0);
  const logos = (shop?.showcase?.restream_logos ?? shop?.showcase?.logos ?? []).slice(0, 12);
  const [broken, setBroken] = useState<Set<number>>(new Set());
  const tiles: (string | null)[] = logos.length >= 6 ? logos : Array.from({ length: 12 }, () => null);
  const chips = [t('account.shop_f_low_latency'), t('account.shop_f_direct_feed'), t('account.shop_f_instant')];
  return (
    <section className="relative isolate overflow-hidden bg-shop-ink text-white">
      <div aria-hidden className="shop-grid absolute inset-0 -z-10 [mask-image:radial-gradient(ellipse_at_center,black,transparent_75%)]" />
      <div aria-hidden className="absolute -top-40 right-0 -z-10 size-[520px] rounded-full bg-shop-pop/25 blur-3xl" />
      <div className="mx-auto grid max-w-6xl items-center gap-12 px-4 py-16 sm:py-24 lg:grid-cols-[1.1fr_1fr]">
        <div className="text-center lg:text-left">
          <span className="shop-rise inline-flex items-center gap-2 rounded-full border border-shop-light/25 bg-shop-light/10 px-3 py-1 text-xs font-semibold tracking-wide text-shop-light uppercase">
            <Radio className="size-3.5" />{t('account.shop_rs_kicker')}
          </span>
          <h1 className="shop-rise mt-5 text-4xl font-extrabold tracking-tight [animation-delay:80ms] sm:text-5xl">{t('account.shop_rs_hero')}</h1>
          <p className="shop-rise mt-5 max-w-xl text-base text-white/75 [animation-delay:160ms] sm:text-lg lg:max-w-none">
            {from > 0 ? t('account.shop_rs_hero_sub', { price: fmtMoney(from, shop?.currency ?? 'EUR', lang) }) : t('account.shop_rs_hero_sub0')}
          </p>
          <ul className="shop-rise mt-6 flex flex-wrap justify-center gap-2 [animation-delay:240ms] lg:justify-start">
            {chips.map((c) => <li key={c} className="flex items-center gap-1.5 rounded-full bg-white/5 px-3 py-1 text-sm text-white/80 ring-1 ring-white/10"><Check className="size-4 text-shop-light" />{c}</li>)}
          </ul>
          <div className="shop-rise mt-8 flex flex-wrap justify-center gap-3 [animation-delay:320ms] lg:justify-start">
            <Button className="h-11 border-0 bg-shop-pop! px-6 text-[15px] font-semibold text-shop-pop-fg! hover:bg-shop-pop/85!" onClick={onPlans}>
              {t(trial ? 'account.shop_rs_try' : 'account.shop_see_plans')}<ArrowRight className="size-4" />
            </Button>
            <Link to="/shop/faq" className={buttonClass({ className: 'h-11 border-white/20 bg-white/5 px-6 text-[15px] text-white hover:bg-white/10' })}><HelpCircle />{t('account.shop_faq')}</Link>
          </div>
        </div>
        {/* feed wall */}
        <div aria-hidden className="shop-rise grid grid-cols-3 gap-3 [animation-delay:200ms] sm:grid-cols-4">
          {tiles.map((l, i) => (
            <div key={i} className="relative flex aspect-video items-center justify-center rounded-lg bg-white/[0.04] p-3 ring-1 ring-white/10">
              <span className="absolute top-1.5 left-1.5 flex items-center gap-1 rounded bg-red-500/90 px-1 text-[9px] font-bold tracking-wide">
                <span className="size-1 animate-pulse rounded-full bg-white" />{t('ui.live')}
              </span>
              {l && !broken.has(i) ? <img src={l} alt="" className="max-h-8 max-w-[80%] object-contain" onError={() => setBroken((b) => new Set(b).add(i))} />
                : <Radio className="size-6 text-shop-light/50" />}
              <span className="absolute right-1.5 bottom-1.5 flex h-3 items-end gap-[2px]">
                {[0, 1, 2, 3].map((b) => <span key={b} className="shop-eq w-[3px] rounded-sm bg-shop-light" style={{ animationDelay: `${(i * 130 + b * 90) % 900}ms` }} />)}
              </span>
            </div>
          ))}
        </div>
      </div>
    </section>
  );
}

/** Reseller page: the partner panel as floating cards; the cheapest credit is a real figure. */
export function ResellerHero({ shop }: { shop?: ShopInfo }) {
  const { t, lang } = useI18n();
  const packs = shop?.reseller?.packs ?? [];
  const perCredit = packs.length ? Math.min(...packs.map((p) => p.price_cents / Math.max(1, p.credits))) : 0;
  const go = (id: string) => document.getElementById(id)?.scrollIntoView({ behavior: 'smooth' });
  const cards: [ReactNode, string, string, string][] = [
    [<MonitorPlay key="p" />, t('account.rs_b_panel'), t('account.rs_b_panel_desc'), 'lg:translate-x-6'],
    [<Palette key="b" />, t('account.rs_b_brand'), t('account.rs_b_brand_desc'), 'lg:-translate-x-4'],
    [<Users key="s" />, t('account.rs_b_subs'), t('account.rs_b_subs_desc'), 'lg:translate-x-10'],
  ];
  return (
    <section className="relative isolate overflow-hidden bg-shop-ink text-white">
      <div aria-hidden className="shop-glow absolute inset-0 -z-10" />
      <div className="mx-auto grid max-w-6xl items-center gap-12 px-4 py-16 sm:py-24 lg:grid-cols-2">
        <div className="text-center lg:text-left">
          <span className="shop-rise inline-flex items-center gap-2 rounded-full border border-shop-light/25 bg-shop-light/10 px-3 py-1 text-xs font-semibold tracking-wide text-shop-light uppercase">
            <Users className="size-3.5" />{t('account.rs_kicker')}
          </span>
          <h1 className="shop-rise mt-5 text-4xl font-extrabold tracking-tight [animation-delay:80ms] sm:text-6xl">{t('account.rs_hero')}</h1>
          <p className="shop-rise mt-5 max-w-xl text-base text-white/75 [animation-delay:160ms] sm:text-lg">{t('account.rs_hero_sub')}</p>
          {perCredit > 0 && (
            <p className="shop-rise mt-5 text-sm text-white/70 [animation-delay:200ms]">
              <span className="text-2xl font-bold text-white">{t('account.rs_from_credit', { price: fmtMoney(perCredit, shop?.reseller?.currency ?? 'EUR', lang) })}</span>
            </p>
          )}
          {shop?.reseller && (
            <div className="shop-rise mt-8 flex flex-wrap justify-center gap-3 [animation-delay:280ms] lg:justify-start">
              <Button className="h-11 border-0 bg-shop-pop! px-6 text-[15px] font-semibold text-shop-pop-fg! hover:bg-shop-pop/85!" onClick={() => go('packs')}>
                {t('account.rs_see_packs')}<ArrowRight className="size-4" />
              </Button>
              <Button className="h-11 border-white/20 bg-white/5 px-6 text-[15px] text-white hover:bg-white/10" icon={<MessageCircle />} onClick={() => go('contact')}>{t('account.rs_contact')}</Button>
            </div>
          )}
        </div>
        <div aria-hidden className="relative mx-auto grid w-full max-w-md gap-4">
          {cards.map(([icon, title, desc, shift], i) => (
            <div key={title} style={{ animationDelay: `${200 + i * 120}ms` }}
              className={cn('shop-rise flex items-start gap-4 rounded-2xl bg-white/[0.07] p-5 shadow-2xl ring-1 ring-white/10 backdrop-blur', shift)}>
              <span className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-shop-pop text-shop-pop-fg [&_svg]:size-5">{icon}</span>
              <div className="min-w-0">
                <div className="flex items-center gap-2 font-semibold">{title}<CheckCircle2 className="size-4 text-shop-light" /></div>
                <p className="mt-0.5 text-sm text-white/65">{desc}</p>
              </div>
            </div>
          ))}
          {perCredit > 0 && (
            <div className="shop-rise absolute -top-5 -right-2 hidden items-center gap-2 rounded-full bg-shop-light px-3 py-1.5 text-sm font-bold text-shop-ink shadow-xl [animation-delay:600ms] sm:flex">
              <Coins className="size-4" />{t('account.rs_b_credits')}
            </div>
          )}
        </div>
      </div>
    </section>
  );
}

/** /shop/faq: its own page – search over the questions, then ways to get help. */
export function FaqPage() {
  const { t } = useI18n();
  const shop = useShop();
  const nav = useNavigate();
  const s = shop.data;
  const [q, setQ] = useState('');
  const all = s?.faq?.length ? s.faq : defaultFAQ(t);
  const items = useMemo(() => {
    const n = q.trim().toLowerCase();
    return n ? all.filter((f) => (f.q + ' ' + f.a).toLowerCase().includes(n)) : all;
  }, [all, q]);
  const help: [ReactNode, string, string, string][] = [
    [<LifeBuoy key="h" />, t('account.st_help_center'), t('account.shop_faq_help_desc'), '/account/help'],
    [<MessageCircle key="t" />, t('account.st_report'), t('account.shop_faq_ticket_desc'), '/account/tickets/new'],
    [<Activity key="s" />, t('account.st_link'), t('account.shop_faq_status_desc'), '/status'],
  ];
  return (
    <ShopFrame shop={s} cats={s?.categories ?? []} onCat={(slug) => nav(`/shop/${slug}`)}>
      <section className="relative isolate overflow-hidden border-b border-border bg-gradient-to-b from-primary-soft to-bg">
        <HelpCircle aria-hidden className="absolute -top-10 -right-10 -z-10 size-72 text-primary/10" strokeWidth={1.2} />
        <HelpCircle aria-hidden className="absolute -bottom-16 -left-12 -z-10 size-56 rotate-12 text-primary/10" strokeWidth={1.2} />
        <div className="mx-auto max-w-3xl px-4 pt-14 pb-12 text-center sm:pt-20">
          <span className="text-xs font-semibold tracking-[0.18em] text-primary uppercase">{t('account.shop_faq')}</span>
          <h1 className="mt-3 text-4xl font-extrabold tracking-tight text-text sm:text-5xl">{t('account.shop_faq_title')}</h1>
          <p className="mx-auto mt-4 max-w-xl text-text-2 sm:text-lg">{t('account.shop_faq_sub')}</p>
          <label className="mx-auto mt-8 flex h-13 max-w-xl items-center gap-3 rounded-2xl border border-border bg-surface px-4 shadow-lg focus-within:border-primary">
            <Search className="size-5 shrink-0 text-muted" />
            <input type="search" value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('account.shop_faq_search')} aria-label={t('account.shop_faq_search')}
              className="h-12 min-w-0 flex-1 bg-transparent text-[15px] text-text outline-none placeholder:text-muted" />
          </label>
        </div>
      </section>
      {items.length ? <FAQ items={items} heading={false} key={q} />
        : <p className="py-16 text-center text-text-2">{t('account.shop_faq_none')}</p>}
      <section className="mx-auto max-w-5xl px-4 pb-16">
        <h2 className="mb-6 text-center text-3xl font-bold tracking-tight text-text">{t('account.st_help_title')}</h2>
        <div className="grid gap-4 md:grid-cols-3">
          {help.map(([icon, title, desc, to]) => (
            <Link key={to} to={to} className="group rounded-2xl border border-border bg-surface p-6 transition hover:-translate-y-0.5 hover:border-primary/50 hover:shadow-md">
              <span className="flex size-11 items-center justify-center rounded-xl bg-primary-soft text-primary [&_svg]:size-5">{icon}</span>
              <h3 className="mt-4 flex items-center gap-1 font-semibold text-text">{title}<ArrowRight className="size-4 opacity-0 transition group-hover:translate-x-0.5 group-hover:opacity-100" /></h3>
              <p className="mt-1 text-sm text-text-2">{desc}</p>
            </Link>
          ))}
        </div>
        {(s?.trial || s?.trial_url) && (
          <p className="mt-8 text-center text-sm text-text-2">
            <Zap className="mr-1 inline size-4 text-primary" />{t('account.shop_faq_trial')}{' '}
            <Link to="/shop#trial" className="font-medium text-primary hover:underline">{t('account.shop_try_free')}</Link>
          </p>
        )}
      </section>
    </ShopFrame>
  );
}

/** Small link card where the FAQ used to be on the plan pages. */
export function FaqTeaser() {
  const { t } = useI18n();
  return (
    <section className="mx-auto max-w-4xl px-4 py-8">
      <Link to="/shop/faq" className="group flex items-center gap-4 rounded-2xl border border-border bg-surface px-6 py-5 transition hover:border-primary/50 hover:shadow-md">
        <span className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-primary-soft text-primary"><HelpCircle className="size-5" /></span>
        <div className="min-w-0 flex-1">
          <div className="font-semibold text-text">{t('account.shop_faq_teaser')}</div>
          <div className="text-sm text-text-2">{t('account.shop_faq_sub')}</div>
        </div>
        <ArrowRight className="size-5 shrink-0 text-primary transition group-hover:translate-x-1" />
      </Link>
    </section>
  );
}
