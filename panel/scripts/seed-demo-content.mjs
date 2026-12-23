// Demo content for seed-demo.sh: live channel categories with channel numbers,
// ~75 live channels (free public test streams, logos from the built-in logo
// library, a few on a steady test stream, a few deliberately dead), VOD streams, bouquets,
// and the support side: staff accounts, saved replies, help articles, a
// resolved status incident, customer / reseller tickets in German, Turkish
// and English, and problem reports. Everything goes through the real API and
// is skipped when it exists already (matched by name / slug / subject).
//
// Usage: PANEL=http://127.0.0.1:8080 TOKEN=... node scripts/seed-demo-content.mjs [channels|support|all]
//   channels  categories, channels, bouquets (run before the catalogue so packages get the bouquets)
//   support   lines' bouquets, staff, tickets, incident, reports (needs the lines and customers)

const PANEL = process.env.PANEL ?? 'http://127.0.0.1:8080';
const TOKEN = process.env.TOKEN ?? 'admin-dev-token';
const UA = process.env.UA ?? 'Mozilla/5.0 (seed-demo)';
const DEMO_PASSWORD = process.env.DEMO_PASSWORD ?? 'Demo-4471-Panel';
const LINE_SECRET = process.env.LINE_SECRET ?? '7'; // a demo line's password: Line-<name>-<this> (seed-demo.sh)
const linePassword = (u) => (u === 'testuser' && LINE_SECRET === '7' ? 'testpass' : `Line-${u}-${LINE_SECRET}`); // testuser: seed.sh's on a dev system
const RESELLER_PATH = process.env.RESELLER_PATH ?? 'reseller';
const PHASE = process.argv[2] ?? 'all';

const say = (s) => console.log(s);

async function call(url, { method = 'GET', body, headers = {}, form } = {}) {
  const h = { 'User-Agent': UA, ...headers };
  let payload;
  if (form) { payload = new URLSearchParams(Object.fromEntries(Object.entries(form).map(([k, v]) => [k, fict(String(v))]))); h['Content-Type'] = 'application/x-www-form-urlencoded'; }
  else if (body !== undefined) { payload = fict(JSON.stringify(body)); h['Content-Type'] = 'application/json'; }
  // The API may be restarted by a rebuild: retry for a short while.
  for (let attempt = 0; ; attempt++) {
    try {
      const r = await fetch(`${PANEL}${url}`, { method, headers: h, body: payload, redirect: 'manual' });
      return r;
    } catch (e) {
      if (attempt >= 10) throw e;
      await new Promise((ok) => setTimeout(ok, 3000));
    }
  }
}
async function json(r, what) {
  const text = await r.text();
  if (!r.ok) throw new Error(`${what}: ${r.status} ${text}`);
  return text ? JSON.parse(text) : null;
}
const api = async (method, path, body) => json(await call(`/api/admin/${path}`, { method, body, headers: { Authorization: `Bearer ${TOKEN}` } }), `${method} ${path}`);

// A signed-in browser session (reseller / staff panel or customer area).
class Session {
  constructor(name) { this.name = name; this.cookies = {}; }
  async req(method, path, body) {
    const cookie = Object.entries(this.cookies).map(([k, v]) => `${k}=${v}`).join('; ');
    const r = await call(path, { method, body, headers: { 'X-Requested-With': 'iptvos', ...(cookie ? { Cookie: cookie } : {}) } });
    for (const c of r.headers.getSetCookie?.() ?? []) {
      const [kv] = c.split(';'); const i = kv.indexOf('=');
      this.cookies[kv.slice(0, i).trim()] = kv.slice(i + 1).trim();
    }
    return json(r, `${this.name}: ${method} ${path}`);
  }
}
const sessions = {};
// The robot check blocks scripted logins: switched off at the first login, restored at the end.
let altchaWas = null;
async function noAltcha() {
  if (altchaWas !== null) return;
  altchaWas = !!(await api('GET', 'settings')).values.altcha_enabled;
  if (altchaWas) await api('PATCH', 'settings', { altcha_enabled: false });
}
async function panel(login, access) { // reseller or staff panel
  if (sessions[login]) return sessions[login];
  await noAltcha();
  const s = new Session(login);
  await s.req('POST', '/api/auth/login', { login, access, password: DEMO_PASSWORD });
  return (sessions[login] = s);
}
async function account(creds) { // customer area: {email, password} or {username, password}
  const key = creds.email ?? creds.username;
  if (sessions[key]) return sessions[key];
  await noAltcha();
  const s = new Session(key);
  await s.req('POST', '/api/account/login', creds);
  return (sessions[key] = s);
}

// ---------------------------------------------------------------------------------------------
// Free public test streams only. Several channels share a source.
const SRC = {
  bbb: 'https://test-streams.mux.dev/x36xhzz/x36xhzz.m3u8',
  bbb720: 'https://test-streams.mux.dev/x36xhzz/url_0/193039199_mp4_h264_aac_hd_7.m3u8',
  tos: 'https://test-streams.mux.dev/tos_ismc/main.m3u8',
  tosUS: 'https://demo.unified-streaming.com/k8s/features/stable/video/tears-of-steel/tears-of-steel.ism/.m3u8',
  bipbop: 'https://devstreaming-cdn.apple.com/videos/streaming/examples/img_bipbop_adv_example_fmp4/master.m3u8',
  bipbopTS: 'https://devstreaming-cdn.apple.com/videos/streaming/examples/bipbop_16x9/bipbop_16x9_variant.m3u8',
  usLive: 'https://demo.unified-streaming.com/k8s/live/stable/live.isml/.m3u8',
  dai: 'https://test-streams.mux.dev/dai-discontinuity-deltatre/manifest.m3u8',
  // Deliberately dead (404) so the health / problems views have something to show.
  dead1: 'https://test-streams.mux.dev/offline-channel-demo/index.m3u8',
  dead2: 'https://demo.unified-streaming.com/k8s/features/stable/video/sintel/sintel.ism/.m3u8',
};
const ROTATE = [SRC.bbb, SRC.tos, SRC.bipbop, SRC.tosUS, SRC.bipbopTS, SRC.bbb720, SRC.dai];

