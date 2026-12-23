import { useEffect, useLayoutEffect, useRef, useState } from 'react';
import { FilePlus2, LoaderCircle, Monitor, RefreshCw, Smartphone } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Button, Segmented, cn } from '../../components/ui';
import { SfError, sfApi, type StorefrontPage } from './api';

// The live preview of the editor: the page being edited, rendered by the
// server from the unsaved state (page, theme, tokens) a moment after every
// change, shown in a frame at desktop or phone width. A storefront without
// pages (the shop of before starts with none) has nothing to draw: the pane
// says so and leads to the pages. A click on a section picks it in the
// editor; the section picked there is outlined here and stays in view while
// the page is drawn again.

const WIDTH = { desktop: 1280, mobile: 390 };
const TOKEN_LIFE = 50 * 60_000; // the server keeps a preview token for an hour
// what the frame adds to the page: the sections show they can be clicked, the picked one is outlined
const PICK_CSS = `<style>[data-sf-pick]{cursor:pointer}[data-sf-pick]:hover{outline:2px dashed rgba(37,99,235,.6);outline-offset:-2px}`
  + `[data-sf-pick].sf-picked{outline:3px solid #2563eb;outline-offset:-3px}</style>`;

export function Preview({ id, slug, page, tokens, themeID, lang, tick, onAddPage, selected, onPick, className }: {
  id: number; slug: string; page: StorefrontPage | undefined; tokens: Record<string, string>; themeID: string; lang: string;
  /** counts the saves: what is not part of the request (name, logo, offer) shows after it was saved */
  tick: number;
  /** a storefront without pages: where to add one (no button without it) */
  onAddPage?: () => void;
  /** the section picked in the editor (outlined), and what a click on a section does */
  selected?: string | null; onPick?: (section: string) => void;
  className?: string;
}) {
  const { t } = useI18n();
  const [device, setDevice] = useState<'desktop' | 'mobile'>('desktop');
  const [html, setHtml] = useState('');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [again, setAgain] = useState(0);
  const token = useRef<{ value: string; at: number } | null>(null);
  const box = useRef<HTMLDivElement>(null);
  const [size, setSize] = useState({ w: 0, h: 0 });
  const frame = useRef<HTMLIFrameElement>(null);
  const pickRef = useRef(onPick), pageRef = useRef(page);
  pickRef.current = onPick; pageRef.current = page;
  const shown = useRef<string | null>(null); // the section the frame was last scrolled to

  // marks the sections of the drawn page and outlines the picked one; `scroll`: brings it into view
  const mark = (scroll: 'smooth' | 'instant' | false) => {
    const doc = frame.current?.contentDocument, win = frame.current?.contentWindow;
    if (!doc || !win || !page) return;
    for (const sec of page.sections) {
      const el = doc.getElementById(sec.id);
      if (!el) continue;
      el.setAttribute('data-sf-pick', '');
      el.classList.toggle('sf-picked', sec.id === selected);
      // the frame's own scroll only: scrollIntoView would move the editor too
      if (sec.id === selected && scroll) win.scrollTo({ top: Math.max(0, el.getBoundingClientRect().top + win.scrollY - 12), behavior: scroll });
    }
    if (scroll) shown.current = selected ?? null;
  };
  const onLoad = () => {
    const doc = frame.current?.contentDocument;
    if (!doc) return;
    doc.addEventListener('click', (e) => {
      const ids = new Set(pageRef.current?.sections.map((x) => x.id));
      for (let n = e.target as Element | null; n; n = n.parentElement) {
        if (n.id && ids.has(n.id) && n.hasAttribute('data-sf-pick')) {
          if ((e.target as Element).closest('a')) e.preventDefault(); // a link in the section picks it, it does not lead away
          pickRef.current?.(n.id);
          return;
        }
      }
    });
    mark(selected ? 'instant' : false); // drawn again after a change: back to the section being edited
  };
  // picked in the editor: outlined, and scrolled to when it is another one
  useEffect(() => { mark(selected !== shown.current ? 'smooth' : false); }, [selected]); // eslint-disable-line react-hooks/exhaustive-deps

  useLayoutEffect(() => {
    const el = box.current;
    if (!el) return;
    const measure = () => setSize({ w: el.clientWidth, h: el.clientHeight });
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    return () => ro.disconnect();
  }, []);

  useEffect(() => {
    if (!page) return;
    const ctl = new AbortController();
    const timer = setTimeout(async () => {
      setBusy(true);
      const getToken = async (fresh: boolean) => {
        if (fresh || !token.current || Date.now() - token.current.at > TOKEN_LIFE) token.current = { value: (await sfApi.preview(id)).token, at: Date.now() };
        return token.current.value;
      };
      const body = { path: page.path, lang, page, tokens, theme_id: themeID };
      try {
        let out: string;
        try {
          out = await sfApi.render(slug, await getToken(false), body, ctl.signal);
        } catch (e) {
          // a token that ran out: one more try with a new one
          if (!(e instanceof SfError) || (e.status !== 401 && e.status !== 403)) throw e;
          out = await sfApi.render(slug, await getToken(true), body, ctl.signal);
        }
        if (ctl.signal.aborted) return;
        if (!out.trim()) throw new Error(t('admin.sf_preview_empty'));
        // links open nowhere: the frame may not open windows, so a click cannot leave the preview
        setHtml(out.replace(/<head[^>]*>/i, (m) => `${m}<base target="_blank">${PICK_CSS}`));
        setError(null);
      } catch (e) {
        if (!ctl.signal.aborted) setError(e instanceof Error ? e.message : String(e));
      } finally {
        if (!ctl.signal.aborted) setBusy(false);
      }
    }, 500);
    return () => { clearTimeout(timer); ctl.abort(); };
  }, [id, slug, page, tokens, themeID, lang, tick, again]);

  const w = WIDTH[device];
  const scale = size.w ? Math.min(1, size.w / w) : 1;
  return (
    <section aria-label={t('admin.preview')} className={cn('flex min-h-0 flex-col overflow-hidden rounded-lg border border-border bg-surface', className)}>
      <header className="flex flex-wrap items-center gap-2 border-b border-border px-3 py-2">
        <h3 className="mr-auto flex items-center gap-2 text-sm font-semibold text-text">
          {t('admin.preview')}
          {onPick && page && <span className="hidden text-xs font-normal text-muted 2xl:inline">{t('admin.sf_preview_pick')}</span>}
          {busy && <LoaderCircle className="size-3.5 animate-spin text-muted" aria-label={t('ui.loading')} />}
        </h3>
        <Segmented size="sm" value={device} onChange={setDevice} options={[
          { value: 'desktop', label: <span className="flex items-center gap-1.5"><Monitor className="size-3.5" /><span className="sr-only sm:not-sr-only">{t('admin.sf_preview_desktop')}</span></span> },
          { value: 'mobile', label: <span className="flex items-center gap-1.5"><Smartphone className="size-3.5" /><span className="sr-only sm:not-sr-only">{t('admin.sf_preview_mobile')}</span></span> },
        ]} />
        <Button size="icon-sm" variant="ghost" icon={<RefreshCw />} aria-label={t('admin.refresh')} title={t('admin.refresh')} onClick={() => setAgain((n) => n + 1)} />
      </header>
      <div ref={box} className="relative min-h-0 flex-1 overflow-hidden bg-surface-3">
        {!page ? (
          <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
            <p className="text-sm font-medium text-text">{t('admin.sf_preview_no_pages')}</p>
            <p className="max-w-sm text-[13px] text-muted">{t('admin.sf_preview_no_pages_desc')}</p>
            {onAddPage && <Button size="sm" icon={<FilePlus2 />} onClick={onAddPage}>{t('admin.sf_preview_add_page')}</Button>}
          </div>
        ) : error && !html ? (
          <div className="flex h-full flex-col items-center justify-center gap-3 p-6 text-center">
            <p className="text-sm font-medium text-text">{t('admin.sf_preview_failed')}</p>
            <p className="max-w-sm text-[13px] text-muted">{error}</p>
            <Button size="sm" icon={<RefreshCw />} onClick={() => setAgain((n) => n + 1)}>{t('admin.retry')}</Button>
          </div>
        ) : !html ? (
          <div className="flex h-full items-center justify-center text-muted"><LoaderCircle className="size-5 animate-spin" /></div>
        ) : (
          <iframe ref={frame} onLoad={onLoad} title={t('admin.preview')} srcDoc={html} sandbox="allow-same-origin" tabIndex={-1} className="absolute top-0 border-0 bg-white"
            style={{ width: w, height: size.h / scale, left: Math.max(0, (size.w - w * scale) / 2), transform: `scale(${scale})`, transformOrigin: 'top left' }} />
        )}
        {error && html && <p className="absolute inset-x-0 bottom-0 bg-danger px-3 py-1.5 text-xs text-white">{t('admin.sf_preview_stale')} {error}</p>}
      </div>
    </section>
  );
}
