import { useEffect, useMemo, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { webLink } from '../lib/weblink';
import { Link, useLocation, useNavigate, useParams } from 'react-router';
import { track, withVisitTags } from '../lib/track';
import { useQuery } from '@tanstack/react-query';
import {
  ArrowRight, Bitcoin, Briefcase, Check, CheckCircle2, ChevronDown, Clock, Coins, Film, Globe, KeyRound, Landmark, Laptop, Layers, Mail, Menu as MenuIcon, MessageCircle, MonitorPlay, Moon, Palette, Radio,
  RefreshCw, Router, Send, ShieldCheck, Smartphone, Sparkles, Star, Sun, Trophy, Tv, UserRound, Users, X, XCircle, Zap,
} from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useTheme } from '../lib/theme';
import { useBrand } from '../lib/brand';
import { fmtMoney } from '../lib/money';
import { BrandMark } from '../components/BrandMark';
import { LanguageMenu } from '../components/LanguageMenu';
import { Alert, Button, Card, CardBody, CardHeader, Skeleton, buttonClass, cn } from '../components/ui';
import { closedManual } from '../lib/orders';
import { AccessView, orderLabel, useSession } from './AccountPage';
import { ManualPayment } from './PayOptions';
import type { Access, CustomerOrder } from './types';
import { TrialCard, type TrialInfo } from './SelfService';
import { FaqTeaser, ResellerHero, RestreamHero } from './ShopLanding';
import { periodName, type Period } from './Restream';

// ---- data --------------------------------------------------------------------------------

/** A plan card: a line package (price for its duration) or a restream package (price per month). */
export interface ShopPlan {
  id: number; kind: 'line' | 'restream'; name: string; duration_days?: number; max_connections: number; price_cents: number;
  featured: boolean; features: string[]; channels: number;
  extra_conn_cents?: number; extra_conn_max?: number; // line packages: extra connections in the checkout
  line_kinds?: 'line' | 'mag'; // a line package for one kind of line only: no choice of device in the checkout
  restream_kind?: 'live' | 'vod'; trial_days?: number; // restream: live or VOD, paid trial (days)
  badge?: string; tagline?: string; compare_cents?: number; first_only?: boolean; // presentation
  vod_discount?: number; // live restream: % off the VOD add-on
  months?: number; // a line package: the period this plan is (one plan per period sold; 0/none = its own term)
  periods?: Period[]; // restream: the periods it is paid for ahead here
  period_discounts?: Record<string, number>; // restream: % off a period paid ahead (months -> percent)
  order_url?: string; // ordered in the shop the storefront sells through, not in the checkout
}
/** Real figures of the catalogue (adult categories left out). */
export interface CatalogStats { channels: number; movies: number; series: number; live_categories?: number; channels_247?: number; episodes?: number; vod_categories?: number }
export interface ShopCategory { id: number; slug: string; name: string; icon: string; headline: string; description: string; plans: ShopPlan[] }
export interface ShopOptions {
  hide_stats: boolean; hide_logos: boolean; hide_how: boolean; hide_devices: boolean; hide_payment: boolean; hide_faq: boolean; hide_upsell: boolean; hide_coupon: boolean; no_mag: boolean; no_app: boolean;
  announcement?: { text: string; link: string; tone: string }; legal: { terms_url: string; privacy_url: string; refund: string }; success_note: string;
  /** Ordering by message: next to paying (extra) or instead of it (only). */
  order_via?: { mode: 'extra' | 'only'; whatsapp?: string; telegram?: string };
}
/** The storefront the shop is opened under: its name and look, how to reach its support, its legal pages. */
export interface Storefront {
  id: number; slug: string; name: string; default: boolean; landing: 'spa' | 'ssr' | string; theme: string; tokens?: Record<string, string> | null;
  logo: string; logo_dark: string; favicon: string; langs?: string[] | null; default_lang: string;
  /** A reseller's storefront (it sells lines, not reseller credits). */
  reseller: boolean;
  support: { email: string; telegram: string; whatsapp: string; hours: string };
  legal: { terms_url: string; privacy_url: string; imprint_url: string };
}
export interface ShopInfo {
  enabled: boolean; signup: boolean; server_name: string; currency?: string; info?: string;
  pay11?: boolean; manual?: boolean; coupons_active?: boolean; trial?: TrialInfo;
  trials?: TrialInfo[]; // every trial of the storefront (trial = the first)
  trial_url?: string; // the trial is asked for in the shop the storefront sells through (no trial here then)
  // the storefront sells through another shop, which bills its lines (manage_url: its client area);
  // login_off: customers sign in there only
  billed_externally?: boolean; manage_url?: string; login_off?: boolean;
  storefront?: Storefront;
  headline?: string; subline?: string; trust?: string[]; faq?: { q: string; a: string }[];
  categories?: ShopCategory[]; restream?: { max_months: number };
  stats?: CatalogStats;
  showcase?: { posters: string[]; logos: string[]; restream_logos?: string[] }; // real artwork of the catalogue for the landing page
  color?: string; // brand colour of the shop
  options?: ShopOptions;
  /** Reseller page (credits on sale): the operator's credit packs (priced in currency) and the packages' prices in credits. */
  reseller?: { currency: string; packs: { id: number; name: string; credits: number; price_cents: number }[]; credits: { name: string; credits: number; duration_days: number }[] };
}

export const useShop = () => useQuery({ queryKey: ['shop'], queryFn: () => api<ShopInfo>('GET', '/api/shop') });

/**
 * Where "home" and "the plans" are. A further storefront with server-rendered
 * pages has its landing page at / and its plans at /pricing; everywhere else
 * the shop page of this app is both.
 */
export function shopLinks(shop?: ShopInfo): { ssr: boolean; home: string; plans: string } {
  const f = shop?.storefront;
  const ssr = !!f && !f.default && f.landing === 'ssr';
  return { ssr, home: ssr ? '/' : '/shop', plans: ssr ? '/pricing' : '/shop' };
}

/** A link to the shop: a page of this app, or (server-rendered storefront) a page the server renders. */
export function ShopLink({ shop, to, spa, className, children }: {
  shop?: ShopInfo; to: 'home' | 'plans'; /** this app's own target when it differs from /shop */ spa?: string; className?: string; children: ReactNode;
}) {
  const l = shopLinks(shop);
  return l.ssr ? <a href={l[to]} className={className}>{children}</a> : <Link to={spa ?? l[to]} className={className}>{children}</Link>;
}

export const waLink = (digits: string, text?: string) => `https://wa.me/${digits.replace(/\D/g, '')}${text ? `?text=${encodeURIComponent(text)}` : ''}`;
export const tgLink = (name: string) => `https://t.me/${encodeURIComponent(name.replace(/^@/, ''))}`;

/** The storefront's support contacts (undefined when it has none: the brand's support text is shown instead). */
export function storefrontSupport(shop?: ShopInfo): Storefront['support'] | undefined {
  const s = shop?.storefront?.support;
  return s && (s.email || s.telegram || s.whatsapp || s.hours) ? s : undefined;
}

export function SupportContacts({ support, className }: { support: Storefront['support']; className?: string }) {
  const item = 'inline-flex items-center gap-1.5 hover:underline [&_svg]:size-4';
  return (
    <span className={cn('inline-flex flex-wrap items-center gap-x-4 gap-y-1', className)}>
      {support.email && <a href={`mailto:${support.email}`} className={item}><Mail />{support.email}</a>}
      {support.telegram && <a href={tgLink(support.telegram)} target="_blank" rel="noreferrer" className={item}><Send />Telegram</a>}
      {support.whatsapp && <a href={waLink(support.whatsapp)} target="_blank" rel="noreferrer" className={item}><MessageCircle />WhatsApp</a>}
      {support.hours && <span className="inline-flex items-center gap-1.5 [&_svg]:size-4"><Clock />{support.hours}</span>}
    </span>
  );
}

/** The storefront's own favicon replaces the panel's. */
export function useStorefrontFavicon(shop?: ShopInfo) {
  const icon = shop?.storefront?.favicon;
  useEffect(() => {
    if (!icon) return;
    let link = document.querySelector<HTMLLinkElement>('link[rel~="icon"]');
    if (!link) {
      link = document.createElement('link');
      link.rel = 'icon';
      document.head.appendChild(link);
    }
    link.removeAttribute('type');
    link.href = icon;
  }, [icon]);
}

