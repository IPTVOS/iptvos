import { useEffect } from 'react';
import { useLocation } from 'react-router';

/**
 * First-party visitor statistics (internal/analytics): a beacon per page
 * view, per step of the shop and when the page is left. No cookies, nothing
 * stored in the browser but the campaign tags of the first page (in
 * sessionStorage: gone with the tab).
 */
let lastPath = '';

export interface CampaignTags { s: string; m: string; c: string; t: string }

/** The campaign tags of the visit (utm_source, utm_medium, utm_campaign, utm_term): the first tagged page's, kept for the session. */
export function campaignTags(): CampaignTags {
  try {
    const q = new URLSearchParams(location.search);
    const fresh = { s: q.get('utm_source') ?? '', m: q.get('utm_medium') ?? '', c: q.get('utm_campaign') ?? '', t: q.get('utm_term') ?? '' };
    if (fresh.s || fresh.c) { sessionStorage.setItem('iptvos.utm', JSON.stringify(fresh)); return fresh; }
    const kept = sessionStorage.getItem('iptvos.utm');
    return kept ? { t: '', ...(JSON.parse(kept) as Partial<CampaignTags>) } as CampaignTags : fresh;
  } catch { return { s: '', m: '', c: '', t: '' }; }
}
const utm = campaignTags;

/** The tags a visit passes on to another shop's cart (the storefront script, sf.js, keeps the same). */
const PASS = ['utm_source', 'utm_medium', 'utm_campaign', 'utm_term', 'utm_content', 'ref', 'aff'];

/** The visit's campaign and referral tags: the first tagged page's, kept for the session. */
function visitTags(): Record<string, string> {
  try {
    const q = new URLSearchParams(location.search);
    const fresh: Record<string, string> = {};
    for (const k of PASS) { const v = q.get(k); if (v) fresh[k] = v.slice(0, 100); }
    if (Object.keys(fresh).length) { sessionStorage.setItem('iptvos.pass', JSON.stringify(fresh)); return fresh; }
    return (JSON.parse(sessionStorage.getItem('iptvos.pass') || '{}') as Record<string, string>) || {};
  } catch { return {}; }
}

/** An https address of another shop with the visit's tags added (the tags it has already stay); anything else comes back as it is. */
export function withVisitTags(href: string): string {
  try {
    const u = new URL(href);
    if (u.protocol !== 'https:' || u.host === location.host) return href;
    for (const [k, v] of Object.entries(visitTags())) if (PASS.includes(k) && !u.searchParams.has(k)) u.searchParams.set(k, String(v));
    return u.toString();
  } catch { return href; }
}

/** What the beacon may say (internal/analytics): a page view, the 404 page, the steps of the shop. */
export type TrackEvent = 'view' | 'notfound' | 'package' | 'checkout' | 'signup' | 'trial';

// The page load's own bookkeeping, in memory only: whether the referrer went out (it
// belongs to the first page view of the load, not to every route of the app), whether
// the page in front is one that is counted, and how long it was visible since the last
// beacon (leave reports it, so a visit of one page has a duration too).
let sentRef = false;
let counted = false;
let listening = false;
let seenMs = 0;
let shownAt = 0;

const visible = () => document.visibilityState !== 'hidden';
/** The visible seconds since the last beacon; starts the count again. */
function clock(): number {
  const ms = seenMs + (shownAt ? Date.now() - shownAt : 0);
  seenMs = 0;
  shownAt = visible() ? Date.now() : 0;
  return Math.round(ms / 1000);
}

function send(body: Record<string, unknown>) {
  void fetch('/api/a', { method: 'POST', keepalive: true, credentials: 'omit', headers: { 'Content-Type': 'application/json', 'X-Requested-With': 'iptvos' }, body: JSON.stringify(body) }).catch(() => {});
}

/** The page is hidden or closed, or the app moved to a page that is not counted: the session's end moves by the time it was seen. */
function leave() {
  if (!counted) return;
  const d = clock();
  if (d > 0) send({ p: lastPath || location.pathname, e: 'leave', d });
}

function listen() {
  if (listening) return;
  listening = true;
  shownAt = visible() ? Date.now() : 0;
  document.addEventListener('visibilitychange', () => { if (visible()) shownAt = Date.now(); else leave(); });
  window.addEventListener('pagehide', leave);
}

let lostPath = '';

export function track(event: TrackEvent, extra: { path?: string; item?: string } = {}) {
  try {
    if (event === 'view' && lostPath && (extra.path ?? location.pathname) === lostPath) event = 'notfound';
    if (typeof window === 'undefined' || navigator.webdriver) return;
    // a page the browser only prerenders is no visit: wait until a person sees it
    if ((document as Document & { prerendering?: boolean }).prerendering) {
      document.addEventListener('prerenderingchange', () => track(event, extra), { once: true });
      return;
    }
    const p = extra.path ?? location.pathname;
    const page = event === 'view' || event === 'notfound';
    if (page) { if (p === lastPath) return; lastPath = p; counted = true; visitTags(); }
    listen();
    clock();
    const body: Record<string, unknown> = { p, e: event, i: extra.item ?? '', w: window.innerWidth };
    if (event === 'view' && !sentRef) { body.r = document.referrer; sentRef = true; }
    if (event === 'view') { const u = utm(); body.s = u.s; body.m = u.m; body.c = u.c; body.t = u.t; }
    send(body);
  } catch { /* statistics never break a page */ }
}

/** Sends a view for every route the predicate accepts; a route it does not accept ends the counted time. */
export function useTrackViews(include: (path: string) => boolean) {
  const { pathname } = useLocation();
  useEffect(() => {
    if (include(pathname)) { track('view', { path: pathname }); return; }
    try { leave(); } catch { /* statistics never break a page */ }
    counted = false; lastPath = '';
  }, [pathname, include]);
}

/**
 * An address the app does not know (its catch-all route says so while it renders, before
 * the page's view is sent): that address is counted as a 404, not as a page view.
 */
export function notFoundAt(path: string) { lostPath = path; }
