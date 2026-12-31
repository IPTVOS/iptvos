import { lazy, Suspense, useCallback, useEffect, useMemo, useRef, useState, type MutableRefObject } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArchiveRestore, ArrowLeft, BarChart3, ChevronDown, ChevronUp, CircleAlert, CircleCheck, CloudCheck, Copy, ExternalLink, Eye, FileText, Fingerprint, Globe, HeartPulse, Languages,
  LoaderCircle, Newspaper, PanelRight, Redo, RefreshCw, Rocket, RotateCcw, Scale, SlidersHorizontal, Star, SwatchBook, Tags, Trash2, TriangleAlert, Undo, Undo2, WandSparkles, XCircle,
} from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { copyText } from '../../lib/clipboard';
import { fmtRelative } from '../../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Menu, Skeleton, Tabs, buttonClass, cn, useConfirmAction, useToast, useToastError, PageTopBar, type TabItem } from '../../components/ui';
import {
  SfError, sfApi, useStorefronts, type Detail, type Health, type PatchKey, type Problem, type SFDistinct, type SFReason, type Storefront, type StorefrontPage, type StorefrontPatch,
} from './api';
import { EditLangProvider, errText, SfLogo, StatusPill, tokensOf, type EditorApi, type Jump, type TabKey } from './shared';
import { Preview } from './Preview';
import { BrandTab } from './BrandTab';
import { PagesTab } from './PagesTab';
import { OfferTab } from './OfferTab';
import { LegalTab, OptionsTab, SeoTab } from './SettingsTabs';
import { DomainsTab } from './DomainsTab';
import { PostsTab, ReviewsTab } from './ContentTabs';
import { DuplicateDialog, liveURL } from './StorefrontsPage';
import { DeleteDialog, ResetDialog } from './LifeDialogs';
import { FindingRow, REWRITABLE, ReadyDialog, type ReadyMode } from './Ready';

const StatsTab = lazy(() => import('./StatsTab'));

// /storefronts/:id – the editor of one storefront: tabs on the left, the live
// preview on the right, the distinctness check and the publish bar always in
// view. Every change is saved a moment after it was made.

const TABS: TabKey[] = ['brand', 'pages', 'offer', 'seo', 'legal', 'options', 'domains', 'posts', 'reviews', 'stats', 'health'];
const WITH_PREVIEW: TabKey[] = ['brand', 'pages', 'offer', 'seo', 'legal', 'options'];
const SAVE_DELAY = 900;
const HISTORY = 20; // undo steps kept
const MERGE_MS = 1200; // changes to one page closer together than this are one step (typing)

/** A step of the undo history: a page as it was before a change. */
type Step = { path: string; page: StorefrontPage; at: number; own: boolean };

type SaveState = { state: 'saved' | 'dirty' | 'saving' | 'error'; message?: string; keys?: PatchKey[] };

export function StorefrontEditorPage() {
  const { t } = useI18n();
  const id = Number(useParams().id) || 0;
  const q = useQuery({ queryKey: ['storefront', id], queryFn: () => sfApi.get(id), enabled: id > 0 });
  const [gen, setGen] = useState(0); // a new editor after the server rewrote the pages (demo content)
  const [ready, setReady] = useState<ReadyMode>('closed'); // "Ready to publish?" stays open while the editor reloads after a fix
  if (!id || q.isLoadingError) {
    return (
      <div className="space-y-4">
        <Alert tone="danger" action={id ? <Button size="sm" onClick={() => q.refetch()}>{t('admin.retry')}</Button> : undefined}>{q.error ? (q.error as Error).message : t('admin.sf_not_found')}</Alert>
        <Link to="/storefronts" className={buttonClass()}><ArrowLeft />{t('admin.sf_back')}</Link>
      </div>
    );
  }
  if (!q.data) return <div className="space-y-4"><Skeleton className="h-16" /><Skeleton className="h-96" /></div>;
  return <Editor key={`${id}:${gen}`} data={q.data} onReload={() => setGen((n) => n + 1)} ready={ready} setReady={setReady} />;
}

/** What the server sent, made safe to edit: lists and maps that may come as null. */
function tidy(f: Storefront): Storefront {
  return {
    ...f, tokens: f.tokens ?? {}, langs: f.langs?.length ? f.langs : [f.default_lang || 'en'], package_ids: f.package_ids ?? [], restream_package_ids: f.restream_package_ids ?? [],
    category_ids: f.category_ids ?? [], trial_package_ids: f.trial_package_ids ?? [], pay_methods: f.pay_methods ?? [], periods: f.periods ?? {}, legal: f.legal ?? {}, support: f.support ?? {},
    seo: f.seo ?? {}, audience: f.audience ?? {}, hosts: f.hosts ?? [], distinct: { ...f.distinct, reasons: f.distinct?.reasons ?? [] },
    options: { ...f.options, order_via: f.options?.order_via ?? {} },
  };
}
const sorted = (pages: StorefrontPage[]) => [...pages].map((p) => ({ ...p, title: p.title ?? {}, description: p.description ?? {}, sections: p.sections ?? [] })).sort((a, b) => Number(a.path !== '') - Number(b.path !== '') || a.sort_order - b.sort_order || a.id - b.id); // the home page first, like the site's menu

