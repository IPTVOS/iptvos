import { useEffect, useRef, useState, type KeyboardEvent } from 'react';
import {
  ArrowDown, ArrowDownToLine, ArrowUp, ArrowUpToLine, ChevronDown, ChevronRight, ChevronsDownUp, ChevronsUpDown, CopyPlus, Eye, EyeOff, FileText, GripVertical, Home, PenLine, Plus, RefreshCw, Settings2,
  Shuffle, Trash2, WandSparkles,
} from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, FormModal, Input, Menu, Select, Switch, cn, useConfirmAction, useDeleteAction, useToast, useToastError } from '../../components/ui';
import { sfApi, type SFSection, type StorefrontPage } from './api';
import { LField, LangStrip, TONES, useEditLang, type EditorApi } from './shared';
import { blankSection, SECTION_ICON, SectionForm, sectionSummary } from './SectionForms';
import { SectionPicker, type SectionChoice } from './SectionPicker';

// Pages: the pages of the storefront (add, name, switch on, order, delete)
// and, for the one picked, its sections – each with the form of its type.

const KINDS = ['home', 'pricing', 'faq', 'devices', 'channels', 'contact', 'custom'];
const RESERVED = ['shop', 'account', 'api', 'static', 'status', 'sf', '_sf', 'logos', 'posters', 'blog', 'news', 'offers', 'help', 'review', 'sitemap', 'robots', 'player', 'live', 'movie',
  'series', 'get', 'xmltv', 'c', 'portal', 'panel', 'en', 'de', 'tr', 'es', 'fr'];
const MAX_SECTIONS = 30;