export const ICONS: Record<string, ReactNode> = {
  tv: <Tv />, users: <Users />, monitor: <MonitorPlay />, radio: <Radio />, globe: <Globe />, trophy: <Trophy />, film: <Film />, star: <Star />,
};

/** Whole months of a line plan (0 = shorter than a month: no price per month). */
export const monthsOf = (p: ShopPlan) => (p.kind === 'restream' ? 1 : Math.round((p.duration_days ?? 0) / 30.4));
/** Price per month in cents (line plans of at least a month; restream: its price). */
export const perMonth = (p: ShopPlan) => (p.kind === 'restream' ? p.price_cents : monthsOf(p) >= 1 ? p.price_cents / monthsOf(p) : p.price_cents);

/** The saving of a line plan against the most expensive month of its category with the same screens. */
export function savingPct(p: ShopPlan, all: ShopPlan[]): number {
  if (p.kind !== 'line' || monthsOf(p) < 1) return 0;
  const peers = all.filter((x) => x.kind === 'line' && x.max_connections === p.max_connections && monthsOf(x) >= 1);
  const base = Math.max(...peers.map(perMonth));
  const pct = Math.round((1 - perMonth(p) / base) * 100);
  return pct >= 3 ? pct : 0;
}

/** A plan's key in links and lists: kind, package and – a line package sold for several periods – the period. */
export const planKey = (p: ShopPlan) => `${p.kind}:${p.id}${p.months ? `:${p.months}` : ''}`;

export const catLabel = (c: ShopCategory, t: (k: string) => string) => c.name || t(c.slug === 'restream' ? 'account.shop_cat_restream' : 'account.shop_cat_plans');

// ---- page ----------------------------------------------------------------------------------

export function ShopPage() {
  const { t, lang } = useI18n();
  const shop = useShop();
  const s = shop.data;
  const { cat: slug } = useParams();
  const cats = s?.categories ?? [];
  const cat = cats.find((c) => c.slug === slug) ?? cats[0];
  const all = cats.flatMap((c) => c.plans);
  const cur = s?.currency ?? 'EUR';
  const nav = useNavigate();
  // Choosing a plan opens the checkout page, or the cart of the shop the storefront sells through.
  const choose = (p: ShopPlan) => {
    track('package', { item: p.name });
    if (p.order_url) window.location.href = withVisitTags(p.order_url);
    else nav(`/shop/checkout?plan=${planKey(p)}`);
  };
  // Each category has its own address: /shop/<slug>.
  const showCat = (to: string) => { nav(`/shop/${to}`); setTimeout(() => document.getElementById('plans')?.scrollIntoView({ behavior: 'smooth' }), 50); };
  // Coming from another page with /shop#trial: scroll there once the page is rendered.
  const { hash } = useLocation();
  useEffect(() => {
    if (s && hash) setTimeout(() => document.getElementById(hash.slice(1))?.scrollIntoView({ behavior: 'smooth' }), 80);
  }, [s, hash]);

  if (shop.isLoading || shop.isLoadingError) {
    return (
      <ShopFrame shop={s} cats={[]} current={undefined} onCat={showCat}>
        {shop.isLoadingError ? <div className="mx-auto max-w-xl px-4 py-16"><Alert tone="danger">{(shop.error as Error).message}</Alert></div> : (
          <div className="mx-auto max-w-6xl space-y-6 px-4 py-10" aria-busy="true">
            <Skeleton className="h-72 rounded-2xl" />
            <div className="grid gap-5 sm:grid-cols-2 lg:grid-cols-4">{[0, 1, 2, 3].map((i) => <Skeleton key={i} className="h-80 rounded-2xl" />)}</div>
          </div>
        )}
      </ShopFrame>
    );
  }
  if (s && cats.length === 0 && !s.trial && !s.trial_url) {
    return (
      <ShopFrame shop={s} cats={[]} current={undefined} onCat={showCat}>
        <div className="mx-auto max-w-xl py-24 text-center">
          <h1 className="text-2xl font-semibold text-text">{t('account.shop_closed')}</h1>
          <p className="mt-2 text-text-2">{t('account.shop_closed_desc')}</p>
          <Link to="/account" className="mt-6 inline-block text-sm font-medium text-primary hover:underline">{t('account.to_account')}</Link>
        </div>
      </ShopFrame>
    );
  }
  const from = all.length ? Math.min(...all.filter((p) => p.kind === 'line' && monthsOf(p) >= 1).map(perMonth)) : 0;
  const trust = s?.trust?.length ? s.trust : [t('account.shop_trust_instant'), t('account.shop_trust_no_sub'), t('account.shop_trust_devices'), t('account.shop_trust_support')];
  const toPlans = () => document.getElementById('plans')?.scrollIntoView({ behavior: 'smooth' });
  // Each kind of page has its own hero: line packages (cinema) or restream (live feeds).
  const hasLines = !cat || cat.plans.some((p) => p.kind === 'line');
  const restream = !!cat && cat.plans.length > 0 && cat.plans.every((p) => p.kind === 'restream');
  return (
    <ShopFrame shop={s} cats={cats} current={cat} onCat={showCat}>
      {restream ? <RestreamHero shop={s} cat={cat!} onPlans={toPlans} /> : (
        <Hero shop={s} trust={trust} onPlans={toPlans}
          sub={s?.subline || (Number.isFinite(from) && from > 0 ? t('account.shop_hero_sub', { price: fmtMoney(Math.round(from), cur, lang) }) : t('account.shop_sub'))} />
      )}
      {s?.stats && hasLines && !s.options?.hide_stats && <StatsStrip stats={s.stats} />}
      {hasLines && !s?.options?.hide_logos && (s?.showcase?.logos.length ?? 0) >= 6 && <LogoBand logos={s!.showcase!.logos} />}

      {/* plans */}
      {cat && (
        <section id="plans" className="mx-auto max-w-6xl scroll-mt-20 px-4 py-14">
          <div className="mb-8 text-center">
            <span className="text-xs font-semibold tracking-[0.18em] text-primary uppercase">{t('account.shop_plans_kicker')}</span>
            <h2 className="mt-2 text-3xl font-bold tracking-tight text-text">{cat.headline || catLabel(cat, t)}</h2>
            {cat.description && <p className="mx-auto mt-2 max-w-2xl text-text-2">{cat.description}</p>}
          </div>
          <PlanGrid plans={cat.plans} currency={cur} onChoose={choose} stats={s?.stats} />
          <p className="mt-6 text-center text-xs text-muted">{t('account.shop_prices_note')}</p>
        </section>
      )}

      {hasLines && !s?.options?.hide_how && <HowItWorks />}
      {hasLines && !s?.options?.hide_devices && <Devices />}

      {/* trial */}
      {s?.trial && <TrialSection trials={s.trials?.length ? s.trials : [s.trial]} signup={s.signup} />}
      {!s?.trial && s?.trial_url && <ExternalTrial url={s.trial_url} />}

      {/* info, payment, FAQ */}
      {s?.info && (
        <section className="mx-auto max-w-3xl px-4 py-6"><p className="text-center text-sm whitespace-pre-wrap text-text-2">{s.info}</p></section>
      )}
      {!s?.options?.hide_payment && <PaymentStrip pay11={!!s?.pay11} manual={!!s?.manual} />}
      {!s?.options?.hide_faq && <FaqTeaser />}
      {cat && <FinalCTA onPlans={toPlans} trial={!!(s?.trial || s?.trial_url)} from={hasLines && Number.isFinite(from) && from > 0 ? fmtMoney(Math.round(from), cur, lang) : ''} />}
    </ShopFrame>
  );
}

// ---- landing sections -----------------------------------------------------------------------