function Editor({ data, onReload, ready, setReady }: { data: Detail; onReload: () => void; ready: ReadyMode; setReady: (m: ReadyMode) => void }) {
  const { t, lang: uiLang } = useI18n();
  const { canWrite, isStaff } = useAuth();
  const nav = useNavigate();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const run = useConfirmAction();
  const meta = useStorefronts().data;
  const id = data.storefront.id;

  const [sf, setSfState] = useState(() => tidy(data.storefront));
  const [pages, setPagesState] = useState(() => sorted(data.pages ?? []));
  const [distinct, setDistinct] = useState<SFDistinct>(sf.distinct);
  const [save, setSaveState] = useState<SaveState>({ state: 'saved' });
  const [tick, setTick] = useState(0);
  const [problems, setProblems] = useState<Problem[] | null>(null);
  const [publishing, setPublishing] = useState(false);
  const [dup, setDup] = useState(false);
  const [dialog, setDialog] = useState<'reset' | 'delete' | null>(null);
  const [params, setParams] = useSearchParams();
  const tab = (TABS.includes(params.get('tab') as TabKey) ? params.get('tab') : 'brand') as TabKey;
  const [pagePath, setPagePath] = useState(pages[0]?.path ?? '');
  const [focus, setFocus] = useState<string | null>(null);
  const [focusField, setFocusField] = useState<string | null>(null);
  const [selected, setSelected] = useState<string | null>(null);
  const [rev, setRev] = useState(0);
  // the undo history of the page documents in this editor session (the server keeps no history)
  const past = useRef<Step[]>([]), future = useRef<Step[]>([]);
  const [steps, setSteps] = useState({ undo: 0, redo: 0 });
  const countSteps = () => setSteps({ undo: past.current.length, redo: future.current.length });
  const [editLang, setEditLang] = useState(sf.default_lang);
  const [showPreview, setShowPreview] = useState(() => window.matchMedia('(min-width: 1280px)').matches);

  // The edited state also lives in refs: a save reads what is current when it runs, not what was when it was planned.
  const sfRef = useRef(sf), pagesRef = useRef(pages), saveRef = useRef(save);
  const dirtyKeys = useRef(new Set<PatchKey>()), dirtyPages = useRef(new Set<string>());
  const timer = useRef<ReturnType<typeof setTimeout> | undefined>(undefined);
  const running = useRef<Promise<boolean> | null>(null);
  const setSf = (f: Storefront) => { sfRef.current = f; setSfState(f); };
  const setPages = (p: StorefrontPage[]) => { pagesRef.current = p; setPagesState(p); };
  const setSave = (s: SaveState) => { saveRef.current = s; setSaveState(s); };

  // What only the server changes (status, addresses) follows the query; the edited fields stay as typed.
  useEffect(() => {
    const s = data.storefront;
    setSf({ ...sfRef.current, status: s.status, hosts: s.hosts ?? [], primary_host: s.primary_host, published_at: s.published_at, disabled_at: s.disabled_at });
  }, [data.storefront]); // eslint-disable-line react-hooks/exhaustive-deps

  const flush = useCallback(async (): Promise<boolean> => {
    clearTimeout(timer.current);
    if (running.current) await running.current;
    if (!dirtyKeys.current.size && !dirtyPages.current.size) return saveRef.current.state !== 'error';
    const job = (async () => {
      const keys = [...dirtyKeys.current], paths = [...dirtyPages.current];
      dirtyKeys.current.clear(); dirtyPages.current.clear();
      setSave({ state: 'saving' });
      let sent = false;
      const done = new Set<string>();
      try {
        if (keys.length) {
          const cur = sfRef.current as unknown as Record<string, unknown>;
          const r = await sfApi.save(id, Object.fromEntries(keys.map((k) => [k, cur[k]])) as StorefrontPatch);
          sent = true;
          if (r?.distinct) setDistinct({ ...r.distinct, reasons: r.distinct.reasons ?? [] });
          if (r?.storefront) setSf({ ...sfRef.current, status: r.storefront.status, updated_at: r.storefront.updated_at });
        }
        for (const path of paths) {
          const p = pagesRef.current.find((x) => x.path === path);
          if (p) {
            const r = await sfApi.savePage(id, p);
            if (r?.distinct) setDistinct({ ...r.distinct, reasons: r.distinct.reasons ?? [] });
            // the texts stay as typed (someone may be typing); the server's word on "sample" and "copied" is taken over
            if (r?.page) setPages(pagesRef.current.map((x) => (x.path !== path ? x : {
              ...x, id: r.page.id || x.id,
              sections: x.sections.map((s) => { const srv = (r.page.sections ?? []).find((y) => y.id === s.id); return srv ? { ...s, sample: srv.sample, copied: srv.copied } : s; }),
            })));
          }
          done.add(path);
        }
        setSave({ state: dirtyKeys.current.size || dirtyPages.current.size ? 'dirty' : 'saved' });
        setTick((n) => n + 1);
        qc.invalidateQueries({ queryKey: ['storefront-health', id] });
        if (keys.some((k) => ['package_ids', 'restream_package_ids', 'category_ids', 'trial_package_ids', 'price_adjust_pct', 'periods', 'currency', 'pay_methods'].includes(k))) qc.invalidateQueries({ queryKey: ['storefront-offer', id] });
        if (keys.some((k) => ['name', 'logo', 'theme_id', 'tokens', 'currency', 'is_template'].includes(k))) qc.invalidateQueries({ queryKey: ['storefronts'] });
        return true;
      } catch (e) {
        // what was not saved stays to be saved: the next change or "Try again" sends it once more
        if (!sent) keys.forEach((k) => dirtyKeys.current.add(k));
        paths.filter((p) => !done.has(p)).forEach((p) => dirtyPages.current.add(p));
        setSave({ state: 'error', message: errText(e, t), keys: sent ? [] : keys });
        return false;
      }
    })();
    running.current = job;
    const ok = await job;
    running.current = null;
    if (ok && (dirtyKeys.current.size || dirtyPages.current.size)) timer.current = setTimeout(() => { void flush(); }, SAVE_DELAY);
    return ok;
  }, [id, qc, t]); // eslint-disable-line react-hooks/exhaustive-deps

  const schedule = useCallback(() => {
    setSave({ state: 'dirty' });
    clearTimeout(timer.current);
    timer.current = setTimeout(() => { void flush(); }, SAVE_DELAY);
  }, [flush]); // eslint-disable-line react-hooks/exhaustive-deps

  // leaving the editor saves what is pending; closing the tab with unsaved changes asks first
  useEffect(() => () => { void flush(); }, [flush]);
  useEffect(() => {
    if (save.state === 'saved') return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [save.state]);

  const ro = !canWrite || sf.status === 'disabled' || (isStaff && sf.owner_id !== null);
  const tokens = useMemo(() => tokensOf(meta?.themes, sf.theme_id, sf.tokens), [meta, sf.theme_id, sf.tokens]);
  const langs = useMemo(() => [sf.default_lang, ...sf.langs.filter((l) => l !== sf.default_lang)], [sf.default_lang, sf.langs]);
  const lang = langs.includes(editLang) ? editLang : sf.default_lang;

  const setTab = (v: TabKey) => setParams(v === 'brand' ? {} : { tab: v }, { replace: true });
  const jump = (to: Jump, keepScroll?: boolean) => {
    let path = to.page;
    if (path === undefined && to.section) path = pagesRef.current.find((p) => p.sections.some((s) => s.id === to.section))?.path;
    if (path !== undefined && pagesRef.current.some((p) => p.path === path)) setPagePath(path);
    // a finding about some languages: the first of them is the one edited
    const l = to.lang?.split(',').map((x) => x.trim()).find((x) => langs.includes(x));
    if (l) setEditLang(l);
    setFocus(null); setFocusField(null);
    if (to.section) { setSelected(to.section); setTimeout(() => setFocus(to.section!), 0); }
    else if (to.field && path !== undefined) setTimeout(() => setFocusField(to.field!), 0);
    setTab(to.tab);
    if (!keepScroll) window.scrollTo({ top: 0, behavior: 'smooth' });
  };

  // undo and redo: a page goes back to how it was (its id and place stay the server's); the forms start again from it
  const step = (from: MutableRefObject<Step[]>, to: MutableRefObject<Step[]>) => {
    while (from.current.length) {
      const st = from.current.pop()!;
      const cur = pagesRef.current.find((p) => p.path === st.path);
      if (!cur) continue; // the page was deleted since
      to.current.push({ path: st.path, page: cur, at: 0, own: true });
      setPages(pagesRef.current.map((p) => (p.path === st.path ? { ...st.page, id: cur.id, sort_order: cur.sort_order } : p)));
      dirtyPages.current.add(st.path);
      schedule();
      setPagePath(st.path);
      if (selected && !st.page.sections.some((x) => x.id === selected)) setSelected(null);
      setRev((n) => n + 1);
      break;
    }
    countSteps();
  };
  const undo = () => { if (!ro) step(past, future); };
  const redo = () => { if (!ro) step(future, past); };

  // Ctrl+Z / Ctrl+Shift+Z (and Ctrl+Y) on the Pages tab, outside a text field (where the browser undoes the typing itself)
  const keys = useRef({ undo, redo, on: false });
  keys.current = { undo, redo, on: tab === 'pages' };
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (!keys.current.on || !(e.ctrlKey || e.metaKey) || e.altKey) return;
      const k = e.key.toLowerCase();
      if (k !== 'z' && k !== 'y') return;
      const el = e.target as HTMLElement | null;
      if (el?.closest('input, textarea, select, [contenteditable=""], [contenteditable="true"], [role="dialog"], [role="alertdialog"], [aria-modal="true"]')) return;
      // a confirm or another modal is open: the page behind it must not change
      if (document.querySelector('[role="alertdialog"], [aria-modal="true"]')) return;
      e.preventDefault();
      if (k === 'y' || e.shiftKey) keys.current.redo(); else keys.current.undo();
    };
    window.addEventListener('keydown', onKey);
    return () => window.removeEventListener('keydown', onKey);
  }, []);

  const ed: EditorApi = {
    sf, ro, own: sf.owner_id !== null, staff: isStaff, meta, tokens,
    patch: (p) => {
      if (ro) return;
      setSf({ ...sfRef.current, ...p });
      (Object.keys(p) as PatchKey[]).forEach((k) => dirtyKeys.current.add(k));
      schedule();
    },
    saveError: save.state === 'error' ? { message: save.message ?? '', keys: save.keys ?? [] } : null,
    pages,
    setPage: (path, fn, own) => {
      if (ro) return;
      const before = pagesRef.current.find((p) => p.path === path);
      if (before) {
        const last = past.current[past.current.length - 1], now = Date.now();
        if (!own && last && !last.own && last.path === path && now - last.at < MERGE_MS) last.at = now; // still typing: the same step
        else past.current = [...past.current, { path, page: before, at: now, own: !!own }].slice(-HISTORY);
        future.current = [];
        countSteps();
      }
      setPages(pagesRef.current.map((p) => (p.path === path ? fn(p) : p)));
      dirtyPages.current.add(path);
      schedule();
    },
    addPage: (p) => {
      setPages([...pagesRef.current, p]);
      dirtyPages.current.add(p.path);
      setPagePath(p.path);
      void flush();
    },
    removePage: async (path) => {
      await flush();
      dirtyPages.current.delete(path);
      const p = pagesRef.current.find((x) => x.path === path);
      if (p && p.id > 0) await sfApi.deletePage(id, path);
      // its undo steps go with it: a new page at the same address must not get its content back
      past.current = past.current.filter((x) => x.path !== path); future.current = future.current.filter((x) => x.path !== path); countSteps();
      setPages(pagesRef.current.filter((x) => x.path !== path));
      if (pagePath === path) setPagePath(pagesRef.current[0]?.path ?? '');
      setTick((n) => n + 1);
    },
    orderPages: (paths) => {
      const before = pagesRef.current;
      setPages(paths.map((p, i) => ({ ...before.find((x) => x.path === p)!, sort_order: i + 1 })));
      flush().then(() => sfApi.orderPages(id, paths)).then(() => setTick((n) => n + 1)).catch((e) => { setPages(before); toastError(e); });
    },
    page: pagePath, setPagePath,
    focus, focusField, clearFocusField: () => setFocusField(null), selected, select: setSelected, rev, sectionTypes: data.section_types ?? [], icons: data.icons ?? [], jump, flush,
    fill: async (replace) => reloadWith(() => sfApi.fill(id, replace)),
    rewrite: async (r) => reloadWith(() => sfApi.rewrite(id, r)),
    fix: async (it, action) => { await reloadWith(() => sfApi.fix(id, { code: it.code, page: it.page, section: it.section, field: it.field, lang: it.lang, action })); },
    fixAll: async () => {
      let n = 0;
      await reloadWith(async () => { const d = await sfApi.fix(id, { all: true }); n = d.applied; return d; });
      return n;
    },
  };

  // a change the server makes to the pages (demo content, a rewrite): what is pending is saved first, the editor starts again from the answer
  async function reloadWith(change: () => Promise<Detail>) {
    if (!(await flush())) throw new Error(saveRef.current.message || t('admin.sf_save_error'));
    const d = await change();
    qc.setQueryData(['storefront', id], d);
    if (d.health) qc.setQueryData(['storefront-health', id], d.health); // checked after the change
    else qc.invalidateQueries({ queryKey: ['storefront-health', id] });
    qc.invalidateQueries({ queryKey: ['storefronts'] });
    qc.invalidateQueries({ queryKey: ['storefront-posts', id] });
    qc.invalidateQueries({ queryKey: ['storefront-reviews', id] });
    onReload();
  }

  const refreshAll = () => { qc.invalidateQueries({ queryKey: ['storefronts'] }); qc.invalidateQueries({ queryKey: ['storefront', id] }); };
  const taken = (f: Storefront | undefined) => { if (f) setSf({ ...sfRef.current, status: f.status, published_at: f.published_at, disabled_at: f.disabled_at, primary_host: f.primary_host ?? sfRef.current.primary_host }); refreshAll(); };

  // publishing, from "Ready to publish?": what the server still refuses is listed above the tabs
  const publish = async (): Promise<boolean> => {
    setPublishing(true);
    try {
      if (!(await flush())) return false;
      const r = await sfApi.publish(id);
      setProblems(null);
      taken(r?.storefront);
      toast(t('admin.sf_published_done'));
      return true;
    } catch (e) {
      if (e instanceof SfError && e.status === 422) {
        setProblems(e.body.problems?.length ? e.body.problems : [{ code: 'not_ready', detail: e.message }]);
        if (e.body.distinct) setDistinct({ ...e.body.distinct, reasons: e.body.distinct.reasons ?? [] });
        setReady('closed');
        window.scrollTo({ top: 0, behavior: 'smooth' });
      } else toastError(e);
      return false;
    } finally { setPublishing(false); }
  };
  const unpublish = () => run({
    title: t('admin.sf_unpublish_title', { name: sf.name }), description: t('admin.sf_unpublish_desc'), confirmLabel: t('admin.sf_unpublish'), success: t('admin.sf_unpublished_done'),
    action: async () => taken((await sfApi.unpublish(id))?.storefront),
  });
  const close = () => run({
    title: t('admin.sf_close_title', { name: sf.name }), description: t('admin.sf_close_desc', { host: sf.primary_host || t('admin.sf_no_domain'), days: 30 }), danger: true,
    confirmLabel: t('admin.sf_close'), success: t('admin.sf_closed_done'),
    action: async () => { await flush(); await sfApi.close(id); refreshAll(); nav('/storefronts'); },
  });
  const restore = async () => {
    try { taken((await sfApi.restore(id))?.storefront); toast(t('admin.sf_restored')); } catch (e) { toast(errText(e, t), 'error'); }
  };
  const previewLink = async (how: 'open' | 'copy') => {
    const tabWin = how === 'open' ? window.open('', '_blank') : null; // opened now: after the request a pop-up blocker would stop it
    try {
      await flush();
      const r = await sfApi.preview(id);
      const url = new URL(r.url, window.location.origin).toString();
      if (tabWin) tabWin.location.href = url;
      else if (how === 'copy') { await copyText(url); toast(t('admin.sf_preview_copied')); }
    } catch (e) { tabWin?.close(); toastError(e); }
  };

  const healthQ = useQuery({ queryKey: ['storefront-health', id], queryFn: () => sfApi.health(id), initialData: data.health ?? undefined, staleTime: 5000 });
  const health = healthQ.data;
  const page = pages.find((p) => p.path === pagePath) ?? pages[0];
  const withPreview = WITH_PREVIEW.includes(tab);
  const rewrite = pages.reduce((n, p) => n + p.sections.filter((s) => s.sample || s.copied).length, 0);
  // nothing of its own yet: no pages, or only sample and copied text
  const bare = !ro && pages.every((p) => p.sections.every((s) => s.sample || s.copied));

  const tabs: TabItem<TabKey>[] = [
    { value: 'brand', label: t('admin.sf_tab_brand'), icon: <SwatchBook /> },
    { value: 'pages', label: t('admin.sf_tab_pages'), icon: <FileText />, count: rewrite || undefined },
    { value: 'offer', label: t('admin.sf_tab_offer'), icon: <Tags /> },
    { value: 'seo', label: t('admin.sf_tab_seo'), icon: <Languages /> },
    { value: 'legal', label: t('admin.sf_tab_legal'), icon: <Scale /> },
    { value: 'options', label: t('admin.sf_tab_options'), icon: <SlidersHorizontal /> },
    { value: 'domains', label: t('admin.sf_tab_domains'), icon: <Globe />, alert: !sf.primary_host },
    { value: 'posts', label: t('admin.sf_tab_posts'), icon: <Newspaper /> },
    { value: 'reviews', label: t('admin.sf_tab_reviews'), icon: <Star /> },
    { value: 'stats', label: t('admin.sf_tab_stats'), icon: <BarChart3 /> },
    { value: 'health', label: t('admin.sf_tab_health'), icon: <HeartPulse />, alert: !!health && !health.ok },
  ];
  const problemTab: Record<string, TabKey | undefined> = { no_domain: 'domains', no_legal: 'legal', no_plans: 'offer', no_payment: 'offer', sample_text: 'pages' };

  return (
    <EditLangProvider value={{ lang, setLang: setEditLang, langs, def: sf.default_lang }}>
      {/* the publish bar */}
      <PageTopBar className="flex flex-wrap items-center gap-x-3 gap-y-2 px-4 py-3 lg:px-8">
        <Link to="/storefronts" className={buttonClass({ variant: 'ghost', size: 'icon-sm' })} aria-label={t('admin.sf_back')} title={t('admin.sf_back')}><ArrowLeft /></Link>
        <SfLogo sf={sf} themes={meta?.themes} size={32} />
        <div className="min-w-0 flex-1">
          <h1 className="flex flex-wrap items-center gap-2 text-base leading-6 font-semibold text-text"><span className="truncate">{sf.name || '–'}</span><StatusPill status={sf.status} /></h1>
          <p className="truncate text-xs text-muted">
            {sf.primary_host || t('admin.sf_no_domain')}{sf.owner_name ? ` · ${sf.owner_name}` : ''}{sf.status === 'published' && sf.published_at ? ` · ${t('admin.sf_published_since', { when: fmtRelative(sf.published_at, uiLang) })}` : ''}
          </p>
        </div>
        {!ro && <SaveBadge save={save} onRetry={() => { void flush(); }} />}
        {!ro && tab === 'pages' && (
          <span className="flex items-center">
            <Button size="icon-sm" variant="ghost" icon={<Undo />} disabled={!steps.undo} onClick={undo} aria-keyshortcuts="Control+Z"
              aria-label={t('admin.sf_undo')} title={`${t('admin.sf_undo')} (Ctrl+Z)`} />
            <Button size="icon-sm" variant="ghost" icon={<Redo />} disabled={!steps.redo} onClick={redo} aria-keyshortcuts="Control+Shift+Z"
              aria-label={t('admin.sf_redo')} title={`${t('admin.sf_redo')} (Ctrl+Shift+Z)`} />
          </span>
        )}
        <div className="flex flex-wrap items-center gap-2">
          {withPreview && <Button size="sm" variant="ghost" icon={<PanelRight />} aria-pressed={showPreview} onClick={() => setShowPreview((v) => !v)}>{t(showPreview ? 'admin.sf_preview_hide' : 'admin.sf_preview_show')}</Button>}
          {sf.status === 'published' && sf.primary_host && <a href={liveURL(sf)} target="_blank" rel="noreferrer" className={buttonClass({ size: 'sm' })}><ExternalLink />{t('admin.sf_open_live')}</a>}
          {sf.status !== 'disabled' && <Button size="sm" icon={<Eye />} onClick={() => previewLink('open')}>{t('admin.sf_preview_link')}</Button>}
          {!ro && sf.status === 'draft' && <Button size="sm" variant="primary" icon={<Rocket />} loading={publishing} onClick={() => setReady('check')}>{t('admin.sf_publish')}</Button>}
          {!ro && sf.status === 'published' && !sf.is_default && <Button size="sm" icon={<Undo2 />} onClick={unpublish}>{t('admin.sf_unpublish')}</Button>}
          {sf.status === 'disabled' && canWrite && <Button size="sm" variant="primary" icon={<ArchiveRestore />} onClick={restore}>{t('admin.sf_restore')}</Button>}
          {canWrite && sf.status !== 'disabled' && (
            <Menu label={t('admin.actions')} items={[
              { label: t('admin.sf_preview_copy'), icon: <Copy />, onSelect: () => previewLink('copy') },
              ...(ro ? [] : [{ label: t('admin.sf_duplicate'), icon: <Copy />, onSelect: () => setDup(true) }]),
              'separator' as const,
              { label: t('admin.sf_reset'), icon: <RotateCcw />, danger: true, onSelect: () => setDialog('reset') },
              ...(sf.is_default ? [] : [
                { label: t('admin.sf_close'), icon: <XCircle />, danger: true, onSelect: close },
                { label: t('admin.sf_delete_shop'), icon: <Trash2 />, danger: true, onSelect: () => setDialog('delete') },
              ]),
            ]} />
          )}
        </div>
      </PageTopBar>

      <div className="space-y-4">
        {sf.status === 'disabled' && <Alert tone="warning" title={t('admin.sf_closed_banner')}>{t('admin.sf_closed_banner_desc', { days: 30 })}</Alert>}
        {isStaff && sf.owner_id !== null && sf.status !== 'disabled' && <Alert tone="info">{t('admin.sf_reseller_readonly', { name: sf.owner_name || `#${sf.owner_id}` })}</Alert>}
        {problems && (
          <Alert tone="danger" title={t('admin.sf_problems_title')}>
            <ul className="mt-1 space-y-1">
              {problems.map((p, i) => {
                const key = `admin.sf_problem_${p.code}`, text = t(key);
                const to = problemTab[p.code];
                return (
                  <li key={i} className="flex flex-wrap items-baseline gap-x-2">
                    <span>• {text === key ? p.detail || p.code : text}{text !== key && p.detail ? <span className="text-text-2"> ({p.detail})</span> : null}</span>
                    {to && <button type="button" className="font-medium underline" onClick={() => jump({ tab: to })}>{t('admin.sf_fix_in', { tab: t(`admin.sf_tab_${to}`) })}</button>}
                  </li>
                );
              })}
            </ul>
          </Alert>
        )}
        {sf.status === 'published' && !distinct.passed && <Alert tone="danger" title={t('admin.sf_distinct_published_title')}>{t('admin.sf_distinct_published')}</Alert>}
        {bare && <FillPrompt ed={ed} empty={pages.length === 0} />}
        <DistinctPanel distinct={distinct} ed={ed} onChecked={setDistinct} />
        <Tabs<TabKey> value={tab} onChange={setTab} items={tabs} />

        <div className={cn('grid items-start gap-6', withPreview && showPreview && 'xl:grid-cols-[minmax(0,1fr)_minmax(0,26rem)] 2xl:grid-cols-[minmax(0,1fr)_minmax(0,36rem)]')}>
          <div className="min-w-0">
            {tab === 'brand' && <BrandTab ed={ed} />}
            {tab === 'pages' && <PagesTab ed={ed} />}
            {tab === 'offer' && <OfferTab ed={ed} />}
            {tab === 'seo' && <SeoTab ed={ed} />}
            {tab === 'legal' && <LegalTab ed={ed} />}
            {tab === 'options' && <OptionsTab ed={ed} />}
            {tab === 'domains' && <DomainsTab ed={ed} />}
            {tab === 'posts' && <PostsTab ed={ed} />}
            {tab === 'reviews' && <ReviewsTab ed={ed} />}
            {tab === 'stats' && <Suspense fallback={<Skeleton className="h-80" />}><StatsTab ed={ed} /></Suspense>}
            {tab === 'health' && <HealthTab health={health} loading={healthQ.isFetching} error={healthQ.error} onRefresh={() => healthQ.refetch()} ed={ed} onReady={sf.status === 'draft' && !ro ? () => setReady('check') : undefined} />}
          </div>
          {withPreview && showPreview && sf.status !== 'disabled' && (
            <Preview id={id} slug={sf.slug} page={page} tokens={sf.tokens} themeID={sf.theme_id} lang={lang} tick={tick} onAddPage={ed.ro ? undefined : () => setTab('pages')}
              selected={selected} onPick={(sec) => jump({ tab: 'pages', page: page?.path, section: sec }, true)}
              className="order-first h-[70vh] xl:sticky xl:top-[8.5rem] xl:order-none xl:h-[calc(100vh-10rem)]" />
          )}
        </div>
      </div>
      {dup && <DuplicateDialog f={sf} onClose={() => setDup(false)} />}
      {dialog === 'reset' && <ResetDialog f={sf} themes={meta?.themes ?? []} onClose={() => setDialog(null)} run={(theme, name) => reloadWith(() => sfApi.reset(id, theme, name))} />}
      {dialog === 'delete' && <DeleteDialog f={sf} onClose={() => setDialog(null)} onDone={() => { clearTimeout(timer.current); dirtyKeys.current.clear(); dirtyPages.current.clear(); nav('/storefronts'); }} />}
      {ready !== 'closed' && (
        <ReadyDialog ed={ed} mode={ready} setMode={setReady} health={health} refetchHealth={() => healthQ.refetch()} distinct={distinct} setDistinct={setDistinct}
          publishing={publishing} onPublish={publish} />
      )}
    </EditLangProvider>
  );
}