export function PagesTab({ ed }: { ed: EditorApi }) {
  const { t } = useI18n();
  const { lang, def } = useEditLang();
  const del = useDeleteAction();
  const run = useConfirmAction();
  const toast = useToast();
  const toastError = useToastError();
  const [adding, setAdding] = useState(false);
  const [settings, setSettings] = useState(false);
  const settingsRef = useRef<HTMLDivElement>(null);
  // a finding about the page's title or description opens its settings
  useEffect(() => {
    if (ed.focusField !== 'title' && ed.focusField !== 'description') return;
    setSettings(true);
    ed.clearFocusField();
    requestAnimationFrame(() => settingsRef.current?.scrollIntoView({ block: 'center', behavior: 'smooth' }));
  }, [ed.focusField]); // eslint-disable-line react-hooks/exhaustive-deps
  const pages = ed.pages;
  const page = pages.find((p) => p.path === ed.page) ?? pages[0];
  const nameOf = (p: StorefrontPage) => p.title?.[lang] || p.title?.[def] || t(`admin.sf_kind_${KINDS.includes(p.kind) ? p.kind : 'custom'}`);
  const move = (i: number, by: -1 | 1) => {
    const paths = pages.map((p) => p.path);
    [paths[i], paths[i + by]] = [paths[i + by], paths[i]];
    ed.orderPages(paths);
  };

  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-end justify-between gap-x-6 gap-y-3">
        <LangStrip />
        <Field label={t('admin.sf_tone')} hint={t('admin.sf_tone_hint')} className="w-full sm:w-72">
          {(id) => (
            <Select id={id} value={ed.sf.audience?.tone || 'friendly'} disabled={ed.ro} onChange={(e) => ed.patch({ audience: { ...ed.sf.audience, tone: e.target.value === 'friendly' ? '' : e.target.value } })}>
              {TONES.map((x) => <option key={x} value={x}>{t(`admin.sf_tone_${x}`)}</option>)}
            </Select>
          )}
        </Field>
      </div>
      <Card>
        <CardHeader icon={<FileText />} title={t('admin.sf_pages_title')} description={t('admin.sf_pages_sub')}
          actions={!ed.ro && (
            <span className="flex items-center gap-1">
              <Button size="sm" icon={<Plus />} onClick={() => setAdding(true)}>{t('admin.sf_page_add')}</Button>
              <Menu label={t('admin.actions')} items={[
                { label: t('admin.sf_fill_button'), icon: <WandSparkles />, onSelect: () => { ed.fill(false).then(() => toast(t('admin.sf_fill_done')), toastError); } },
                {
                  label: t('admin.sf_regenerate'), icon: <RefreshCw />,
                  onSelect: () => run({ title: t('admin.sf_regenerate_title'), description: t('admin.sf_regenerate_desc'), confirmLabel: t('admin.sf_regenerate'), danger: true, success: t('admin.sf_regenerate_done'), action: () => ed.fill(true) }),
                },
              ]} />
            </span>
          )} />
        <ul className="divide-y divide-border">
          {pages.map((p, i) => {
            const on = p.path === page?.path;
            const rewrite = p.sections.filter((s) => s.sample || s.copied).length;
            return (
              <li key={p.path} className={cn('flex flex-wrap items-center gap-x-2 gap-y-1 py-2 pr-3 pl-2', on && 'bg-primary-soft/40')}>
                <button type="button" aria-current={on ? 'page' : undefined} onClick={() => ed.setPagePath(p.path)}
                  className="flex min-w-32 flex-1 items-center gap-2.5 rounded-md px-2 py-1.5 text-left hover:bg-surface-3">
                  {p.path === '' ? <Home className="size-4 shrink-0 text-muted" /> : <FileText className="size-4 shrink-0 text-muted" />}
                  <span className="min-w-0">
                    <span className={cn('block truncate text-sm font-medium', on ? 'text-primary' : 'text-text')}>{nameOf(p)}</span>
                    <code className="block truncate text-xs text-muted">/{p.path}</code>
                  </span>
                </button>
                {rewrite > 0 && <Badge tone="warning">{t('admin.sf_rewrite_n', { n: rewrite })}</Badge>}
                {!p.enabled && <Badge>{t('admin.sf_page_off')}</Badge>}
                {!ed.ro && (
                  <span className="flex items-center">
                    <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} disabled={i === 0} aria-label={t('admin.move_up')} title={t('admin.move_up')} onClick={() => move(i, -1)} />
                    <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} disabled={i === pages.length - 1} aria-label={t('admin.move_down')} title={t('admin.move_down')} onClick={() => move(i, 1)} />
                    <Menu label={t('admin.actions')} items={[
                      { label: t('admin.sf_page_settings'), icon: <Settings2 />, onSelect: () => { ed.setPagePath(p.path); setSettings(true); } },
                      { label: t(p.enabled ? 'admin.sf_page_disable' : 'admin.sf_page_enable'), icon: p.enabled ? <EyeOff /> : <Eye />, onSelect: () => ed.setPage(p.path, (x) => ({ ...x, enabled: !x.enabled }), true) },
                      ...(p.path === '' ? [] : ['separator' as const, {
                        label: t('admin.delete'), icon: <Trash2 />, danger: true,
                        onSelect: () => del({ title: t('admin.sf_page_delete', { name: nameOf(p) }), description: t('admin.sf_page_delete_desc'), action: () => ed.removePage(p.path) }),
                      }]),
                    ]} />
                  </span>
                )}
              </li>
            );
          })}
        </ul>
        {pages.length === 0 && <EmptyState icon={<FileText />} title={t('admin.sf_pages_empty')} />}
      </Card>

      {page && (
        <Card>
          <CardHeader title={nameOf(page)} description={<code>/{page.path}</code>}
            actions={<Button size="sm" variant="ghost" icon={<Settings2 />} aria-expanded={settings} onClick={() => setSettings((v) => !v)}>{t('admin.sf_page_settings')}</Button>} />
          {settings && (
            <div ref={settingsRef}>
              <CardBody className="space-y-4 border-b border-border bg-surface-2/40">
                <LField label={t('admin.sf_page_title')} hint={t('admin.sf_page_title_hint')} value={page.title} onChange={(v) => ed.setPage(page.path, (x) => ({ ...x, title: v }))} disabled={ed.ro} max={120} recommend={[10, 70]} />
                <LField label={t('admin.sf_page_desc')} hint={t('admin.sf_page_desc_hint')} rows={2} value={page.description} onChange={(v) => ed.setPage(page.path, (x) => ({ ...x, description: v }))} disabled={ed.ro} max={320} recommend={[50, 170]} />
                <Switch checked={page.enabled} disabled={ed.ro} onChange={(v) => ed.setPage(page.path, (x) => ({ ...x, enabled: v }))} label={t('admin.sf_page_enabled')} description={t('admin.sf_page_enabled_hint')} />
              </CardBody>
            </div>
          )}
          <Sections key={page.path} page={page} ed={ed} />
        </Card>
      )}
      {adding && <AddPage ed={ed} onClose={() => setAdding(false)} />}
    </div>
  );
}

