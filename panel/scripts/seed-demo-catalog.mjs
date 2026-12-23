// Demo catalogue for seed-demo.sh: payments setup, line packages, restream
// packages (live and VOD), shop categories and texts. English is the main
// language; Turkish comes as translation. Runs again without duplicates, and
// renames the older German demo entries.
//
// Usage: PANEL=http://127.0.0.1:8080 TOKEN=... node scripts/seed-demo-catalog.mjs

const PANEL = process.env.PANEL ?? 'http://127.0.0.1:8080';
const TOKEN = process.env.TOKEN ?? 'admin-dev-token';
const UA = process.env.UA ?? 'Mozilla/5.0 (seed-demo)';

async function api(method, path, body) {
  const r = await fetch(`${PANEL}/api/admin/${path}`, {
    method, headers: { Authorization: `Bearer ${TOKEN}`, 'Content-Type': 'application/json', 'User-Agent': UA },
    body: body === undefined ? undefined : JSON.stringify(body),
  });
  const text = await r.text();
  if (!r.ok) throw new Error(`${method} ${path}: ${r.status} ${text}`);
  return text ? JSON.parse(text) : null;
}
const say = (s) => console.log(s);

// ---- bouquets
const bouquets = await api('GET', 'bouquets');
const bq = (...names) => bouquets.filter((b) => names.includes(b.name)).map((b) => b.id);
const BQ = bq('Germany', 'Türkiye', 'United Kingdom', 'English 24/7', '24/7 Cinema', 'Events', 'Kids');

// ---- trial package and payments setup
say('==> Payments setup');
let packages = await api('GET', 'packages');
const byName = (list, ...names) => list.find((p) => names.includes(p.name));
let trial = byName(packages, 'Trial · 24 hours', 'Test · 24 Stunden');
const trialBody = { name: 'Trial · 24 hours', duration_days: 1, max_connections: 1, credits: 0, is_trial: true, enabled: true };
trial = trial ? (await api('PATCH', `packages/${trial.id}`, trialBody), trial) : await api('POST', 'packages', trialBody);

const setup = await api('GET', 'billing');
await api('PUT', 'billing', {
  server_url: setup.server_url ?? '', store_id: setup.store_id ?? '', currency: 'EUR',
  credits_enabled: true, renew_enabled: true, shop_enabled: true, signup_enabled: true, manual_enabled: true,
  shop_info: 'All plans include German, Turkish and English channels, 24/7 cinema and live events. Pay by bank transfer – the line is active as soon as the payment arrives.',
  manual_info: 'Bank transfer to: IPTVOS Demo Ltd\nIBAN: DE00 0000 0000 0000 0000 00 (demo)\nReference: your order number',
  reminder_days: 3,
  restream_enabled: true,
  shop_headline: 'TV without limits',
  shop_subline: 'Over 1,000 live channels, events and 24/7 cinema – on Smart TV, phone, PC and MAG box.',
  shop_trust: 'Active right after payment\nNo subscription – no automatic renewal\nAll devices\nPersonal support on WhatsApp',
  shop_faq: [
    { q: 'How fast is my line active?', a: 'Right after the payment is confirmed. Your access data is in your account.' },
    { q: 'Is this a subscription?', a: 'No. Every plan runs for its period and ends by itself. You renew when you want.' },
    { q: 'Can I add more screens later?', a: 'Yes – choose extra connections in the checkout or when you renew.' },
  ],
  shop_translations: {
    tr: {
      headline: 'Sınırsız televizyon',
      subline: "1.000'den fazla canlı kanal, etkinlikler ve 7/24 sinema – Smart TV, telefon, PC ve MAG kutusunda.",
      trust: 'Ödemeden hemen sonra aktif\nAbonelik yok – otomatik yenileme yok\nTüm cihazlar\nWhatsApp üzerinden kişisel destek',
      faq: [
        { q: 'Hattım ne kadar hızlı aktif olur?', a: 'Ödeme onaylandıktan hemen sonra. Erişim bilgileriniz hesabınızdadır.' },
        { q: 'Bu bir abonelik mi?', a: 'Hayır. Her paket kendi süresi boyunca geçerlidir ve kendiliğinden sona erer. İstediğiniz zaman yenilersiniz.' },
        { q: 'Daha sonra ekran ekleyebilir miyim?', a: 'Evet – ödeme sırasında veya yenilerken ek bağlantı seçin.' },
      ],
    },
  },
});
say('    shop, renewals, credits, manual payment, restream');
// The free trial is set per storefront: every storefront of the operator without one offers the 24 h trial.
{
  const fronts = await api('GET', 'storefronts');
  for (const f of (fronts.storefronts ?? fronts ?? [])) {
    if (f.owner_id !== null || f.status === 'disabled' || (f.trial_package_ids ?? []).length) continue;
    await api('PUT', `storefronts/${f.id}`, { trial_package_ids: [trial.id] });
    say(`    ${f.name}: free 24h trial`);
  }
}