/** Where the changes are: saved, on their way, or refused (with the reason and a way to try again). */
function SaveBadge({ save, onRetry }: { save: SaveState; onRetry: () => void }) {
  const { t } = useI18n();
  return (
    <div role="status" aria-live="polite" className="flex max-w-full items-center gap-2 text-[13px]">
      {save.state === 'saved' && <span className="inline-flex items-center gap-1.5 text-muted"><CloudCheck className="size-4 text-success" />{t('admin.sf_save_saved')}</span>}
      {save.state === 'dirty' && <span className="inline-flex items-center gap-1.5 text-text-2"><span className="size-1.5 rounded-full bg-warning" />{t('admin.sf_save_dirty')}</span>}
      {save.state === 'saving' && <span className="inline-flex items-center gap-1.5 text-text-2"><LoaderCircle className="size-4 animate-spin" />{t('admin.sf_save_saving')}</span>}
      {save.state === 'error' && (
        <>
          <span className="inline-flex min-w-0 items-center gap-1.5 text-danger" title={save.message}><CircleAlert className="size-4 shrink-0" /><span className="max-w-64 truncate">{t('admin.sf_save_error')}{save.message ? `: ${save.message}` : ''}</span></span>
          <Button size="sm" onClick={onRetry}>{t('admin.retry')}</Button>
        </>
      )}
    </div>
  );
}