function Sections({ page, ed }: { page: StorefrontPage; ed: EditorApi }) {
  const { t } = useI18n();
  const { lang, def } = useEditLang();
  const toastError = useToastError();
  const del = useDeleteAction();
  const [adding, setAdding] = useState(false);
  // where the picked section goes: next to a section (by its id: the list may change while the text is fetched), or at the end
  const [picker, setPicker] = useState<{ next?: string; above?: boolean; where: string } | null>(null);
  const [shuffling, setShuffling] = useState<Set<string>>(new Set());
  const [open, setOpen] = useState<Set<string>>(new Set());
  const [drag, setDrag] = useState<number | null>(null);
  const [over, setOver] = useState<number | null>(null);
  const refs = useRef(new Map<string, HTMLLIElement>());
  const secs = page.sections;
  const full = secs.length >= MAX_SECTIONS;
  const set = (fn: (s: SFSection[]) => SFSection[], step?: boolean) => ed.setPage(page.path, (p) => ({ ...p, sections: fn(p.sections) }), step);
  const toggle = (id: string) => {
    setOpen((o) => { const n = new Set(o); if (n.has(id)) n.delete(id); else n.add(id); return n; });
    ed.select(id);
  };
  const allOpen = secs.length > 0 && secs.every((s) => open.has(s.id));
  const nameOf = (s: SFSection) => { const sum = sectionSummary(s, lang, def); return sum ? `${t(`admin.sf_sec_${s.type}`)} “${sum}”` : t(`admin.sf_sec_${s.type}`); };
  const focusRow = (id: string) => requestAnimationFrame(() => refs.current.get(id)?.querySelector<HTMLElement>('[data-sec-toggle]')?.focus());

  // a jump link (distinctness, findings, the preview) opens its section and brings it into view
  useEffect(() => {
    if (!ed.focus || !secs.some((s) => s.id === ed.focus)) return;
    setOpen((o) => new Set(o).add(ed.focus!));
    const el = refs.current.get(ed.focus);
    requestAnimationFrame(() => { el?.scrollIntoView({ block: 'center', behavior: 'smooth' }); el?.querySelector<HTMLElement>('[data-sec-toggle]')?.focus({ preventScroll: true }); });
  }, [ed.focus]); // eslint-disable-line react-hooks/exhaustive-deps

  const move = (from: number, to: number) => {
    if (to < 0 || to >= secs.length || from === to) return;
    set((s) => { const n = [...s]; const [x] = n.splice(from, 1); n.splice(to, 0, x); return n; }, true);
  };
  const freeID = (all: SFSection[], type: string) => { let n = 1; while (all.some((x) => x.id === `${type}-${n}`)) n++; return `${type}-${n}`; };
  const reveal = (id: string) => { setOpen((o) => new Set(o).add(id)); ed.select(id); requestAnimationFrame(() => refs.current.get(id)?.scrollIntoView({ block: 'nearest', behavior: 'smooth' })); };
  // a new section comes written from the copy bank (an empty one when the bank cannot answer, and for legal text)
  // one at a time: the page may not grow past the server's limit while a text is on its way
  const busy = useRef(false);
  const add = async (c: SectionChoice, to: { next?: string; above?: boolean }) => {
    if (busy.current) return;
    busy.current = true;
    setAdding(true);
    let data = blankSection(c.type);
    if (!c.legal) { try { data = (await sfApi.sampleSection(ed.sf.id, c.type)).data ?? data; } catch (e) { toastError(e); } }
    busy.current = false;
    setAdding(false);
    let id = '';
    set((s) => {
      if (s.length >= MAX_SECTIONS) return s;
      id = freeID(s, c.type);
      const i = s.findIndex((x) => x.id === to.next);
      const n = [...s];
      n.splice(i < 0 ? n.length : to.above ? i : i + 1, 0, { type: c.type, id, data });
      return n;
    }, true);
    if (id) reveal(id);
  };
  const duplicate = (i: number) => {
    let id = '';
    set((s) => { if (s.length >= MAX_SECTIONS) return s; const src = s[i]; id = freeID(s, src.type); const n = [...s]; n.splice(i + 1, 0, { ...structuredClone(src), id }); return n; }, true);
    if (id) reveal(id);
  };
  const remove = (s: SFSection) => del({
    title: t('admin.sf_sec_delete_title', { name: nameOf(s) }), description: t('admin.sf_sec_delete_desc'), success: false,
    action: () => { set((all) => all.filter((x) => x.id !== s.id), true); if (ed.selected === s.id) ed.select(null); },
  });
  // other words from the copy bank: the images, links and settings of the section stay
  const shuffle = async (s: SFSection) => {
    setShuffling((x) => new Set(x).add(s.id));
    try {
      const n = await sfApi.shuffleSection(ed.sf.id, s);
      set((all) => all.map((x) => (x.id === s.id ? { ...x, data: n.data } : x)), true);
    } catch (e) { toastError(e); } finally {
      setShuffling((x) => { const y = new Set(x); y.delete(s.id); return y; });
    }
  };
  const pick = (where: string, next?: string, above?: boolean) => setPicker({ where, next, above });
  // Alt+↑ / Alt+↓ on a section moves it; the focus goes along
  const onKey = (e: KeyboardEvent<HTMLButtonElement>, i: number, s: SFSection) => {
    if (ed.ro || !e.altKey || (e.key !== 'ArrowUp' && e.key !== 'ArrowDown')) return;
    e.preventDefault();
    move(i, e.key === 'ArrowUp' ? i - 1 : i + 1);
    focusRow(s.id);
  };

  return (
    <>
      {secs.length > 0 && (
        <div className="flex flex-wrap items-center justify-between gap-2 border-b border-border px-5 py-2">
          <span className="text-xs text-muted">{t('admin.sf_sec_count', { n: secs.length, max: MAX_SECTIONS })}{!ed.ro && <span className="hidden md:inline"> · {t('admin.sf_sec_keys')}</span>}</span>
          <Button size="sm" variant="ghost" icon={allOpen ? <ChevronsDownUp /> : <ChevronsUpDown />} onClick={() => setOpen(allOpen ? new Set() : new Set(secs.map((s) => s.id)))}>
            {t(allOpen ? 'admin.sf_sec_collapse_all' : 'admin.sf_sec_expand_all')}
          </Button>
        </div>
      )}
      {secs.length === 0 && (
        <EmptyState icon={<PenLine />} title={t('admin.sf_sections_empty')} description={t('admin.sf_sections_empty_desc')}
          action={!ed.ro ? <Button size="sm" variant="primary" icon={<Plus />} loading={adding} disabled={adding} onClick={() => pick(t('admin.sf_secp_where_end'))}>{t('admin.sf_sec_add')}</Button> : undefined} />
      )}
      <ul className="divide-y divide-border">
        {secs.map((s, i) => {
          const isOpen = open.has(s.id);
          const on = ed.selected === s.id;
          const summary = sectionSummary(s, lang, def);
          return (
            <li key={s.id} ref={(el) => { if (el) refs.current.set(s.id, el); else refs.current.delete(s.id); }}
              onDragOver={(e) => { if (drag !== null) { e.preventDefault(); setOver(i); } }}
              onDrop={(e) => { e.preventDefault(); if (drag !== null && drag !== i) move(drag, i); setDrag(null); setOver(null); }}
              className={cn('relative', on && 'bg-primary-soft/25 shadow-[inset_3px_0_0_var(--primary)]',
                over === i && drag !== null && drag !== i && (drag < i ? 'shadow-[inset_0_-2px_0_var(--primary)]' : 'shadow-[inset_0_2px_0_var(--primary)]'), drag === i && 'opacity-50')}>
              <div className="flex flex-wrap items-center gap-x-1 gap-y-1 py-2 pr-3 pl-1.5">
                {!ed.ro && (
                  <span draggable onDragStart={(e) => { setDrag(i); e.dataTransfer.effectAllowed = 'move'; e.dataTransfer.setData('text/plain', s.id); }} onDragEnd={() => { setDrag(null); setOver(null); }}
                    className="hidden cursor-grab px-1 text-muted hover:text-text active:cursor-grabbing sm:block" title={t('admin.sf_sec_drag')} aria-hidden><GripVertical className="size-4" /></span>
                )}
                <button type="button" data-sec-toggle aria-expanded={isOpen} onClick={() => toggle(s.id)} onKeyDown={(e) => onKey(e, i, s)}
                  aria-keyshortcuts={ed.ro ? undefined : 'Alt+ArrowUp Alt+ArrowDown'}
                  className="flex min-w-32 flex-1 items-center gap-2.5 rounded-md px-1.5 py-1.5 text-left hover:bg-surface-3">
                  {isOpen ? <ChevronDown className="size-4 shrink-0 text-muted" /> : <ChevronRight className="size-4 shrink-0 text-muted" />}
                  <span className={cn('grid size-7 shrink-0 place-items-center rounded-md bg-surface-3 text-text-2 [&_svg]:size-4', s.hidden && 'opacity-50', on && 'bg-primary-soft text-primary')}>{SECTION_ICON[s.type] ?? <FileText />}</span>
                  <span className={cn('min-w-0', s.hidden && 'opacity-60')}>
                    <span className="block text-sm font-medium text-text">{t(`admin.sf_sec_${s.type}`)}</span>
                    {summary && <span className="block truncate text-xs text-muted">{summary}</span>}
                  </span>
                </button>
                {(s.sample || s.copied) && <span title={t(s.sample ? 'admin.sf_rewrite_sample' : 'admin.sf_rewrite_copied')}><Badge tone="warning">{t('admin.sf_rewrite')}</Badge></span>}
                {s.hidden && <Badge>{t('admin.sf_sec_hidden')}</Badge>}
                {!ed.ro && (
                  <span className="flex items-center">
                    <Button size="icon-sm" variant="ghost" icon={<Shuffle />} loading={shuffling.has(s.id)} aria-label={t('admin.sf_sec_shuffle')} title={t('admin.sf_sec_shuffle')} onClick={() => void shuffle(s)} />
                    <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} disabled={i === 0} aria-label={t('admin.move_up')} title={`${t('admin.move_up')} (Alt+↑)`} onClick={() => move(i, i - 1)} />
                    <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} disabled={i === secs.length - 1} aria-label={t('admin.move_down')} title={`${t('admin.move_down')} (Alt+↓)`} onClick={() => move(i, i + 1)} />
                    <Button size="icon-sm" variant="ghost" icon={s.hidden ? <EyeOff /> : <Eye />} aria-pressed={!!s.hidden} aria-label={t(s.hidden ? 'admin.sf_sec_show' : 'admin.sf_sec_hide')} title={t(s.hidden ? 'admin.sf_sec_show' : 'admin.sf_sec_hide')}
                      onClick={() => set((all) => all.map((x) => (x.id === s.id ? { ...x, hidden: !x.hidden } : x)), true)} />
                    <Menu label={t('admin.actions')} items={[
                      ...(full || adding ? [] : [
                        { label: t('admin.sf_sec_add_above'), icon: <ArrowUpToLine />, onSelect: () => pick(t('admin.sf_secp_where_above', { name: nameOf(s) }), s.id, true) },
                        { label: t('admin.sf_sec_add_below'), icon: <ArrowDownToLine />, onSelect: () => pick(t('admin.sf_secp_where_below', { name: nameOf(s) }), s.id) },
                        { label: t('admin.sf_sec_duplicate'), icon: <CopyPlus />, onSelect: () => duplicate(i) },
                        'separator' as const,
                      ]),
                      { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(s) },
                    ]} />
                  </span>
                )}
              </div>
              {isOpen && (
                <div className="border-t border-border bg-surface-2/40 px-5 py-4" onFocusCapture={() => { if (!on) ed.select(s.id); }}>
                  <SectionForm key={ed.rev} sec={s} ed={ed} onData={(data) => set((all) => all.map((x) => (x.id === s.id ? { ...x, data } : x)))} />
                </div>
              )}
            </li>
          );
        })}
      </ul>
      {!ed.ro && secs.length > 0 && (
        <div className="flex flex-wrap items-center gap-3 border-t border-border px-5 py-3">
          <Button size="sm" icon={<Plus />} loading={adding} disabled={adding || full} onClick={() => pick(t('admin.sf_secp_where_end'))}>{t('admin.sf_sec_add')}</Button>
          {full && <span className="text-xs text-muted">{t('admin.sf_sec_max', { n: MAX_SECTIONS })}</span>}
        </div>
      )}
      {picker && <SectionPicker types={ed.sectionTypes} where={picker.where} onPick={(c) => void add(c, picker)} onClose={() => setPicker(null)} />}
    </>
  );
}