/** Dark hero with the real artwork of the catalogue (library posters, channel logos) moving behind. */
function Hero({ shop, trust, sub, onPlans }: { shop?: ShopInfo; trust: string[]; sub: string; onPlans: () => void }) {
  const { t } = useI18n();
  const posters = shop?.showcase?.posters ?? [];
  const rows = posters.length >= 8 ? [posters.slice(0, Math.ceil(posters.length / 2)), posters.slice(Math.ceil(posters.length / 2))] : [];
  return (
    <section className="relative isolate overflow-hidden bg-shop-ink text-white">
      {rows.length > 0 && (
        <div aria-hidden className="absolute inset-0 -z-10 flex rotate-[-6deg] scale-110 flex-col justify-center gap-4 opacity-60">
          {rows.map((row, i) => (
            <div key={i} className={cn('flex w-max gap-4', i % 2 ? 'shop-marquee-rev' : 'shop-marquee')}>
              {[...row, ...row].map((p, k) => (
                <img key={k} src={p} alt="" loading="lazy" className="h-56 w-[150px] shrink-0 rounded-lg object-cover shadow-2xl sm:h-64 sm:w-[172px]" />
              ))}
            </div>
          ))}
        </div>
      )}
      <div aria-hidden className="shop-hero-veil absolute inset-0 -z-10" />
      <div className="mx-auto max-w-6xl px-4 pt-16 pb-20 text-center sm:pt-24 sm:pb-28">
        <span className="shop-rise inline-flex items-center gap-2 rounded-full border border-white/15 bg-white/5 px-3 py-1 text-xs font-medium text-white/80 backdrop-blur">
          <span className="size-1.5 animate-pulse rounded-full bg-shop-light" />{t('account.shop_hero_badge')}
        </span>
        <h1 className="shop-rise mx-auto mt-5 max-w-4xl text-4xl font-extrabold tracking-tight [animation-delay:80ms] sm:text-6xl">
          {shop?.headline || t('account.shop_hero')}
        </h1>
        <p className="shop-rise mx-auto mt-5 max-w-2xl text-base text-white/75 [animation-delay:160ms] sm:text-lg">{sub}</p>
        <div className="shop-rise mt-8 flex flex-wrap justify-center gap-3 [animation-delay:240ms]">
          <Button className="h-11 border-0 bg-shop-pop! px-6 text-[15px] font-semibold text-shop-pop-fg! hover:bg-shop-pop/85!" onClick={onPlans}>{t('account.shop_see_plans')}<ArrowRight className="size-4" /></Button>
          {(shop?.trial || shop?.trial_url) && <a href="#trial" className={buttonClass({ className: 'h-11 border-white/25 bg-white/10 px-6 text-[15px] text-white hover:bg-white/20' })}><Zap />{t('account.shop_try_free')}</a>}
        </div>
        <ul className="shop-rise mt-8 flex flex-wrap justify-center gap-x-6 gap-y-2 text-sm text-white/70 [animation-delay:320ms]">
          {trust.map((x) => <li key={x} className="flex items-center gap-1.5"><Check className="size-4 text-shop-light" />{x}</li>)}
        </ul>
      </div>
    </section>
  );
}

/** Counts up once when it comes into view. */
function CountUp({ value }: { value: number }) {
  const { lang } = useI18n();
  const [n, setN] = useState(0);
  const ref = useRef<HTMLSpanElement>(null);
  useEffect(() => {
    const el = ref.current;
    if (!el) return;
    if (window.matchMedia('(prefers-reduced-motion: reduce)').matches) { setN(value); return; }
    let raf = 0;
    const io = new IntersectionObserver(([e]) => {
      if (!e.isIntersecting) return;
      io.disconnect();
      const t0 = performance.now();
      const tick = (now: number) => {
        const p = Math.min(1, (now - t0) / 1400);
        setN(Math.round(value * (1 - Math.pow(1 - p, 3))));
        if (p < 1) raf = requestAnimationFrame(tick);
      };
      raf = requestAnimationFrame(tick);
    });
    io.observe(el);
    return () => { io.disconnect(); cancelAnimationFrame(raf); };
  }, [value]);
  return <span ref={ref} className="tabular">{n.toLocaleString(lang)}</span>;
}

/** The real size of the catalogue. */
function StatsStrip({ stats }: { stats: CatalogStats }) {
  const { t } = useI18n();
  const items = ([[stats.channels, 'account.shop_stat_channels', <Tv key="t" />], [stats.movies, 'account.shop_stat_movies', <Film key="f" />], [stats.series, 'account.shop_stat_series', <MonitorPlay key="m" />]] as const)
    .filter(([n]) => n > 0);
  if (!items.length) return null;
  return (
    <section className="relative z-10 mx-auto -mt-10 max-w-4xl px-4">
      <div className={cn('grid divide-border rounded-2xl border border-border bg-surface shadow-xl', items.length === 3 ? 'grid-cols-3 divide-x' : items.length === 2 ? 'grid-cols-2 divide-x' : 'grid-cols-1')}>
        {items.map(([n, label, icon]) => (
          <div key={label} className="px-3 py-5 text-center sm:py-6">
            <span className="mx-auto mb-1 flex size-8 items-center justify-center rounded-lg bg-primary-soft text-primary [&_svg]:size-4">{icon}</span>
            <div className="text-2xl font-extrabold tracking-tight text-text sm:text-3xl"><CountUp value={n} />+</div>
            <div className="text-[11px] font-semibold tracking-wide text-muted uppercase sm:text-xs">{t(label)}</div>
          </div>
        ))}
      </div>
    </section>
  );
}

/** Logos of the channels, slowly passing by. */
function LogoBand({ logos: all }: { logos: string[] }) {
  const { t } = useI18n();
  const [broken, setBroken] = useState<Set<string>>(new Set());
  const logos = all.filter((l) => !broken.has(l));
  if (logos.length < 6) return null;
  return (
    <section className="py-10">
      <p className="mb-5 text-center text-xs font-semibold tracking-[0.18em] text-muted uppercase">{t('account.shop_logos_title')}</p>
      <div className="relative overflow-hidden [mask-image:linear-gradient(to_right,transparent,black_12%,black_88%,transparent)]">
        <div className="shop-marquee flex w-max items-center gap-3">
          {[...logos, ...logos].map((l, i) => (
            <span key={i} className="flex h-16 w-28 shrink-0 items-center justify-center rounded-xl bg-shop-ink px-4 ring-1 ring-white/5">
              <img src={l} alt="" onError={() => setBroken((b) => new Set(b).add(l))} className="max-h-9 max-w-full object-contain" />
            </span>
          ))}
        </div>
      </div>
    </section>
  );
}

function HowItWorks() {
  const { t } = useI18n();
  const steps: [ReactNode, string, string][] = [
    [<Layers key="1" />, t('account.shop_how_1'), t('account.shop_how_1_desc')],
    [<Coins key="2" />, t('account.shop_how_2'), t('account.shop_how_2_desc')],
    [<Sparkles key="3" />, t('account.shop_how_3'), t('account.shop_how_3_desc')],
  ];
  return (
    <section className="border-y border-border bg-surface/60 py-14">
      <div className="mx-auto max-w-6xl px-4">
        <h2 className="text-center text-3xl font-bold tracking-tight text-text">{t('account.shop_how_title')}</h2>
        <ol className="mt-10 grid gap-6 md:grid-cols-3">
          {steps.map(([icon, title, desc], i) => (
            <li key={title} className="relative rounded-2xl border border-border bg-surface p-6">
              <span className="absolute -top-3 left-6 rounded-full bg-primary px-2.5 py-0.5 text-xs font-bold text-primary-fg">{i + 1}</span>
              <span className="flex size-11 items-center justify-center rounded-xl bg-primary-soft text-primary [&_svg]:size-5">{icon}</span>
              <h3 className="mt-4 text-lg font-semibold text-text">{title}</h3>
              <p className="mt-1 text-sm text-text-2">{desc}</p>
            </li>
          ))}
        </ol>
      </div>
    </section>
  );
}

function Devices() {
  const { t } = useI18n();
  const list: [ReactNode, string][] = [
    [<Tv key="tv" />, t('account.shop_dev_tv')], [<Smartphone key="ph" />, t('account.shop_dev_phone')], [<Laptop key="pc" />, t('account.shop_dev_pc')],
    [<MonitorPlay key="box" />, t('account.shop_dev_box')], [<Router key="mag" />, t('account.shop_dev_mag')], [<Globe key="web" />, t('account.shop_dev_web')],
  ];
  return (
    <section className="mx-auto max-w-6xl px-4 py-14">
      <div className="grid items-center gap-10 lg:grid-cols-2">
        <div>
          <span className="text-xs font-semibold tracking-[0.18em] text-primary uppercase">{t('account.shop_dev_kicker')}</span>
          <h2 className="mt-2 text-3xl font-bold tracking-tight text-text">{t('account.shop_dev_title')}</h2>
          <p className="mt-3 text-text-2">{t('account.shop_dev_sub')}</p>
          <Link to="/account/help" className="mt-4 inline-flex items-center gap-1 text-sm font-medium text-primary hover:underline">{t('account.shop_dev_guides')}<ArrowRight className="size-4" /></Link>
        </div>
        <div className="grid grid-cols-2 gap-3 sm:grid-cols-3">
          {list.map(([icon, label]) => (
            <div key={label} className="flex flex-col items-center gap-2 rounded-2xl border border-border bg-surface px-3 py-5 text-center transition hover:-translate-y-0.5 hover:border-primary/50 hover:shadow-md">
              <span className="text-primary [&_svg]:size-7">{icon}</span>
              <span className="text-sm font-medium text-text">{label}</span>
            </div>
          ))}
        </div>
      </div>
    </section>
  );
}