// category, number start, channels: [name, slug, opts] (opts: src, always (a steady stream: no source check), dead)
const LIVE = [
  ['DE | Nachrichten', 100, [
    ['Das Erste HD', 'de-daserste'], ['ZDF HD', 'de-zdf'], ['tagesschau24 HD', 'de-tagesschau24', { src: SRC.usLive, always: true }],
    ['n-tv HD', 'de-ntv', { src: SRC.usLive, always: true }], ['WELT HD', 'de-welt'], ['phoenix HD', 'de-phoenix']]],
  ['DE | Unterhaltung', 110, [
    ['RTL HD', 'de-rtl'], ['SAT.1 HD', 'de-sat1'], ['ProSieben HD', 'de-prosieben'], ['VOX HD', 'de-vox'],
    ['kabel eins HD', 'de-kabeleins'], ['RTLZWEI HD', 'de-rtlzwei'], ['3sat HD', 'de-3sat'], ['ARTE HD', 'de-arte']]],
  ['DE | Sport', 130, [
    ['Sky Sport Bundesliga 1 HD', 'de-skybuli1'], ['Sky Sport News HD', 'de-skysportnews'], ['Eurosport 1 HD', 'de-eurosport1'],
    ['SPORT1 HD', 'de-sport1'], ['DAZN 1 HD', 'de-dazn1', { src: SRC.dead1, dead: true }]]],
  ['DE | Kinder', 150, [
    ['KiKA HD', 'de-kika'], ['Super RTL HD', 'de-superrtl'], ['Nickelodeon', 'de-nick'], ['Disney Channel', 'de-disney']]],
  ['TR | Ulusal', 200, [
    ['TRT 1 HD', 'tr-trt1'], ['ATV HD', 'tr-atv'], ['Show TV HD', 'tr-showtv'], ['Star TV HD', 'tr-startv'],
    ['Kanal D HD', 'tr-kanald'], ['NOW HD', 'tr-now'], ['TV8 HD', 'tr-tv8']]],
  ['TR | Haber', 220, [
    ['TRT Haber HD', 'tr-trthaber', { src: SRC.usLive, always: true }], ['CNN Türk HD', 'tr-cnnturk'], ['NTV HD', 'tr-ntv'], ['Habertürk HD', 'tr-haberturk']]],
  ['TR | Spor', 230, [
    ['beIN Sports 1', 'tr-bein1'], ['beIN Sports 2', 'tr-bein2'], ['TRT Spor HD', 'tr-trtspor'], ['A Spor HD', 'tr-aspor', { src: SRC.dead2, dead: true }]]],
  ['UK | Entertainment', 300, [
    ['BBC One HD', 'uk-bbcone'], ['BBC Two HD', 'uk-bbctwo'], ['ITV1 HD', 'uk-itv1'], ['Channel 4 HD', 'uk-channel4'],
    ['Channel 5 HD', 'uk-channel5'], ['Sky Atlantic HD', 'uk-skyatlantic']]],
  ['UK | News', 320, [['Sky News HD', 'uk-skynews', { src: SRC.usLive, always: true }], ['BBC News HD', 'uk-bbcnews']]],
  ['UK | Sport', 330, [
    ['Sky Sports Main Event', 'uk-skymainevent'], ['Sky Sports Premier League', 'uk-skypl'], ['TNT Sports 1', 'uk-tnt1'], ['Sky Sports F1', 'uk-skyf1']]],
  ['INT | News', 400, [
    ['CNN International', 'int-cnn'], ['BBC World News', 'int-bbcworld'], ['Al Jazeera English', 'int-aljazeera'],
    ['Euronews English', 'int-euronews'], ['France 24 English', 'int-france24'], ['Bloomberg TV', 'int-bloomberg', { src: SRC.dead1, dead: true }]]],
  ['INT | Documentary', 420, [
    ['National Geographic HD', 'int-natgeo'], ['Discovery Channel HD', 'int-discovery'], ['Animal Planet HD', 'int-animalplanet'], ['History HD', 'int-history']]],
  ['INT | Music', 440, [['MTV Live HD', 'int-mtvlive'], ['VH1', 'int-vh1'], ['Deluxe Music', 'int-deluxemusic'], ['Trace Urban', 'int-traceurban']]],
  ['INT | Kids', 460, [['Cartoon Network', 'int-cartoonnetwork'], ['Boomerang', 'int-boomerang'], ['Nick Jr.', 'int-nickjr'], ['Baby TV', 'int-babytv']]],
  ['24/7 | Cinema', 500, [
    ['24/7 Big Buck Bunny', '247-bigbuckbunny', { src: SRC.bbb }], ['24/7 Tears of Steel', '247-tearsofsteel', { src: SRC.tos }],
    ['24/7 Apple Demo Reel', '247-bipbop', { src: SRC.bipbop }]]],
  ['Events | PPV', 600, [['EVENT 01', 'event-01', { src: SRC.bbb720 }], ['EVENT 02', 'event-02', { src: SRC.tosUS }], ['EVENT 03', 'event-03', { src: SRC.bipbopTS }]]],
];
const VOD = [
  ['Movies | Open Movies', [
    ['Big Buck Bunny (2008)', 'vod-bigbuckbunny', SRC.bbb], ['Tears of Steel (2012)', 'vod-tearsofsteel', SRC.tosUS],
    ['Tears of Steel – Mux Edition (2012)', 'vod-tearsofsteel-mux', SRC.tos]]],
  ['Movies | Tech Demos', [['Apple HLS Reference (fMP4)', 'vod-bipbop-fmp4', SRC.bipbop], ['Apple HLS Reference (TS)', 'vod-bipbop-ts', SRC.bipbopTS]]],
];
// The demo carries no real channel's name: every channel of the country lists
// is renamed to "Demo <country> <genre> <n>" with a slug to match, and the
// same names – and the player apps' – are rewritten wherever a ticket, an
// incident or a guide mentions them (every body sent goes through fict). The
// open movies keep their titles: they are what the streams show.
// DEMO_NAMES=real keeps the real names (the logo library matches by them).
const FICTIONAL = process.env.DEMO_NAMES !== 'real';
const RENAME = []; // [real, made up], the longest first
if (FICTIONAL) {
  const GENRE = { Nachrichten: 'News', Unterhaltung: 'Entertainment', Sport: 'Sport', Kinder: 'Kids', Ulusal: 'National', Haber: 'News', Spor: 'Sport',
    Entertainment: 'Entertainment', News: 'News', Documentary: 'Documentary', Music: 'Music', Kids: 'Kids' };
  for (const [cat, , list] of LIVE) {
    const [cc, genre] = cat.split('|').map((x) => x.trim());
    if (!GENRE[genre]) continue; // 24/7 Cinema and the events are not channels of anybody's
    list.forEach((c, i) => {
      const hd = / HD$/.test(c[0]);
      const fake = `Demo ${cc} ${GENRE[genre]} ${i + 1}`;
      const slug = `${cc.toLowerCase()}-${GENRE[genre].toLowerCase()}-${i + 1}`;
      RENAME.push([c[0], fake + (hd ? ' HD' : '')], [c[1], slug]);
      if (hd) RENAME.push([c[0].replace(/ HD$/, ''), fake]);
      c[0] = fake + (hd ? ' HD' : ''); c[1] = slug;
    });
  }
  RENAME.push(['beIN Sports', 'Demo TR Sport'], ['Sky Sports', 'Demo UK Sport'], ['Sky Sport', 'Demo DE Sport'],
    ['IPTV Smarters Pro', 'your IPTV app'], ['IPTV Smarters', 'an IPTV app'], ['TiviMate', 'IPTV app'],
    ['24/7 Apple Demo Reel', '24/7 Tech Demo Reel'], ['Apple HLS Reference', 'HLS Reference']);
  RENAME.sort((x, y) => y[0].length - x[0].length);
}
function fict(text) {
  if (!FICTIONAL) return text;
  for (const [real, fake] of RENAME) text = text.split(real).join(fake);
  return text;
}