const reasonTab = (r: SFReason): TabKey => (r.code === 'same_look' || r.code === 'same_identity' ? 'brand' : r.code === 'same_title' && r.page === undefined && !r.section ? 'seo' : 'pages');

/**
 * The distinctness check, always in view: the score against the other
 * storefronts of the panel, what stops publishing and what is only a
 * warning, each with a link to where it is fixed.
 */
function DistinctPanel({ distinct, ed, onChecked }: { distinct: SFDistinct; ed: EditorApi; onChecked: (d: SFDistinct) => void }) {
  const { t, lang } = useI18n();
  const toastError = useToastError();
  const run = useConfirmAction();
  const blocks = distinct.reasons.filter((r) => r.block), warns = distinct.reasons.filter((r) => !r.block);
  const [open, setOpen] = useState(blocks.length > 0);
  const [busy, setBusy] = useState(false);
  const check = async () => {
    setBusy(true);
    try {
      await ed.flush();
      const d = await sfApi.distinct(ed.sf.id);
      onChecked({ ...d, reasons: d.reasons ?? [] });
      if ((d.reasons ?? []).length) setOpen(true);
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  const never = !distinct.checked_at;
  const tone = never ? 'neutral' : distinct.passed ? (warns.length ? 'warning' : 'success') : 'danger';
  const ring = { neutral: 'border-border-strong text-muted', success: 'border-success text-success', warning: 'border-warning text-warning', danger: 'border-danger text-danger' }[tone];
  const pageName = (path: string | undefined) => {
    const p = ed.pages.find((x) => x.path === (path ?? ''));
    return p ? p.title?.[ed.sf.default_lang] || t(`admin.sf_kind_${p.kind}`) : `/${path ?? ''}`;
  };
  const sentence = (r: SFReason) => {
    const key = `admin.sf_reason_${r.code}`;
    const s = t(key, { other: r.other || t('admin.sf_reason_another'), page: pageName(r.page) });
    return s === key ? r.detail || r.code : s;
  };
  // what a rewrite takes: a section, a page, the site's title, or every page
  const rewriteWhat = (r: SFReason) => {
    const site = !r.page && !!r.detail?.startsWith('site ');
    if (r.section) return 'section';
    if (r.code === 'same_title') return site ? 'seo' : 'heads';
    return site ? 'site' : 'page';
  };
  const rewrite = (r: SFReason) => run({
    title: t('admin.sf_rewrite_title'), description: t(`admin.sf_rewrite_desc_${rewriteWhat(r)}`, { page: pageName(r.page) }), confirmLabel: t('admin.sf_rewrite_action'),
    success: t('admin.sf_rewrite_done'), action: () => ed.rewrite(r),
  });
  return (
    <Card>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 px-5 py-3">
        <span className={cn('tabular grid size-11 shrink-0 place-items-center rounded-full border-[3px] text-sm font-bold', ring)} aria-hidden>{never ? '–' : distinct.score}</span>
        <div className="min-w-48 flex-1">
          <h2 className="flex flex-wrap items-center gap-2 text-sm font-semibold text-text">
            <Fingerprint className="size-4 text-muted" />{t('admin.sf_distinct_title')}
            {!never && <span className="sr-only">{t('admin.sf_distinct_score', { score: distinct.score })}</span>}
            {blocks.length > 0 && <Badge tone="danger">{t('admin.sf_distinct_blocks', { n: blocks.length })}</Badge>}
            {warns.length > 0 && <Badge tone="warning">{t('admin.sf_distinct_warns', { n: warns.length })}</Badge>}
          </h2>
          <p className="text-[13px] text-muted">
            {never ? t('admin.sf_distinct_never') : distinct.passed ? t('admin.sf_distinct_passed') : t('admin.sf_distinct_failed')}
            {distinct.checked_at ? ` · ${t('admin.sf_distinct_checked', { when: fmtRelative(distinct.checked_at, lang) })}` : ''}
          </p>
        </div>
        <Button size="sm" variant="ghost" icon={<RefreshCw className={cn(busy && 'animate-spin')} />} disabled={busy} onClick={check}>{t('admin.check_now')}</Button>
        <Button size="sm" variant="ghost" aria-expanded={open} icon={open ? <ChevronUp /> : <ChevronDown />} onClick={() => setOpen((v) => !v)}>{t(open ? 'admin.sf_distinct_less' : 'admin.sf_distinct_more')}</Button>
      </div>
      {open && (
        <div className="border-t border-border px-5 py-3">
          {distinct.reasons.length === 0 && <p className="flex items-center gap-2 text-sm text-text-2"><CircleCheck className="size-4 text-success" />{t('admin.sf_distinct_clean')}</p>}
          <ul className="space-y-2">
            {[...blocks, ...warns].map((r, i) => (
              <li key={i} className="flex flex-wrap items-start gap-x-3 gap-y-1 text-sm">
                {r.block ? <CircleAlert className="mt-0.5 size-4 shrink-0 text-danger" /> : <TriangleAlert className="mt-0.5 size-4 shrink-0 text-warning" />}
                <span className="min-w-48 flex-1 text-text">
                  <span className="sr-only">{t(r.block ? 'admin.sf_distinct_block' : 'admin.sf_distinct_warn')}: </span>{sentence(r)}
                  {r.detail && sentence(r) !== r.detail && <span className="block text-xs text-muted">{r.detail}</span>}
                </span>
                <span className="flex shrink-0 items-center gap-3">
                  {!ed.ro && REWRITABLE.includes(r.code) && (
                    <button type="button" className="inline-flex items-center gap-1 text-[13px] font-medium text-primary underline" onClick={() => rewrite(r)}>
                      <WandSparkles className="size-3.5" aria-hidden />{t('admin.sf_rewrite_action')}
                    </button>
                  )}
                  <button type="button" className="text-[13px] font-medium text-primary underline" onClick={() => ed.jump({ tab: reasonTab(r), page: r.page, section: r.section })}>{t('admin.sf_distinct_go')}</button>
                </span>
              </li>
            ))}
          </ul>
          <p className="mt-3 text-xs text-muted">{t('admin.sf_distinct_about')}</p>
        </div>
      )}
    </Card>
  );
}

/** A storefront with nothing of its own yet: one click fills it with the theme's pages and texts written for it. */
function FillPrompt({ ed, empty }: { ed: EditorApi; empty: boolean }) {
  const { t } = useI18n();
  const toast = useToast();
  const toastError = useToastError();
  const [busy, setBusy] = useState(false);
  const fill = async () => {
    setBusy(true);
    try { await ed.fill(false); toast(t('admin.sf_fill_done')); } catch (e) { toastError(e); setBusy(false); }
  };
  return (
    <Card className="border-primary/40 bg-primary-soft/30">
      <div className="flex flex-wrap items-center gap-x-4 gap-y-3 px-5 py-4">
        <span className="grid size-11 shrink-0 place-items-center rounded-full bg-primary-soft text-primary [&_svg]:size-5"><WandSparkles /></span>
        <div className="min-w-56 flex-1">
          <h2 className="text-sm font-semibold text-text">{t(empty ? 'admin.sf_fill_title_empty' : 'admin.sf_fill_title')}</h2>
          <p className="text-[13px] text-text-2">{t('admin.sf_fill_desc')}</p>
        </div>
        <Button variant="primary" icon={<WandSparkles />} loading={busy} onClick={fill}>{t('admin.sf_fill_button')}</Button>
      </div>
    </Card>
  );
}

/** The checklist of what a storefront needs to sell, each point with its state, its fixes and where to fix it. */
function HealthTab({ health, loading, error, onRefresh, ed, onReady }: { health: Health | undefined; loading: boolean; error: unknown; onRefresh: () => void; ed: EditorApi; onReady?: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const toastError = useToastError();
  const [busy, setBusy] = useState(false);
  const order = { error: 0, warn: 1, ok: 2 };
  const items = [...(health?.items ?? [])].sort((a, b) => order[a.level] - order[b.level]);
  const safe = items.filter((i) => i.safe).length;
  const fixAll = async () => {
    setBusy(true);
    try { const n = await ed.fixAll(); toast(t('admin.sf_ready_fix_all_done', { n })); } catch (e) { toastError(e); setBusy(false); }
  };
  return (
    <Card>
      <CardHeader icon={<HeartPulse />} title={t('admin.sf_health_title')} description={health ? t(health.ok ? 'admin.sf_health_ok' : 'admin.sf_health_not_ok') : t('admin.sf_health_sub')}
        actions={(
          <div className="flex flex-wrap gap-2">
            {!ed.ro && safe > 0 && <Button size="sm" icon={<WandSparkles />} disabled={busy} onClick={fixAll}>{t('admin.sf_ready_fix_all', { n: safe })}</Button>}
            {onReady && <Button size="sm" icon={<Rocket />} onClick={onReady}>{t('admin.sf_ready_open')}</Button>}
            <Button size="sm" icon={<RefreshCw className={cn(loading && 'animate-spin')} />} disabled={loading} onClick={onRefresh}>{t('admin.check_now')}</Button>
          </div>
        )} />
      {error ? <CardBody><Alert tone="danger">{(error as Error).message}</Alert></CardBody> : null}
      {!health && !error && <CardBody><Skeleton className="h-40" /></CardBody>}
      <ul className="divide-y divide-border">
        {items.map((i, n) => <FindingRow key={n} it={i} ed={ed} busy={busy} onBusy={setBusy} />)}
      </ul>
    </Card>
  );
}