// ---- shop categories: IPTV packages and restream (live and VOD on one page)
say('==> Shop categories');
const CATS = [
  ['packages', ['all-channels', 'komplett'], 'IPTV Packages', 'tv', 'Every channel in every plan', 'German, Turkish, English, 24/7 cinema and all live events – on every device. More screens? Add extra connections in the checkout.',
    { name: 'IPTV Paketleri', headline: 'Her pakette tüm kanallar', description: 'Almanca, Türkçe, İngilizce, 7/24 sinema ve tüm canlı etkinlikler – her cihazda. Daha fazla ekran mı? Ödemede ek bağlantı ekleyin.' }],
  ['restream', ['restream'], 'Restream', 'radio', 'Restream for your servers', 'Live channels and VOD for your own panel – priced per connection and month, cheaper for longer periods.',
    { name: 'Restream', headline: 'Sunucularınız için restream', description: 'Kendi paneliniz için canlı kanallar ve VOD – bağlantı ve ay başına fiyat, uzun sürelerde daha ucuz.' }],
];
const catId = {};
let cats = await api('GET', 'shop/categories');
for (const [slug, legacy, name, icon, headline, description, tr] of CATS) {
  const body = { slug, name, icon, headline, description, enabled: true, translations: { tr } };
  const cur = cats.find((c) => c.slug === slug || legacy.includes(c.slug));
  if (cur) await api('PUT', `shop/categories/${cur.id}`, body);
  else say(`    ${name}`);
  catId[slug] = cur ? cur.id : (await api('POST', 'shop/categories', body)).id;
}
// We sell full packages only: no country or family categories.
for (const c of await api('GET', 'shop/categories')) {
  if (Object.values(catId).includes(c.id)) continue;
  await api('DELETE', `shop/categories/${c.id}`);
  say(`    ${c.name}: removed`);
}
await api('POST', 'shop/categories/order', { ids: CATS.map(([slug]) => catId[slug]) });

// ---- line packages: full packages; more screens are extra connections
say('==> Line packages');
// name, legacy names, days, connections, credits, price, featured, features, extra price, tr name, tr features
const PKGS = [
  ['Premium · 1 month', ['Standard · 1 month', 'Standard · 1 Monat'], 30, 1, 1, 999, false, 'Extend any time', 400, 'Premium · 1 ay', 'İstediğiniz zaman uzatın'],
  ['Premium · 3 months', ['Standard · 3 months', 'Standard · 3 Monate'], 90, 1, 3, 2699, false, '', 1000, 'Premium · 3 ay', ''],
  ['Premium · 6 months', ['Standard · 6 months', 'Standard · 6 Monate'], 180, 1, 5, 4999, false, '', 1800, 'Premium · 6 ay', ''],
  ['Premium · 12 months', ['Standard · 12 months', 'Standard · 12 Monate'], 365, 1, 9, 8999, true, 'Best price per month\nCatch-up for selected channels', 3000, 'Premium · 12 ay', 'Aylık en iyi fiyat\nSeçili kanallarda geri izleme'],
];
const EXTRA_MAX = 4; // up to 5 screens – the family plan
packages = await api('GET', 'packages');
const keepPkg = new Set([trial.id]);
for (const [name, legacy, days, conn, credits, price, featured, features, extraCents, trName, trFeatures] of PKGS) {
  const tr = { name: trName, ...(trFeatures ? { features: trFeatures } : {}) };
  const body = {
    name, duration_days: days, max_connections: conn, credits, price_cents: price, in_shop: true, enabled: true, bouquet_ids: BQ,
    shop_category_id: catId.packages, featured, features, extra_conn_cents: extraCents, extra_conn_max: EXTRA_MAX, translations: { tr },
  };
  const cur = byName(packages, name, ...legacy);
  if (cur) { await api('PATCH', `packages/${cur.id}`, body); keepPkg.add(cur.id); }
  else { keepPkg.add((await api('POST', 'packages', body)).id); say(`    ${name}`); }
}
// Older demo packages (country, family): no longer sold; their lines keep running.
for (const p of await api('GET', 'packages')) {
  if (keepPkg.has(p.id) || !p.enabled || p.is_trial) continue;
  await api('PATCH', `packages/${p.id}`, { enabled: false, in_shop: false, shop_category_id: 0 });
  say(`    ${p.name}: no longer sold`);
}