function AddPage({ ed, onClose }: { ed: EditorApi; onClose: () => void }) {
  const { t } = useI18n();
  const { def } = useEditLang();
  const used = new Set(ed.pages.map((p) => p.path));
  const free = KINDS.filter((k) => k === 'custom' || !used.has(k === 'home' ? '' : k));
  const [kind, setKind] = useState(free[0]);
  const [path, setPath] = useState('');
  const [title, setTitle] = useState('');
  const [ready, setReady] = useState(true);
  const custom = kind === 'custom';
  const slug = path.trim().toLowerCase();
  const pathError = !custom || !slug ? null
    : !/^[a-z0-9-]{1,40}$/.test(slug) ? t('admin.sf_page_path_bad')
      : RESERVED.includes(slug) ? t('admin.sf_page_path_reserved')
        : used.has(slug) ? t('admin.sf_page_path_used') : null;
  return (
    <FormModal title={t('admin.sf_page_add')} onClose={onClose} success={false} submitLabel={t('admin.add')} submitDisabled={custom && (!slug || !!pathError || !title.trim())}
      onSubmit={async () => {
        const p = custom ? slug : kind === 'home' ? '' : kind;
        // with its sections: the layout of the kind, written from the copy bank
        const made = ready ? await sfApi.samplePage(ed.sf.id, kind) : null;
        const own = title.trim() ? { ...(custom ? {} : made?.title), [def]: title.trim() } : null;
        ed.addPage({ id: 0, storefront_id: ed.sf.id, path: p, kind, title: own ?? made?.title ?? {}, description: made?.description ?? {}, sections: made?.sections ?? [], enabled: true,
          sort_order: ed.pages.reduce((m, x) => Math.max(m, x.sort_order), 0) + 1 });
      }}>
      <Field label={t('admin.sf_page_kind')} hint={t('admin.sf_page_kind_hint')}>
        {(id) => <Select id={id} value={kind} onChange={(e) => setKind(e.target.value)}>{free.map((k) => <option key={k} value={k}>{t(`admin.sf_kind_${k}`)}</option>)}</Select>}
      </Field>
      <Field label={t('admin.sf_page_title')} required={custom}>{(id) => <Input id={id} value={title} maxLength={70} onChange={(e) => setTitle(e.target.value)} />}</Field>
      {custom && (
        <Field label={t('admin.sf_page_path')} hint={t('admin.sf_page_path_hint')} error={pathError} required>
          {(id) => <Input id={id} value={path} maxLength={40} leading={<span className="text-sm">/</span>} autoCapitalize="none" spellCheck={false} onChange={(e) => setPath(e.target.value)} />}
        </Field>
      )}
      <Switch checked={ready} onChange={setReady} label={t('admin.sf_page_ready')} description={t(`admin.sf_page_ready_${kind}`)} />
    </FormModal>
  );
}