function PaymentStrip({ pay11, manual }: { pay11: boolean; manual: boolean }) {
  const { t } = useI18n();
  if (!pay11 && !manual) return null;
  return (
    <section className="mx-auto max-w-4xl px-4 py-6">
      <div className="flex flex-wrap items-center justify-center gap-x-8 gap-y-3 rounded-2xl border border-border bg-surface px-6 py-4 text-sm text-text-2">
        <span className="flex items-center gap-2 font-medium text-text"><ShieldCheck className="size-4 text-success" />{t('account.shop_pay_secure')}</span>
        {pay11 && <span className="flex items-center gap-2"><Bitcoin className="size-4 text-primary" />11Pay</span>}
        {manual && <span className="flex items-center gap-2"><Landmark className="size-4 text-primary" />{t('account.shop_pay_manual')}</span>}
        <span className="flex items-center gap-2"><RefreshCw className="size-4 text-primary" />{t('account.shop_trust_no_sub')}</span>
      </div>
    </section>
  );
}

function FinalCTA({ onPlans, trial, from }: { onPlans: () => void; trial: boolean; from: string }) {
  const { t } = useI18n();
  return (
    <section className="mx-auto max-w-5xl px-4 pt-4 pb-16">
      <div className="shop-grad relative overflow-hidden rounded-3xl px-6 py-12 text-center text-white">
        <div aria-hidden className="absolute -top-24 -right-24 size-72 rounded-full bg-white/10 blur-3xl" />
        <h2 className="text-3xl font-bold tracking-tight">{t('account.shop_cta_title')}</h2>
        <p className="mx-auto mt-2 max-w-xl text-white/80">{from ? t('account.shop_cta_sub', { price: from }) : t('account.shop_sub')}</p>
        <div className="mt-6 flex flex-wrap justify-center gap-3">
          <Button className="h-11 bg-white px-6 text-[15px] text-shop-ink hover:bg-white/90" onClick={onPlans}>{t('account.shop_see_plans')}<ArrowRight className="size-4" /></Button>
          {trial && <a href="#trial" className={buttonClass({ className: 'h-11 border-white/30 bg-transparent px-6 text-[15px] text-white hover:bg-white/10' })}><Zap />{t('account.shop_try_free')}</a>}
        </div>
      </div>
    </section>
  );
}

export function defaultFAQ(t: (k: string) => string) {
  return [1, 2, 3, 4, 5].map((n) => ({ q: t(`account.shop_faq_q${n}`), a: t(`account.shop_faq_a${n}`) }));
}

// ---- frame: top navigation, footer -----------------------------------------------------------

/**
 * The whole shop in the brand colour (reseller brand, else the shop colour of
 * Payments › Shop, else the panel's primary): buttons, accents and the dark
 * heroes all derive from it (styles.css .shop-theme).
 */