// bouquet name -> category names
const BOUQUETS = [
  ['Full', null],
  ['Germany', ['DE | Nachrichten', 'DE | Unterhaltung', 'DE | Sport', 'DE | Kinder']],
  ['Türkiye', ['TR | Ulusal', 'TR | Haber', 'TR | Spor']],
  ['United Kingdom', ['UK | Entertainment', 'UK | News', 'UK | Sport']],
  ['English 24/7', ['INT | News', 'INT | Documentary', 'INT | Music']],
  ['24/7 Cinema', ['24/7 | Cinema', 'Movies | Open Movies', 'Movies | Tech Demos']],
  ['Events', ['Events | PPV']],
  ['Sports+', ['DE | Sport', 'TR | Spor', 'UK | Sport', 'Events | PPV']],
  ['Kids', ['DE | Kinder', 'INT | Kids']],
];

async function seedChannels() {
  say('==> Channel categories');
  let cats = await api('GET', 'categories');
  const catId = (name, type) => cats.find((c) => c.name === name && c.category_type === type)?.id;
  const wanted = [...LIVE.map(([n]) => [n, 'live']), ...VOD.map(([n]) => [n, 'vod'])];
  let created = 0;
  for (const [i, [name, type]] of wanted.entries()) {
    if (catId(name, type)) continue;
    cats.push(await api('POST', 'categories', { name, category_type: type, sort_order: 10 + i }));
    created++;
  }
  if (created) say(`    ${created} categories`);

  say('==> Live channels');
  const streams = await api('GET', 'streams');
  const bySlug = new Map(streams.map((s) => [s.stream_slug, s]));
  const fresh = [];
  let n = 0, rot = 0;
  for (const [cat, , list] of LIVE) {
    // IPTV naming with a country prefix ("DE: ZDF HD"): the logo library matches by it.
    const prefix = /^(DE|TR|UK|INT) \|/.exec(cat)?.[1];
    for (const [bare, slug, o = {}] of list) {
      n++;
      const name = prefix && !FICTIONAL ? `${prefix}: ${bare}` : bare; // a made-up name says its country itself
      const cur = bySlug.get(slug);
      if (cur) continue;
      const src = o.src ?? ROTATE[rot++ % ROTATE.length];
      const s = await api('POST', 'streams', {
        name, stream_slug: slug, source_url: src, stream_type: 'live', category_ids: [catId(cat, 'live')],
        sort_order: n, notes: o.dead ? 'Demo: source deliberately offline (shows up under problems).' : 'Demo channel – public test stream.',
      });
      bySlug.set(slug, s); fresh.push({ ...s, dead: !!o.dead });
    }
  }
  say(`    ${fresh.length} new (of ${n})`);

  say('==> VOD streams');
  let vn = 0;
  for (const [cat, list] of VOD) {
    for (const [name, slug, src] of list) {
      if (bySlug.has(slug)) continue;
      bySlug.set(slug, await api('POST', 'streams', { name, stream_slug: slug, source_url: src, stream_type: 'vod', category_ids: [catId(cat, 'vod')], notes: 'Open movie / public test stream.' }));
      vn++;
    }
  }
  if (vn) say(`    ${vn} movies`);

  say('==> Channel numbers');
  for (const [cat, start, list] of LIVE) {
    const id = catId(cat, 'live');
    const ids = list.map(([, slug]) => bySlug.get(slug).id);
    const cur = await api('GET', `categories/${id}/channels`);
    const curIds = cur.channels.map((c) => c.id);
    if (cur.number_start === start && JSON.stringify(curIds.slice(0, ids.length)) === JSON.stringify(ids)) continue;
    await api('PUT', `categories/${id}/channels`, { ids, number_start: start });
    say(`    ${cat}: ${start}–${start + ids.length - 1}`);
  }
  const order = wanted.map(([name, type]) => catId(name, type));
  const demo = cats.find((c) => c.name === 'Demo');
  if (JSON.stringify(cats.filter((c) => order.includes(c.id)).sort((a, b) => a.sort_order - b.sort_order).map((c) => c.id)) !== JSON.stringify(order)) {
    await api('POST', 'categories/reorder', { ids: [...order, ...(demo ? [demo.id] : [])] });
  }

  say('==> Logos (built-in logo library)');
  if (fresh.length) { // only after changes: unmatched names stay without a logo
    const res = await api('POST', 'logos/auto-assign', { mode: 'missing', apply: true });
    say(`    ${res.matched} of ${res.checked} channels got a logo`);
  }

  // Names the matcher leaves out (international channels): an exact name from the library,
  // preferring the UK / US / German version. Read-only when nothing matches.
  const norm = (x) => x.toLowerCase().replace(/\b(hd|uhd|fhd)\b/g, '').replace(/[^a-z0-9]/g, '');
  const now = await api('GET', 'streams');
  let lf = 0;
  for (const [cat, , list] of LIVE) {
    const prefix = /^(DE|TR|UK|INT) \|/.exec(cat)?.[1];
    if (!prefix) continue;
    const prefer = prefix === 'INT' ? ['int', 'uk', 'us', 'de'] : [prefix.toLowerCase()];
    for (const [bare, slug] of list) {
      const s = now.find((x) => x.stream_slug === slug);
      if (!s || s.logo_url) continue;
      const hits = (await api('GET', `logos/suggest?name=${encodeURIComponent(s.name)}`)).filter((l) => norm(l.name) === norm(bare));
      const best = prefer.map((c) => hits.find((l) => l.code === c)).find(Boolean);
      if (!best) continue;
      await api('PATCH', `streams/${s.id}`, { logo_url: `/logos/${best.path}` });
      lf++;
    }
  }
  if (lf) say(`    ${lf} more from the library by exact name`);

  say('==> Bouquets');
  let bouquets = await api('GET', 'bouquets');
  cats = await api('GET', 'categories');
  let bnew = 0;
  for (const [name, catNames] of BOUQUETS) {
    if (bouquets.some((b) => b.name === name)) continue;
    const ids = catNames ? catNames.map((c) => cats.find((x) => x.name === c)?.id).filter(Boolean) : cats.map((c) => c.id);
    await api('POST', 'bouquets', { name, category_ids: ids });
    bnew++;
  }
  if (bnew) {
    bouquets = await api('GET', 'bouquets');
    const ids = BOUQUETS.map(([name]) => bouquets.find((b) => b.name === name)?.id).filter(Boolean);
    await api('POST', 'bouquets/reorder', { ids: [...ids, ...bouquets.map((b) => b.id).filter((id) => !ids.includes(id))], reset_lines: false });
    say(`    ${bnew} bouquets: ${BOUQUETS.map(([n]) => n).join(', ')}`);
  }

  // Source check of the new dead channels (and a few working ones) so Live Streams shows health.
  // Only channels without a health record yet (the second run checks nothing).
  const checked = new Set((await api('GET', 'streams/health')).records.map((r) => r.stream_id));
  const all = LIVE.flatMap(([, , l]) => l).map(([, slug, o = {}]) => ({ ...bySlug.get(slug), dead: !!o.dead, always: !!o.always })).filter((s) => !s.always);
  const unchecked = all.filter((s) => !checked.has(s.id));
  const someWorkingChecked = all.some((s) => !s.dead && checked.has(s.id));
  const toCheck = [...unchecked.filter((s) => s.dead), ...(someWorkingChecked ? [] : unchecked.filter((s) => !s.dead).slice(0, 3))];
  if (toCheck.length) {
    say('==> Source checks');
    const res = [];
    for (const s of toCheck) { // one at a time: the panel refuses parallel checks (409)
      const r = await call(`/api/admin/streams/${s.id}/check`, { method: 'POST', headers: { Authorization: `Bearer ${TOKEN}` } });
      const body = await r.text();
      let ok = false; try { ok = !!JSON.parse(body).ok; } catch {}
      res.push(`${s.name} ${r.ok ? (ok ? 'works' : 'not working') : `not checked (${r.status})`}`);
    }
    say(`    ${res.join(' · ')}`);
  }
}