// ---- restream packages: live and VOD tiers (price per month), 3-day trials
say('==> Restream packages');
const LIVE = [[50, 300], [100, 275], [150, 250], [200, 225], [300, 200], [400, 190], [500, 180], [600, 170], [700, 160], [800, 150], [900, 140], [1000, 130]];
const VOD = [[50, 200], [100, 190], [200, 180], [300, 170], [400, 160], [500, 150], [750, 130], [1000, 100]];
const RS = [
  { name: 'Live Restream Trial', kind: 'live', conn: 10, cents: 500, trial: 3, tr: 'Canlı Restream Deneme', cat: 'restream' },
  ...LIVE.map(([n, per]) => ({ name: `Live Restream ${n}`, legacy: `Restream ${n}`, kind: 'live', conn: n, cents: n * per, tr: `Canlı Restream ${n}`, cat: 'restream', featured: n === 100 })),
  { name: 'VOD Restream Trial', kind: 'vod', conn: 10, cents: 500, trial: 3, tr: 'VOD Restream Deneme', cat: 'restream' },
  ...VOD.map(([n, per]) => ({ name: `VOD Restream ${n}`, kind: 'vod', conn: n, cents: n * per, tr: `VOD Restream ${n}`, cat: 'restream', featured: n === 100 })),
];
// Live packages: the bigger the package, the more off the VOD add-on.
const vodDiscount = (p) => (p.kind !== 'live' || p.trial ? 0 : p.conn >= 800 ? 25 : p.conn >= 500 ? 20 : p.conn >= 200 ? 15 : 10);
let restream = await api('GET', 'restream-packages');
const keep = new Set();
for (const p of RS) {
  const body = {
    name: p.name, max_connections: p.conn, price_cents: p.cents, enabled: true, in_shop: true, bouquet_ids: BQ, kind: p.kind, trial_days: p.trial ?? 0,
    vod_discount: vodDiscount(p), period_discounts: p.trial ? {} : { 2: 5, 3: 10, 6: 15, 12: 20 },
    shop_category_id: catId[p.cat], featured: !!p.featured, features: p.featured ? 'Most chosen by restreamers' : '',
    translations: { tr: { name: p.tr, ...(p.featured ? { features: 'Restreamcilerin en çok seçtiği' } : {}) } },
  };
  const cur = byName(restream, p.name, ...(p.legacy ? [p.legacy] : []));
  if (cur) { await api('PUT', `restream-packages/${cur.id}`, body); keep.add(cur.id); }
  else { keep.add((await api('POST', 'restream-packages', body)).id); say(`    ${p.name}`); }
}
// Older demo tiers that are no longer offered (lines may still use them).
for (const p of await api('GET', 'restream-packages')) {
  if (keep.has(p.id) || !p.enabled) continue;
  const { id, sort_order, created_at, line_count, ...rest } = p;
  await api('PUT', `restream-packages/${id}`, { ...rest, enabled: false, in_shop: false });
  say(`    ${p.name}: no longer offered`);
}
say('    live 50-1000 and VOD 50-1000 connections, 3-day trials (10 connections, €5)');