export function shopColors(color?: string): CSSProperties | undefined {
  if (!color || !/^#[0-9a-fA-F]{6}$/.test(color)) return undefined;
  const n = parseInt(color.slice(1), 16);
  const lin = (c: number) => { c /= 255; return c <= 0.03928 ? c / 12.92 : Math.pow((c + 0.055) / 1.055, 2.4); };
  const lum = 0.2126 * lin(n >> 16) + 0.7152 * lin((n >> 8) & 255) + 0.0722 * lin(n & 255);
  const fg = lum > 0.4 ? '#0b1220' : '#ffffff'; // light brand colours get dark text
  // on the dark heroes a dark brand colour would vanish: lighten it there
  const dark = lum < 0.1;
  const pop = dark ? `color-mix(in oklab, ${color} 55%, white)` : color;
  return {
    '--shop': color, '--shop-fg': fg, '--shop-pop': pop, '--shop-pop-fg': dark ? '#0b1220' : fg,
    '--primary': color, '--primary-fg': fg,
    '--primary-hover': `color-mix(in oklab, ${color} 82%, black)`,
    '--primary-soft': `color-mix(in oklab, ${color} 13%, transparent)`,
    '--ring': `color-mix(in oklab, ${color} 35%, transparent)`,
  } as CSSProperties;
}

export function ShopFrame({ shop, cats, current, onCat, children }: {
  shop?: ShopInfo; cats: ShopCategory[]; current?: ShopCategory; onCat: (slug: string) => void; children: ReactNode;
}) {
  const { t } = useI18n();
  const { resolved, setPref } = useTheme();
  const brand = useBrand();
  const session = useSession();
  const signedIn = session.data?.type === 'customer';
  const [menu, setMenu] = useState(false);
  const { pathname } = useLocation();
  const resellerPage = pathname === '/shop/reseller';
  const faqPage = pathname === '/shop/faq';
  const links = shopLinks(shop);
  // a reseller's storefront sells lines: no reseller credits there
  const resellerOffer = !!shop?.reseller && !shop.storefront?.reseller;
  const support = storefrontSupport(shop);
  const legal = { terms: shop?.storefront?.legal.terms_url || shop?.options?.legal.terms_url, privacy: shop?.storefront?.legal.privacy_url || shop?.options?.legal.privacy_url, imprint: shop?.storefront?.legal.imprint_url };
  const trialHref = resellerPage || faqPage ? '/shop#trial' : '#trial';
  const go = (slug: string) => { setMenu(false); onCat(slug); };
  return (
    <div className="shop-theme min-h-dvh bg-bg" style={shopColors(brand?.color || shop?.color)}>
      {shop?.options?.announcement && <Announcement a={shop.options.announcement} />}
      <header className="sticky top-0 z-30 border-b border-border bg-surface/95 backdrop-blur">
        <div className="mx-auto flex h-16 max-w-6xl items-center gap-2 px-4">
          <ShopLink shop={shop} to="home" className="mr-2 min-w-0 shrink-0"><BrandMark fallback={shop?.server_name || 'IPTV'} /></ShopLink>
          <nav className="hidden flex-1 items-center gap-1 md:flex" aria-label={t('account.shop_nav')}>
            {links.ssr && <a href={links.plans} className="flex items-center gap-1.5 rounded-md px-3 py-2 text-sm font-medium text-text-2 transition-colors hover:bg-surface-2 hover:text-text [&_svg]:size-4"><Tv />{t('account.shop_cat_plans')}</a>}
            {!links.ssr && cats.map((c) => (
              <button key={c.slug} type="button" onClick={() => go(c.slug)} aria-current={current?.slug === c.slug ? 'page' : undefined}
                className={cn('flex items-center gap-1.5 rounded-md px-3 py-2 text-sm font-medium transition-colors [&_svg]:size-4',
                  current?.slug === c.slug ? 'bg-primary-soft text-primary' : 'text-text-2 hover:bg-surface-2 hover:text-text')}>
                {ICONS[c.icon] ?? <Tv />}{catLabel(c, t)}
              </button>
            ))}
            {resellerOffer && (
              <Link to="/shop/reseller" aria-current={resellerPage ? 'page' : undefined}
                className={cn('flex items-center gap-1.5 rounded-md px-3 py-2 text-sm font-medium transition-colors [&_svg]:size-4', resellerPage ? 'bg-primary-soft text-primary' : 'text-text-2 hover:bg-surface-2 hover:text-text')}>
                <Briefcase />{t('account.shop_nav_reseller')}
              </Link>
            )}
            <Link to="/shop/faq" aria-current={faqPage ? 'page' : undefined}
              className={cn('rounded-md px-3 py-2 text-sm font-medium transition-colors', faqPage ? 'bg-primary-soft text-primary' : 'text-text-2 hover:bg-surface-2 hover:text-text')}>{t('account.shop_faq')}</Link>
          </nav>
          <div className="flex-1 md:hidden" />
          <div className="hidden sm:block"><LanguageMenu compact /></div>
          <Button variant="ghost" size="icon-sm" aria-label={t('account.theme')} icon={resolved === 'dark' ? <Sun /> : <Moon />}
            onClick={() => setPref(resolved === 'dark' ? 'light' : 'dark')} />
          <Link to="/account" className="hidden items-center gap-1.5 rounded-md px-3 py-2 text-sm font-medium text-text-2 hover:bg-surface-2 hover:text-text sm:flex">
            <UserRound className="size-4" />{signedIn ? t('account.my_lines') : t('account.login')}
          </Link>
          {(shop?.trial || shop?.trial_url) && <span className="hidden sm:contents"><a href={trialHref} className={buttonClass({ variant: 'primary', size: 'sm' })}><Zap />{t('account.shop_try_free')}</a></span>}
          <Button variant="ghost" size="icon-sm" className="md:hidden" aria-label={t('account.shop_menu')} aria-expanded={menu}
            icon={menu ? <X /> : <MenuIcon />} onClick={() => setMenu((m) => !m)} />
        </div>
        {menu && (
          <nav className="border-t border-border bg-surface px-4 py-3 md:hidden" aria-label={t('account.shop_nav')}>
            <div className="grid gap-1">
              {links.ssr && <a href={links.plans} className="flex items-center gap-2 rounded-md px-3 py-2.5 text-sm font-medium text-text [&_svg]:size-4"><Tv />{t('account.shop_cat_plans')}</a>}
              {!links.ssr && cats.map((c) => (
                <button key={c.slug} type="button" onClick={() => go(c.slug)}
                  className={cn('flex items-center gap-2 rounded-md px-3 py-2.5 text-left text-sm font-medium [&_svg]:size-4', current?.slug === c.slug ? 'bg-primary-soft text-primary' : 'text-text')}>
                  {ICONS[c.icon] ?? <Tv />}{catLabel(c, t)}
                </button>
              ))}
              {resellerOffer && <Link to="/shop/reseller" onClick={() => setMenu(false)} className={cn('flex items-center gap-2 rounded-md px-3 py-2.5 text-sm font-medium [&_svg]:size-4', resellerPage ? 'bg-primary-soft text-primary' : 'text-text')}><Briefcase />{t('account.shop_nav_reseller')}</Link>}
              <Link to="/shop/faq" onClick={() => setMenu(false)} className={cn('rounded-md px-3 py-2.5 text-sm font-medium', faqPage ? 'bg-primary-soft text-primary' : 'text-text')}>{t('account.shop_faq')}</Link>
              <Link to="/account" className="rounded-md px-3 py-2.5 text-sm font-medium text-text">{signedIn ? t('account.my_lines') : t('account.login')}</Link>
              {(shop?.trial || shop?.trial_url) && <a href={trialHref} onClick={() => setMenu(false)} className={buttonClass({ variant: 'primary', className: 'mt-1 w-full justify-center' })}><Zap />{t('account.shop_try_free')}</a>}
              <div className="pt-2 sm:hidden"><LanguageMenu compact /></div>
            </div>
          </nav>
        )}
      </header>
      <main>{children}</main>
      <footer className="border-t border-border bg-surface">
        <div className="mx-auto flex max-w-6xl flex-wrap items-center gap-x-6 gap-y-2 px-4 py-6 text-sm text-text-2">
          <span className="font-medium text-text">{brand?.name || shop?.server_name}</span>
          {support ? <span className="inline-flex flex-wrap items-center gap-x-2 gap-y-1">{t('account.support')}: <SupportContacts support={support} /></span>
            : brand?.support && <span>{t('account.support')}: {brand.support}</span>}
          <span className="flex-1" />
          <Link to="/account" className="hover:text-text">{t('account.my_lines')}</Link>
          <Link to="/shop/faq" className="hover:text-text">{t('account.shop_faq')}</Link>
          <Link to="/status" className="hover:text-text">{t('account.st_link')}</Link>
          <Link to="/account/help" className="hover:text-text">{t('account.st_help_center')}</Link>
          {legal.terms && <a href={legal.terms} target="_blank" rel="noreferrer" className="hover:text-text">{t('account.sf_terms')}</a>}
          {legal.privacy && <a href={legal.privacy} target="_blank" rel="noreferrer" className="hover:text-text">{t('account.sf_privacy')}</a>}
          {legal.imprint && <a href={legal.imprint} target="_blank" rel="noreferrer" className="hover:text-text">{t('account.sf_imprint')}</a>}
        </div>
      </footer>
    </div>
  );
}

// ---- plan cards ---------------------------------------------------------------------------------

function PlanGrid({ plans, currency, onChoose, stats }: { plans: ShopPlan[]; currency: string; onChoose: (p: ShopPlan) => void; stats?: ShopInfo['stats'] }) {
  const { t } = useI18n();
  const lines = plans.filter((p) => p.kind === 'line');
  // Restream: one section per kind (live, VOD), each with its figures, trial and tiers.
  const kinds = (['live', 'vod'] as const).filter((k) => plans.some((p) => p.kind === 'restream' && (p.restream_kind ?? 'live') === k));
  return (
    <div className="space-y-16">
      {lines.length > 0 && <LineGrid plans={lines} currency={currency} onChoose={onChoose} />}
      {kinds.map((k) => (
        <section key={k} id={`restream-${k}`} className="scroll-mt-20 space-y-5">
          {kinds.length > 1 && (
            // a banner per kind in the brand colour (the gradient runs the other way for VOD)
            <div className={cn('relative isolate flex items-center gap-5 overflow-hidden rounded-2xl px-6 py-7 text-white sm:px-8',
              k === 'vod' ? 'shop-grad-r' : 'shop-grad')}>
              <div aria-hidden className={cn('absolute -top-16 -right-10 -z-10 size-64 rounded-full blur-3xl', 'bg-shop-light/20')} />
              <span aria-hidden className="absolute -right-4 -bottom-8 -z-10 text-white/[0.06] [&_svg]:size-44">{k === 'vod' ? <Film /> : <Radio />}</span>
              <span className={cn('flex size-14 shrink-0 items-center justify-center rounded-2xl bg-shop-pop text-shop-pop-fg shadow-lg ring-1 ring-white/20 [&_svg]:size-7')}>
                {k === 'vod' ? <Film /> : <Radio />}
              </span>
              <div className="min-w-0">
                <h3 className="text-2xl font-extrabold tracking-tight sm:text-3xl">{t(k === 'vod' ? 'account.shop_rs_vod' : 'account.shop_rs_live')}</h3>
                <p className="mt-1 text-sm text-white/75 sm:text-base">{t(k === 'vod' ? 'account.shop_rs_vod_sub' : 'account.shop_rs_live_sub')}</p>
              </div>
            </div>
          )}
          {stats && <Stats stats={stats} live={k === 'live'} vod={k === 'vod'} />}
          <RestreamGrid plans={plans.filter((p) => p.kind === 'restream' && (p.restream_kind ?? 'live') === k)} currency={currency} onChoose={onChoose} />
        </section>
      ))}
    </div>
  );
}

function RestreamGrid({ plans, currency, onChoose }: { plans: ShopPlan[]; currency: string; onChoose: (p: ShopPlan) => void }) {
  const { t, lang } = useI18n();
  const trials = plans.filter((p) => (p.trial_days ?? 0) > 0);
  const tiers = plans.filter((p) => !(p.trial_days ?? 0)).sort((a, b) => a.max_connections - b.max_connections);
  return (
    <div className="space-y-6">
      {trials.length > 0 && (
        <div className={cn('grid gap-4', trials.length > 1 && 'lg:grid-cols-2')}>
          {trials.map((p) => (
            <div key={p.id} className="relative flex flex-col gap-5 overflow-hidden rounded-2xl border border-primary/40 bg-gradient-to-r from-primary-soft via-surface to-surface p-6 sm:flex-row sm:items-center">
              <span className="flex size-14 shrink-0 items-center justify-center rounded-2xl bg-primary text-primary-fg shadow-lg [&_svg]:size-7"><Zap /></span>
              <div className="min-w-0 flex-1">
                <div className="text-xs font-semibold tracking-wide text-primary uppercase">{t('account.shop_trial_badge', { days: p.trial_days ?? 0, n: p.max_connections })}</div>
                <div className="mt-1 text-lg font-semibold text-text">{p.name}</div>
                <p className="mt-1 text-sm text-text-2">{t('account.shop_rs_trial_desc', { days: p.trial_days ?? 0, n: p.max_connections })}</p>
              </div>
              <div className="flex flex-wrap items-center gap-5 sm:shrink-0">
                <div className="text-right">
                  <div className="text-4xl font-extrabold tracking-tight text-text">{fmtMoney(p.price_cents, currency, lang)}</div>
                  <div className="text-xs text-muted">{t('account.shop_rs_trial_once')}</div>
                </div>
                <Button variant="primary" className="h-11 px-5" onClick={() => onChoose(p)}>{t('account.shop_rs_trial_cta')}<ArrowRight className="size-4" /></Button>
              </div>
            </div>
          ))}
        </div>
      )}
      {tiers.length > 0 && (
        <div className="grid items-stretch gap-4 sm:grid-cols-2 lg:grid-cols-4">
          {tiers.map((p) => {
            const per = p.price_cents / Math.max(1, p.max_connections);
            const auto = p.restream_kind === 'vod'
              ? [t('account.shop_f_vod_catalog'), t('account.shop_f_vod_stable'), t('account.shop_f_instant')]
              : [t('account.shop_f_low_latency'), t('account.shop_f_direct_feed'), t('account.shop_f_instant')];
            return (
              <div key={p.id} className={cn('relative flex flex-col rounded-xl border bg-surface p-5', p.featured ? 'border-primary shadow-lg ring-2 ring-primary/30' : 'border-border hover:shadow-md')}>
                {p.featured && (
                  <span className="absolute -top-3 left-1/2 flex -translate-x-1/2 items-center gap-1 rounded-full bg-primary px-3 py-1 text-xs font-semibold whitespace-nowrap text-primary-fg">
                    <Sparkles className="size-3.5" />{t('account.shop_popular')}
                  </span>
                )}
                <h3 className="font-semibold text-text">{t('account.shop_n_connections', { n: p.max_connections.toLocaleString(lang) })}</h3>
                <p className="text-xs text-muted">{p.name}</p>
                <div className="mt-4">
                  <span className="text-4xl font-bold tracking-tight text-text">{fmtMoney(per, currency, lang)}</span>
                  <span className="text-sm text-muted"> / {t('account.shop_per_connection')}</span>
                </div>
                <p className="mt-1 text-sm text-text-2">{t('account.shop_per_month_total', { total: fmtMoney(p.price_cents, currency, lang) })}</p>
                <Button variant={p.featured ? 'primary' : 'secondary'} className="mt-5 w-full" onClick={() => onChoose(p)}>{t('account.shop_buy_now')}<ArrowRight className="size-4" /></Button>
                <ul className="mt-5 space-y-2 border-t border-border pt-4 text-sm text-text-2">
                  {[...p.features, ...auto].map((x) => <li key={x} className="flex gap-2"><Check className="mt-0.5 size-4 shrink-0 text-success" />{x}</li>)}
                </ul>
              </div>
            );
          })}
        </div>
      )}
    </div>
  );
}

/** Real figures of the catalogue (no invented numbers). */
function Stats({ stats, live, vod }: { stats: CatalogStats; live: boolean; vod: boolean }) {
  const { t, lang } = useI18n();
  const all: [boolean, number | undefined, string, ReactNode][] = [
    [live, stats.channels, 'account.shop_stat_channels', <Tv key="c" />],
    [live, stats.live_categories, 'account.shop_stat_live_categories', <Layers key="lc" />],
    [live, stats.channels_247, 'account.shop_stat_247', <Clock key="247" />],
    [vod, stats.movies, 'account.shop_stat_movies', <Film key="m" />],
    [vod, stats.series, 'account.shop_stat_series', <MonitorPlay key="s" />],
    [vod, stats.episodes, 'account.shop_stat_episodes', <Radio key="e" />],
    [vod, stats.vod_categories, 'account.shop_stat_vod_categories', <Layers key="vc" />],
  ];
  const items = all.filter(([on, n]) => on && (n ?? 0) > 0);
  if (!items.length) return null;
  return (
    <div className={cn('grid gap-3 sm:grid-cols-2', items.length >= 4 ? 'lg:grid-cols-4' : items.length === 3 ? 'lg:grid-cols-3' : '')}>
      {items.map(([, n, label, icon]) => (
        <div key={label} className="flex items-center gap-4 rounded-2xl border border-border bg-surface px-5 py-4">
          <span className="flex size-11 shrink-0 items-center justify-center rounded-xl bg-primary-soft text-primary [&_svg]:size-5">{icon}</span>
          <div className="min-w-0">
            <div className="text-2xl font-extrabold tracking-tight text-text tabular">{(n ?? 0).toLocaleString(lang)}</div>
            <div className="text-xs font-semibold tracking-wide text-muted uppercase">{t(label)}</div>
          </div>
        </div>
      ))}
    </div>
  );
}

function LineGrid({ plans: allPlans, currency, onChoose }: { plans: ShopPlan[]; currency: string; onChoose: (p: ShopPlan) => void }) {
  const { t, lang } = useI18n();
  // Packages for several screens: a switcher instead of one long row of cards.
  const screens = [...new Set(allPlans.map((p) => p.max_connections))].sort((a, b) => a - b);
  const [scr, setScr] = useState(() => allPlans.find((p) => p.featured)?.max_connections ?? screens[0]);
  const byScreens = screens.length > 1 ? allPlans.filter((p) => p.max_connections === scr) : allPlans;
  // A package sold for several periods: a switcher per period (1 month, 3 months …) instead of every card at once.
  const termOf = (p: ShopPlan) => p.months ?? monthsOf(p);
  const severalPeriods = byScreens.some((p, i) => byScreens.findIndex((x) => x.id === p.id) !== i);
  const terms = severalPeriods ? [...new Set(byScreens.map(termOf))].sort((a, b) => a - b) : [];
  const [termPick, setTerm] = useState<number | null>(null);
  const term = termPick !== null && terms.includes(termPick) ? termPick : termOf(byScreens.find((p) => p.featured) ?? byScreens[0] ?? allPlans[0]);
  const plans = terms.length > 1 ? byScreens.filter((p) => termOf(p) === term) : byScreens;
  const sorted = [...plans].sort((a, b) => (a.kind === 'line' && b.kind === 'line' ? (a.duration_days ?? 0) - (b.duration_days ?? 0) || a.max_connections - b.max_connections : a.price_cents - b.price_cents));
  return (
    <div>
    {screens.length > 1 && (
      <div className="mb-8 flex justify-center">
        <div role="tablist" className="inline-flex rounded-full border border-border bg-surface p-1 shadow-sm">
          {screens.map((n) => (
            <button key={n} type="button" role="tab" aria-selected={scr === n} onClick={() => setScr(n)}
              className={cn('flex items-center gap-1.5 rounded-full px-4 py-1.5 text-sm font-medium transition-colors', scr === n ? 'bg-primary text-primary-fg shadow' : 'text-text-2 hover:text-text')}>
              <Tv className="size-4" />{t(n > 1 ? 'account.shop_f_screens' : 'account.shop_f_screen', { n: n || '∞' })}
            </button>
          ))}
        </div>
      </div>
    )}
    {terms.length > 1 && (
      <div className="mb-8 flex justify-center">
        <div role="tablist" aria-label={t('account.shop_period')} className="inline-flex max-w-full flex-wrap justify-center gap-1 rounded-3xl border border-border bg-surface p-1 shadow-sm">
          {terms.map((m) => {
            const days = byScreens.find((p) => termOf(p) === m)?.duration_days ?? 0;
            return (
              <button key={m} type="button" role="tab" aria-selected={term === m} onClick={() => setTerm(m)}
                className={cn('rounded-full px-4 py-1.5 text-sm font-medium transition-colors', term === m ? 'bg-primary text-primary-fg shadow' : 'text-text-2 hover:text-text')}>
                {m === 0 ? t('account.n_days', { n: days }) : periodName(t, m)}
              </button>
            );
          })}
        </div>
      </div>
    )}
    <div className={cn('grid items-stretch gap-5 sm:grid-cols-2', sorted.length >= 4 ? 'lg:grid-cols-4' : sorted.length === 3 ? 'lg:grid-cols-3' : '')}>
      {sorted.map((p) => {
        const m = monthsOf(p);
        const save = savingPct(p, byScreens);
        const auto = [
          p.channels > 0 ? t('account.shop_f_channels', { n: p.channels.toLocaleString(lang) }) : null,
          p.kind === 'restream' ? t('account.n_restream_conn', { n: p.max_connections }) : t(p.max_connections > 1 ? 'account.shop_f_screens' : 'account.shop_f_screen', { n: p.max_connections || '∞' }),
          p.kind === 'restream' ? t('account.shop_f_restream') : t('account.shop_f_devices'),
          t('account.shop_f_epg'),
        ].filter(Boolean) as string[];
        return (
          <div key={planKey(p)}
            className={cn('relative flex flex-col rounded-2xl border p-6 transition-all',
              p.featured ? 'border-primary bg-gradient-to-b from-primary-soft to-surface shadow-xl ring-2 ring-primary/30 lg:-my-3 lg:py-9'
                : 'border-border bg-surface hover:-translate-y-1 hover:border-primary/40 hover:shadow-lg')}>
            {(p.featured || p.badge) && (
              <span className="absolute -top-3 left-1/2 flex -translate-x-1/2 items-center gap-1 rounded-full bg-primary px-3 py-1 text-xs font-semibold whitespace-nowrap text-primary-fg">
                <Sparkles className="size-3.5" />{p.badge || t('account.shop_popular')}
              </span>
            )}
            <div className="flex items-start justify-between gap-2">
              <div className="min-w-0"><h3 className="font-semibold text-text">{p.name}</h3>{p.tagline && <p className="text-xs text-text-2">{p.tagline}</p>}</div>
              {(p.compare_cents ?? 0) > p.price_cents ? <span className="shrink-0 rounded-full bg-success-soft px-2 py-0.5 text-xs font-semibold text-success">−{Math.round((1 - p.price_cents / p.compare_cents!) * 100)} %</span>
                : save > 0 && <span className="shrink-0 rounded-full bg-success-soft px-2 py-0.5 text-xs font-semibold text-success">{t('account.shop_save', { n: save })}</span>}
            </div>
            <div className="mt-4">
              {(p.compare_cents ?? 0) > p.price_cents && <span className="mr-2 text-lg text-muted line-through">{fmtMoney(Math.round(p.compare_cents! / Math.max(1, monthsOf(p))), currency, lang)}</span>}
              <span className="text-4xl font-extrabold tracking-tight break-words text-text sm:text-5xl">{fmtMoney(Math.round(perMonth(p)), currency, lang)}</span>
              {(p.kind === 'restream' || m >= 1) && <span className="text-sm text-muted"> / {t('account.month')}</span>}
            </div>
            <p className="mt-1 min-h-5 text-sm text-text-2">
              {p.kind === 'restream' ? t('account.shop_restream_period')
                : m > 1 ? t('account.shop_billed', { total: fmtMoney(p.price_cents, currency, lang), n: m })
                  : m === 1 ? t('account.shop_billed_one') : t('account.n_days', { n: p.duration_days ?? 0 })}
            </p>
            <Button variant={p.featured ? 'primary' : 'secondary'} className="mt-5 w-full" onClick={() => onChoose(p)}>
              {t('account.shop_choose')}<ArrowRight className="size-4" />
            </Button>
            {p.first_only && <p className="mt-2 text-center text-xs font-medium text-primary">{t('account.shop_first_only')}</p>}
            <ul className="mt-5 space-y-2 border-t border-border pt-4 text-sm text-text-2">
              {[...p.features, ...auto].map((f) => <li key={f} className="flex gap-2"><Check className="mt-0.5 size-4 shrink-0 text-success" />              {f}</li>)}
            </ul>
          </div>
        );
      })}
    </div>
    </div>
  );
}

// ---- trial, FAQ ------------------------------------------------------------------------------

function TrialSection({ trials, signup }: { trials: TrialInfo[]; signup: boolean }) {
  const { t } = useI18n();
  const session = useSession();
  const customer = session.data?.type === 'customer' ? session.data.customer : undefined;
  if (customer?.trial_used) return null;
  return (
    <section id="trial" className="mx-auto max-w-3xl scroll-mt-20 px-4 py-8">
      <h2 className="mb-4 text-center text-3xl font-bold tracking-tight text-text">{t('account.shop_trial_title')}</h2>
      <TrialCard trials={trials} verified={!!customer?.email_verified} signedIn={!!customer} signup={signup} />
    </section>
  );
}

/** The free trial of a storefront that sells through another shop: asked for there. */
function ExternalTrial({ url }: { url: string }) {
  const { t } = useI18n();
  return (
    <section id="trial" className="mx-auto max-w-3xl scroll-mt-20 px-4 py-8 text-center">
      <h2 className="mb-4 text-3xl font-bold tracking-tight text-text">{t('account.shop_trial_title')}</h2>
      <a href={withVisitTags(url)} onClick={() => track('trial')} rel="nofollow noopener" className={buttonClass({ variant: 'primary', className: 'h-11 px-6' })}><Zap />{t('account.shop_try_free')}</a>
    </section>
  );
}

export function FAQ({ items, heading = true }: { items: { q: string; a: string }[]; heading?: boolean }) {
  const { t } = useI18n();
  const [open, setOpen] = useState<number | null>(0);
  return (
    <section id="faq" className="mx-auto max-w-5xl scroll-mt-20 px-4 py-14">
      {heading && <h2 className="mb-8 text-center text-3xl font-bold tracking-tight text-text">{t('account.shop_faq_title')}</h2>}
      <div className="grid items-start gap-3 md:grid-cols-2">
        {items.map((f, i) => (
          <div key={i} className={cn('rounded-xl border bg-surface transition-colors', open === i ? 'border-primary/50 shadow-sm' : 'border-border')}>
            <button type="button" className="flex w-full items-center justify-between gap-3 px-5 py-4 text-left font-medium text-text" aria-expanded={open === i}
              onClick={() => setOpen(open === i ? null : i)}>
              {f.q}<ChevronDown className={cn('size-5 shrink-0 text-muted transition-transform', open === i && 'rotate-180')} />
            </button>
            {open === i && <p className="px-5 pb-4 text-sm whitespace-pre-wrap text-text-2">{f.a}</p>}
          </div>
        ))}
      </div>
    </section>
  );
}

// ---- after the order -------------------------------------------------------------------------

interface ShopOrder extends CustomerOrder { line_kind: string; error: string; access?: Access }

export function ShopOrderPage() {
  const { t, lang } = useI18n();
  const { ref } = useParams();
  const shop = useShop();
  const order = useQuery({
    queryKey: ['shop-order', ref],
    queryFn: () => api<ShopOrder>('GET', `/api/shop/order/${ref}`),
    refetchInterval: (q) => (q.state.data && q.state.data.status !== 'pending' ? false : 5000),
  });
  const o = order.data;
  const processing = o?.status === 'pending' && o.invoice_status === 'Processing';
  // Cross-selling: the other categories of the shop.
  const others = useMemo(() => (shop.data?.categories ?? []).filter((c) => !(o?.line_kind === 'restream' ? c.plans.every((p) => p.kind === 'restream') : false)).slice(0, 3), [shop.data, o?.line_kind]);
  return (
    <ShopFrame shop={shop.data} cats={shop.data?.categories ?? []} current={undefined} onCat={(slug) => { window.location.href = `/shop/${slug}`; }}>
      <div className="mx-auto max-w-2xl space-y-5 px-4 py-10">
        {order.isLoading && <div className="space-y-5" aria-busy="true"><Skeleton className="h-40" /><Skeleton className="h-64" /></div>}
        {order.error && <Alert tone="danger">{(order.error as Error).message}</Alert>}
        {o && (
          <Card>
            <CardBody className="space-y-4">
              <div className="flex items-start gap-3">
                {o.status === 'paid' ? <CheckCircle2 className="size-8 shrink-0 text-success" />
                  : o.status === 'pending' ? <Clock className="size-8 shrink-0 text-primary" /> : <XCircle className={cn('size-8 shrink-0', closedManual(o) ? 'text-muted' : 'text-danger')} />}
                <div>
                  <h1 className="text-xl font-semibold tracking-tight text-text">{t(processing ? 'account.order_processing' : orderLabel(o))}</h1>
                  <p className="text-sm text-text-2">{o.description} · {fmtMoney(o.amount_cents, o.currency, lang)}</p>
                </div>
              </div>
              {o.status === 'pending' && o.billed_externally && <p className="text-sm text-text-2">{t('account.order_billed_ext')}</p>}
              {o.status === 'pending' && o.method === 'manual' && !o.billed_externally && <ManualPayment info={o.manual_info} ref8={o.ref.slice(0, 8)} amount={fmtMoney(o.amount_cents, o.currency, lang)} />}
              {o.status === 'pending' && o.method !== 'manual' && !o.billed_externally && <p className="text-sm text-text-2">{t(processing ? 'account.order_processing_desc' : 'account.order_pending_desc')}</p>}
              {o.status === 'pending' && !processing && webLink(o.checkout_url) && <a href={webLink(o.checkout_url)} className={buttonClass({ variant: 'primary' })}>{t('account.order_pay_now')}</a>}
              {(o.status === 'expired' || o.status === 'invalid') && <ShopLink shop={shop.data} to="plans" className={buttonClass()}>{t('account.order_again')}</ShopLink>}
              {o.status === 'failed' && <Alert tone="danger">{t('account.order_failed_desc')}</Alert>}
              {o.status === 'paid' && shop.data?.options?.success_note && <p className="rounded-md bg-success/10 p-3 text-sm whitespace-pre-wrap text-text">{shop.data.options.success_note}</p>}
            </CardBody>
          </Card>
        )}
        {o?.access && (
          <Card>
            <CardHeader icon={<KeyRound />} title={t('account.your_access')} description={t('account.your_access_sub')} />
            <CardBody className="space-y-4">
              <AccessView a={o.access} />
              <p className="text-[13px] text-muted">{t('account.access_in_account')}</p>
              <Link to={o.user_id ? `/account/lines/${o.user_id}` : '/account'} className={buttonClass({ variant: 'primary' })}>{t('account.to_line')}</Link>
            </CardBody>
          </Card>
        )}
        {o?.status === 'paid' && others.length > 0 && (
          <section className="space-y-3">
            <h2 className="text-base font-semibold text-text">{t('account.shop_more_title')}</h2>
            <div className="grid gap-3 sm:grid-cols-3">
              {others.map((c) => (
                <Link key={c.slug} to={`/shop/${c.slug}`} className="rounded-lg border border-border bg-surface p-4 transition-colors hover:border-primary">
                  <span className="text-primary [&_svg]:size-5">{ICONS[c.icon] ?? <Tv />}</span>
                  <div className="mt-2 font-medium text-text">{catLabel(c, t)}</div>
                  <div className="text-[13px] text-text-2">{t('account.shop_from', { price: fmtMoney(Math.round(Math.min(...c.plans.map(perMonth))), shop.data?.currency ?? 'EUR', lang) })}</div>
                </Link>
              ))}
            </div>
            <p className="text-[13px] text-muted">{t('account.shop_more_desc')}</p>
          </section>
        )}
      </div>
    </ShopFrame>
  );
}

// ---- reseller page -----------------------------------------------------------------------------

/** Becoming a reseller: what the panel offers, the credit packs and what packages cost in credits. */
export function ResellerPage() {
  const { t, lang } = useI18n();
  const shop = useShop();
  const brand = useBrand();
  const nav = useNavigate();
  const s = shop.data;
  const r = s?.storefront?.reseller ? undefined : s?.reseller; // a reseller's storefront does not sell reseller credits
  const cur = r?.currency ?? 'EUR';
  const support = storefrontSupport(s);
  const benefits: [ReactNode, string, string][] = [
    [<MonitorPlay />, t('account.rs_b_panel'), t('account.rs_b_panel_desc')],
    [<Layers />, t('account.rs_b_subs'), t('account.rs_b_subs_desc')],
    [<Palette />, t('account.rs_b_brand'), t('account.rs_b_brand_desc')],
    [<Coins />, t('account.rs_b_credits'), t('account.rs_b_credits_desc')],
  ];
  return (
    <ShopFrame shop={s} cats={s?.categories ?? []} onCat={(slug) => nav(`/shop/${slug}`)}>
      <ResellerHero shop={s} />
      {s && !r && (
        <div className="mx-auto max-w-xl py-16 text-center text-text-2">{t('account.rs_closed')}</div>
      )}
      {r && (
        <>
          <section className="mx-auto grid max-w-6xl gap-4 px-4 py-12 sm:grid-cols-2 lg:grid-cols-4">
            {benefits.map(([icon, title, desc]) => (
              <div key={title} className="rounded-xl border border-border bg-surface p-5">
                <span className="flex size-10 items-center justify-center rounded-lg bg-primary-soft text-primary [&_svg]:size-5">{icon}</span>
                <h3 className="mt-3 font-semibold text-text">{title}</h3>
                <p className="mt-1 text-sm text-text-2">{desc}</p>
              </div>
            ))}
          </section>
          {r.packs.length > 0 && (
            <section id="packs" className="mx-auto max-w-6xl scroll-mt-20 px-4 py-8">
              <h2 className="mb-6 text-center text-3xl font-bold tracking-tight text-text">{t('account.rs_packs')}</h2>
              <div className={cn('grid gap-4 sm:grid-cols-2', r.packs.length >= 4 ? 'lg:grid-cols-4' : 'lg:grid-cols-3')}>
                {r.packs.map((p) => (
                  <div key={p.id} className="flex flex-col rounded-xl border border-border bg-surface p-5">
                    <h3 className="font-semibold text-text">{p.name}</h3>
                    <div className="mt-3 text-4xl font-bold tracking-tight text-text">{p.credits.toLocaleString(lang)}<span className="ml-1.5 text-base font-medium text-muted">{t('account.rs_credits')}</span></div>
                    <div className="mt-2 text-lg font-semibold text-text">{fmtMoney(p.price_cents, cur, lang)}</div>
                    <div className="text-sm text-text-2">{t('account.rs_per_credit', { price: fmtMoney(p.price_cents / Math.max(1, p.credits), cur, lang) })}</div>
                  </div>
                ))}
              </div>
            </section>
          )}
          {r.credits.length > 0 && (
            <section className="mx-auto max-w-3xl px-4 py-8">
              <h2 className="mb-2 text-center text-3xl font-bold tracking-tight text-text">{t('account.rs_costs')}</h2>
              <p className="mb-5 text-center text-sm text-text-2">{t('account.rs_costs_sub')}</p>
              <div className="divide-y divide-border rounded-xl border border-border bg-surface">
                {r.credits.map((c) => (
                  <div key={c.name} className="flex items-center justify-between gap-3 px-5 py-3 text-sm">
                    <span className="text-text">{c.name}</span>
                    <span className="font-semibold text-text tabular">{c.credits === 1 ? t('account.rs_one_credit') : t('account.rs_n_credits', { n: c.credits })}</span>
                  </div>
                ))}
              </div>
            </section>
          )}
          <section id="contact" className="mx-auto max-w-3xl scroll-mt-20 px-4 pt-4 pb-14">
            <div className="shop-grad rounded-2xl p-8 text-center text-white">
              <MessageCircle className="mx-auto size-8 text-shop-light" />
              <h2 className="mt-3 text-2xl font-bold">{t('account.rs_cta')}</h2>
              <p className="mx-auto mt-2 max-w-lg text-white/80">{t('account.rs_cta_sub')}</p>
              {support ? <p className="mt-4 text-lg font-semibold"><SupportContacts support={support} className="justify-center" /></p>
                : brand?.support && <p className="mt-4 text-lg font-semibold whitespace-pre-wrap">{brand.support}</p>}
            </div>
          </section>
        </>
      )}
    </ShopFrame>
  );
}

/** The bar above the shop (Shop & Payment → Shop → Announcement). */
function Announcement({ a }: { a: { text: string; link: string; tone: string } }) {
  const tone = a.tone === 'success' ? 'bg-success text-success-fg' : a.tone === 'warning' ? 'bg-warning text-warning-fg' : 'bg-primary text-primary-fg';
  const inner = <span className="mx-auto block max-w-6xl px-4 py-2 text-center text-sm font-medium">{a.text}{a.link && <span className="ml-1.5 underline">→</span>}</span>;
  return a.link ? <a href={a.link} className={cn('block', tone)}>{inner}</a> : <div className={tone}>{inner}</div>;
}