// ---------------------------------------------------------------------------------------------
async function seedSupport() {
  const bouquets = await api('GET', 'bouquets');
  const bq = (...names) => names.map((n) => bouquets.find((b) => b.name === n)?.id).filter(Boolean);
  const streams = await api('GET', 'streams');
  const stream = (slug) => streams.find((s) => s.stream_slug === fict(slug));
  if (!stream('de-skybuli1') || !bouquets.length) throw new Error('run the channels phase first');

  say('==> Bouquets of the demo lines');
  const packages = await api('GET', 'packages');
  const lines = await api('GET', 'lines');
  const line = (u) => lines.find((l) => l.username === u);
  const extra = { 'beta-familie-braun': bq('Kids'), 'delta-krueger': bq('Sports+'), 'delta-hartmann': bq('Sports+'), 'delta-lange': bq('Sports+') };
  let fixed = 0;
  for (const l of lines) {
    if (l.restream_package_id) continue; // restream lines keep theirs
    let ids = l.bouquet_ids;
    if (!ids.length) { // empty = every channel: give the package's bouquets (testuser: Full)
      if (l.username === 'testuser') ids = bq('Full');
      else if (l.package_id) ids = packages.find((p) => p.id === l.package_id)?.bouquet_ids ?? [];
    }
    if (!ids.length) continue;
    ids = [...new Set([...ids, ...(extra[l.username] ?? [])])];
    if (ids.length === l.bouquet_ids.length) continue;
    await api('PATCH', `lines/${l.id}`, { bouquet_ids: ids });
    fixed++;
  }
  if (fixed) say(`    ${fixed} lines got their package's bouquets (+ Kids / Sports+ for some)`);

  say('==> Support staff');
  const accounts = await api('GET', 'accounts');
  const STAFF = [['support-lena', 'lena.hoffmann@example.com'], ['support-emre', 'emre.aydin@example.com']];
  for (const [username, email] of STAFF) {
    if (accounts.some((a) => a.username === username)) continue;
    await api('POST', 'accounts', { username, email, password: DEMO_PASSWORD, role: 'staff', notes: 'Demo support agent',
      permissions: { support: 'write', lines: 'read', channels: 'read', connections: 'read' } });
    say(`    ${username} (staff: support)`);
  }
  const staffList = await api('GET', 'accounts');
  const staffId = (u) => staffList.find((a) => a.username === u)?.id;
  const adminPath = (await api('GET', 'settings')).values.admin_path ?? 'admin';
  const lena = () => panel('support-lena', adminPath);
  const emre = () => panel('support-emre', adminPath);

  say('==> Saved replies and help articles');
  const cats = await api('GET', 'tickets/categories');
  const tcat = (name) => cats.find((c) => c.name === name)?.id;
  const replies = await api('GET', 'tickets/replies');
  const REPLIES = [
    ['Restart app & clear cache', 'Please close the app completely, clear its cache (Settings › Apps › your IPTV app › Clear cache) and sign in again. If the channel still does not start, tell us the exact time and your device.', tcat('Channel not working')],
    ['Kanal wird geprüft (DE)', 'Danke für die Meldung! Wir haben die Quelle geprüft und an unser Technik-Team weitergegeben. Sobald der Kanal wieder stabil läuft, melden wir uns hier.', tcat('Channel not working')],
    ['Ödeme alındı (TR)', 'Ödemeniz alındı, hattınız uzatıldı. Uygulamadan çıkış yapıp tekrar giriş yapmanız yeterli. İyi seyirler!', tcat('Renewal & payment')],
    ['MAG portal settings', 'Portal URL: http://tv.example.test/c/ – the MAC address of your box must be registered with your line. Reboot the box after saving the portal.', tcat('Device & app setup')],
  ];
  let rn = 0;
  for (const [title, body, category_id] of REPLIES) {
    if (replies.some((r) => r.title === fict(title))) continue;
    await api('POST', 'tickets/replies', { title, body, category_id }); rn++;
  }
  const kb = await api('GET', 'tickets/kb');
  const KB = [
    { kind: 'guide', title: 'Set up IPTV Smarters on a Smart TV', device: 'smart_tv', audience: 'customer', category_id: tcat('Device & app setup'),
      body: '1. Install IPTV Smarters Pro from the app store of your TV.\n2. Choose "Login with Xtream Codes API".\n3. Enter the server URL, username and password from your account page.\n4. Wait until channels, movies and series are loaded.',
      translations: { de: { title: 'IPTV Smarters auf dem Smart TV einrichten', body: '1. IPTV Smarters Pro aus dem App-Store des Fernsehers installieren.\n2. "Login with Xtream Codes API" wählen.\n3. Server-URL, Benutzername und Passwort aus dem Kundenkonto eingeben.\n4. Warten, bis Kanäle, Filme und Serien geladen sind.' },
        tr: { title: "Smart TV'de IPTV Smarters kurulumu", body: "1. TV'nizin uygulama mağazasından IPTV Smarters Pro'yu yükleyin.\n2. \"Login with Xtream Codes API\" seçin.\n3. Hesap sayfanızdaki sunucu adresini, kullanıcı adını ve şifreyi girin.\n4. Kanallar, filmler ve diziler yüklenene kadar bekleyin." } } },
    { kind: 'article', title: 'A channel buffers – what can I do?', audience: 'all', category_id: tcat('Channel not working'),
      body: 'Most buffering comes from Wi-Fi. Use a cable if you can, restart your router and the app, and try another channel. If only one channel buffers, report it from the player (⋮ › Report a problem) so we can switch its source.',
      translations: { de: { title: 'Ein Kanal ruckelt – was tun?', body: 'Meist liegt es am WLAN. Wenn möglich per Kabel verbinden, Router und App neu starten und einen anderen Kanal testen. Ruckelt nur ein Kanal, bitte direkt im Player melden (⋮ › Problem melden).' } } },
    { kind: 'article', title: 'Reseller FAQ: credits, renewals and sub-resellers', audience: 'reseller', category_id: tcat('Credits & billing'),
      body: 'Credits are booked when you create or extend a line. Trials are free. Sub-resellers buy credits from you at your own price – set it under Sell credits.' },
  ];
  for (const a of KB) {
    if (kb.some((x) => x.title === fict(a.title))) continue;
    await api('POST', 'tickets/kb', { ...a, published: true }); rn++;
  }
  if (rn) say(`    ${rn} new`);

  // ---- tickets: who writes, what happens. Existing subjects are skipped.
  const subjects = new Set();
  for (const box of ['handle', 'requested', 'observe']) {
    for (let offset = 0; ; offset += 100) {
      const page = await api('GET', `tickets?box=${box}&limit=100&offset=${offset}`);
      page.items.forEach((t) => subjects.add(t.subject));
      if (page.items.length < 100) break;
    }
  }
  const lineLogin = (u) => account({ username: u, password: linePassword(u) });
  const custLogin = (email) => account({ email, password: DEMO_PASSWORD });
  const reseller = (u) => panel(u, RESELLER_PATH);
  const reply = (s, id, body, status) => s.req('POST', `/api/admin/tickets/${id}/messages`, { body, ...(status ? { status } : {}) });
  const custReply = (s, id, body) => s.req('POST', `/api/account/tickets/${id}/messages`, { body });
  let tn = 0;
  const ticket = async (subject, fn) => { if (subjects.has(fict(subject))) return; await fn(subject); tn++; };
  const customerTicket = async (s, subject, lineName, input) => {
    const meta = await s.req('GET', '/api/account/tickets/meta');
    const l = lineName ? meta.lines.find((x) => x.username === lineName) : meta.lines[0];
    if (!l) throw new Error(`${s.name}: no line ${lineName ?? ''}`);
    return s.req('POST', '/api/account/tickets', { subject, line_id: l.id, ...input });
  };

  // Status incident first (open), so the beIN tickets get linked; resolving it answers them.
  say('==> Status incident and tickets');
  const INCIDENT = 'beIN Sports TR – Bildaussetzer / donmalar';
  let incidents = await api('GET', 'tickets/incidents');
  let inc = incidents.find((i) => i.title === fict(INCIDENT));
  if (!inc) {
    inc = await api('POST', 'tickets/incidents', {
      title: INCIDENT, severity: 'warning', notify: true, auto_resolve: false, stream_ids: [stream('tr-bein1').id, stream('tr-bein2').id],
      message: 'beIN Sports 1 and 2 (TR) freeze every few minutes. Our provider is switching to a backup feed.',
      translations: { de: { title: 'beIN Sports TR – Bildaussetzer', message: 'beIN Sports 1 und 2 (TR) frieren alle paar Minuten ein. Der Anbieter schaltet auf eine Ersatzquelle um.' },
        tr: { title: 'beIN Sports TR – görüntü donmaları', message: 'beIN Sports 1 ve 2 (TR) birkaç dakikada bir donuyor. Sağlayıcımız yedek yayına geçiyor.' } },
    });
    say(`    incident "${fict(INCIDENT)}" (open)`);
  }
  await ticket('beIN Sports 1 donuyor', async (subject) => {
    const s = await lineLogin('omega-kaya');
    await customerTicket(s, subject, null, { category_id: tcat('Channel not working'), stream_id: stream('tr-bein1').id, device: 'Android TV Box (TiviMate)',
      body: 'Merhaba, beIN Sports 1 maç sırasında sürekli donuyor, diğer kanallar normal. Bugün 20:45 civarı başladı.' });
  });
  await ticket('beIN Sports 2 hängt ständig', async (subject) => {
    const s = await lineLogin('delta-krueger');
    await customerTicket(s, subject, null, { category_id: tcat('Channel not working'), stream_id: stream('tr-bein2').id, device: 'MAG 524',
      body: 'Hallo, beIN Sports 2 bleibt alle 2–3 Minuten stehen. Andere Sender laufen ohne Probleme.' });
  });
  if (inc.status !== 'resolved') {
    await api('PUT', `tickets/incidents/${inc.id}`, { ...pick(inc, ['title', 'message', 'translations', 'stream_ids', 'severity', 'notify', 'auto_resolve']),
      resolution: 'The provider switched to the backup feed at 21:30 – both channels are stable again. Sorry for the trouble!',
      translations: { ...(inc.translations ?? {}),
        de: { ...(inc.translations?.de ?? {}), resolution: 'Der Anbieter hat um 21:30 auf die Ersatzquelle umgeschaltet – beide Kanäle laufen wieder stabil.' },
        tr: { ...(inc.translations?.tr ?? {}), resolution: 'Sağlayıcı 21:30\'da yedek yayına geçti – iki kanal da yeniden sorunsuz.' } } });
    const res = await api('POST', `tickets/incidents/${inc.id}/resolve`);
    say(`    incident resolved (${res.answered} linked tickets answered)`);
  }

  // 1. Line of a reseller: reseller answers, escalates to the account above it, solves it; customer rates.
  await ticket('Sky Sport Bundesliga ruckelt seit gestern', async (subject) => {
    const c = await lineLogin('beta-wagner');
    const t = await customerTicket(c, subject, null, { category_id: tcat('Channel not working'), stream_id: stream('de-skybuli1').id, device: 'Amazon Fire TV Stick 4K',
      body: 'Hallo, seit gestern Abend ruckelt Sky Sport Bundesliga 1 alle paar Sekunden. Internet ist 100 Mbit per LAN. Andere Kanäle laufen flüssig.' });
    const beta = await reseller('beta-stream');
    await reply(beta, t.id, 'Hallo Herr Wagner, danke für die Meldung – wir geben das an die Technik weiter und melden uns heute noch.', 'pending');
    const esc = await beta.req('POST', `/api/admin/tickets/${t.id}/escalate`, { body: 'Kunde meldet Ruckler auf Sky Sport Bundesliga 1 (Fire TV, LAN). Bitte Quelle prüfen.', share_source: true });
    const alpha = await reseller('alpha-media');
    await reply(alpha, esc.id, 'Quelle wurde auf den Backup-Server umgestellt, läuft jetzt stabil.', 'resolved');
    await reply(beta, t.id, 'Die Quelle wurde umgestellt – bitte App einmal neu starten. Läuft es jetzt wieder?', 'resolved');
    await c.req('POST', `/api/account/tickets/${t.id}/rating`, { rating: 5, comment: 'Schnelle Hilfe, danke!' });
  });
  // 2. Turkish login problem at the unlimited reseller: answered, waiting for the customer.
  await ticket('Giriş yapamıyorum – Smart TV', async (subject) => {
    const c = await lineLogin('omega-yilmaz');
    const t = await customerTicket(c, subject, null, { category_id: tcat('Cannot log in'), device: 'Samsung Smart TV (IPTV Smarters)',
      body: 'Merhaba, dün akşamdan beri uygulama "geçersiz kullanıcı adı veya şifre" diyor. Şifreyi değiştirmedim.' });
    await reply(await reseller('omega-unlimited'), t.id, 'Merhaba Yılmaz Bey, sunucu adresiniz değişti: http://tv.omega.test:8080 – lütfen uygulamada güncelleyip tekrar deneyin.', 'pending');
  });
  // 3. Shop customer (operator's own line): payment question, solved by staff, rated.
  await ticket('Verlängerung – Überweisung ist raus', async (subject) => {
    const c = await custLogin('anna.schmidt@example.com');
    const t = await customerTicket(c, subject, null, { category_id: tcat('Renewal & payment'),
      body: 'Guten Tag, ich habe heute die Verlängerung für 3 Monate überwiesen (Verwendungszweck: meine Bestellnummer). Wann ist die Zahlung sichtbar?' });
    await api('PATCH', `tickets/${t.id}`, { assignee_id: staffId('support-lena'), tags: ['payment'] });
    await reply(await lena(), t.id, 'Hallo Frau Schmidt, die Überweisung ist eingegangen und Ihre Linie ist bis Januar verlängert. Viel Spaß beim Schauen!', 'resolved');
    await c.req('POST', `/api/account/tickets/${t.id}/rating`, { rating: 4, comment: 'Hat gut geklappt.' });
  });
  // 4. Restream customer (Turkish): staff answer, customer comes back -> open again.
  await ticket("Restream: ikinci sunucu IP'si", async (subject) => {
    const c = await custLogin('mehmet.yilmaz@example.com');
    const t = await customerTicket(c, subject, null, { category_id: tcat('Other'),
      body: "Merhaba, yeni bir yedek sunucu kurduk. 203.0.113.12 IP'sini de restream hattıma ekleyebilir misiniz?" });
    await reply(await emre(), t.id, 'Merhaba Mehmet Bey, IP adreslerini hesabınızdaki "Sunucu IP\'leri" bölümünden kendiniz de ekleyebilirsiniz (en fazla 3). Yardımcı olmamı ister misiniz?', 'pending');
    await custReply(c, t.id, 'Ekledim ama bağlantı hâlâ reddediliyor, 10 dakika önce denedim.');
  });
  // 5. English EPG ticket on the operator's test line: internal note, waiting for the customer.
  await ticket('TV guide missing on BBC One HD', async (subject) => {
    const c = await lineLogin('testuser');
    const t = await customerTicket(c, subject, null, { category_id: tcat('TV guide (EPG)'), stream_id: stream('uk-bbcone').id,
      body: 'Hi, BBC One HD shows "No information" in the guide all day. Other UK channels have the EPG.', name: 'Tom Baker', email: 'tom.baker@example.com' });
    await (await emre()).req('POST', `/api/admin/tickets/${t.id}/messages`, { body: 'No EPG source configured yet – map BBC One once the UK XMLTV feed is added.', note: true });
    await reply(await emre(), t.id, 'Hi Tom, thanks – we are adding a new guide source for UK channels this week. We will let you know once BBC One shows listings.', 'pending');
  });
  // 6. Reseller to the account above it: invoice question, solved.
  await ticket('Rechnung für Credit-Kauf benötigt', async (subject) => {
    const delta = await reseller('delta-tv');
    const t = await delta.req('POST', '/api/admin/tickets', { subject, category_id: tcat('Credits & billing'),
      body: 'Hallo Alpha-Team, für die 100 Credits von letzter Woche bräuchte ich eine Rechnung mit unserer USt-ID DE000000000.' });
    await reply(await reseller('alpha-media'), t.id, 'Hallo Delta TV, die Rechnung ist per E-Mail unterwegs. Viele Grüße, Alpha Media', 'resolved');
  });
  // 7. Top-level reseller to the operator: open, unanswered (shows in the team queue).
  await ticket('Mehr türkische Sportkanäle im Paket?', async (subject) => {
    await (await reseller('alpha-media')).req('POST', '/api/admin/tickets', { subject, priority: 'normal', category_id: tcat('Other'),
      body: 'Hallo, viele unserer Kunden fragen nach weiteren türkischen Sportkanälen (S Sport, Tivibu Spor). Ist da etwas geplant?' });
  });
  // 8. Team to a top-level reseller: maintenance notice.
  await ticket('Planned maintenance Sunday 03:00–04:00 UTC', async (subject) => {
    const alpha = accounts.find((a) => a.username === 'alpha-media');
    await api('POST', 'tickets', { subject, account_id: alpha.id, priority: 'low',
      body: 'Hi Alpha Media, we are upgrading the streaming servers on Sunday between 03:00 and 04:00 UTC. Short interruptions are possible – please inform your resellers.' });
  });
  // 9. Sub-reseller line: MAG setup, solved by the sub-reseller.
  await ticket('MAG Box – welche Portal-Adresse?', async (subject) => {
    const c = await lineLogin('gamma-neumann');
    const t = await customerTicket(c, subject, null, { category_id: tcat('Device & app setup'), device: 'MAG 322',
      body: 'Ich habe eine gebrauchte MAG 322 gekauft. Welche Portal-Adresse muss ich eintragen?' });
    await reply(await reseller('gamma-sub'), t.id, 'Hallo, die Portal-Adresse lautet http://tv.beta-stream.test:8080/c/ – danach die Box neu starten.', 'resolved');
  });
  // 10. English request, open and unanswered.
  await ticket('More English movies please', async (subject) => {
    const c = await lineLogin('delta-hartmann');
    await customerTicket(c, subject, null, { category_id: tcat('Movies & series'),
      body: 'Hello, could you add more recent English movies? The film section has only a few titles at the moment.' });
  });
  if (tn) say(`    ${tn} tickets`);

  say('==> Problem reports (from the apps)');
  const reports = await api('GET', 'reports');
  const REPORTS = [
    ['beta-schulz', 'de-dazn1', 'no_playback', 'Startet nicht, schwarzes Bild.'],
    ['gamma-schwarz', 'de-dazn1', 'no_playback', ''],
    ['omega-demir', 'tr-aspor', 'no_playback', 'Kanal açılmıyor.'],
    ['omega-sahin', 'tr-aspor', 'no_playback', ''],
    ['delta-lange', 'int-bloomberg', 'no_playback', 'Stream not found.'],
    ['alpha-mueller', 'de-zdf', 'wrong_epg', 'EPG zeigt das Programm von gestern.'],
    ['beta-koch', 'uk-skypl', 'buffering', 'Buffers every 30 seconds in the evening.'],
    ['omega-celik', 'tr-trt1', 'wrong_audio', 'Ses görüntüden 2 saniye geride.'],
  ];
  let pn = 0;
  for (const [user, slug, reason, message] of REPORTS) {
    const s = stream(slug);
    if (reports.some((r) => r.reporter_name === user && r.target_id === s.id)) continue;
    const r = await call('/api/line/reports', { method: 'POST', form: { username: user, password: linePassword(user), target: 'channel', id: String(s.id), reason, message } });
    await json(r, `report ${user} ${slug}`);
    pn++;
  }
  if (pn) {
    const list = await api('GET', 'reports');
    const find = (user, slug) => list.find((r) => r.reporter_name === user && r.target_id === stream(slug).id);
    const done = find('omega-celik', 'tr-trt1');
    if (done?.status === 'open') await api('PATCH', `reports/${done.id}`, { status: 'resolved', reply: 'Ses senkronu düzeltildi, teşekkürler!' });
    const wip = find('alpha-mueller', 'de-zdf');
    if (wip?.status === 'open') await api('PATCH', `reports/${wip.id}`, { status: 'in_progress', reply: 'Wir prüfen die EPG-Zuordnung.' });
    const rej = find('beta-koch', 'uk-skypl');
    if (rej?.status === 'open') await api('PATCH', `reports/${rej.id}`, { status: 'rejected', reply: 'Channel is stable on our side – please check your Wi-Fi (see the help article on buffering).' });
    say(`    ${pn} reports (resolved / in progress / rejected / open)`);
  }
}

function pick(o, keys) { return Object.fromEntries(keys.filter((k) => o[k] !== undefined).map((k) => [k, o[k]])); }

try {
  if (PHASE === 'channels' || PHASE === 'all') await seedChannels();
  if (PHASE === 'support' || PHASE === 'all') await seedSupport();
} finally {
  if (altchaWas) await api('PATCH', 'settings', { altcha_enabled: true });
}
