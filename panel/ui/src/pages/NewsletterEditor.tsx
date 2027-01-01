import { Suspense, lazy, useEffect, useRef, useState, type ReactNode } from 'react';
import { Link, useNavigate, useParams, useSearchParams } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowLeft, BookmarkPlus, CalendarClock, Copy, Eye, FileText, Gift, Megaphone, Monitor, MousePointerClick, PartyPopper, Pause, PenLine, Play, RotateCcw, Save,
  Send, Smartphone, Sparkles, Trash2, Tv, Wrench,
} from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { fmtShare, dateTime, formatLocale } from '../lib/format';
import { useI18n } from '../lib/i18n';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Field, Input, Modal, Segmented, Select, StatCard, Switch, Textarea, cn, useConfirm, useLeaveGuard, useToast } from '../components/ui';
import { SendingCard, nlTone, useNewsletters, waits, type ListState, type Newsletter } from './NewsletterPage';

// A newsletter on its own page: for a new one the gallery – our starters and
// the panel's own templates –, then subject, preview line and text (editor or
// plain text) with a full-width preview; on the side the audience, what can be
// sent (limits, credits, how long it takes), tracking and the time. A sent one
// shows its report (/newsletter/:id).

const MailEditor = lazy(() => import('../components/MailEditor').then((m) => ({ default: m.MailEditor })));

const AUDIENCES = ['all', 'active', 'expired', 'trial', 'none'];
/** Our starters (locale admin.nls_<key>_*), in the gallery's order. */
const STARTERS: { key: string; icon: ReactNode; tone: string }[] = [
  { key: 'news', icon: <Megaphone />, tone: 'from-blue-600 to-violet-600' },
  { key: 'channels', icon: <Tv />, tone: 'from-sky-500 to-cyan-600' },
  { key: 'offer', icon: <Gift />, tone: 'from-emerald-500 to-teal-600' },
  { key: 'winback', icon: <RotateCcw />, tone: 'from-amber-500 to-orange-600' },
  { key: 'welcome', icon: <Sparkles />, tone: 'from-fuchsia-500 to-pink-600' },
  { key: 'app', icon: <Smartphone />, tone: 'from-indigo-500 to-blue-600' },
  { key: 'maintenance', icon: <Wrench />, tone: 'from-slate-500 to-slate-700' },
  { key: 'seasonal', icon: <PartyPopper />, tone: 'from-rose-500 to-red-600' },
];
interface OwnTemplate { id: number; name: string; subject: string; preheader: string; body: string; format: 'html' | 'text'; created_by: string; created_at: string }
interface Unsent { customer_id: number; email: string; state: 'failed' | 'refused' | 'unclear'; error: string; at: string }
interface Stats { sent: number; failed: number; refused: number; unclear: number; opened: number; clicked: number; delivered: number; bounced: number; complained: number }
interface One { newsletter: Newsletter; stats: Stats; unsent: Unsent[]; audience: number }
type Form = { subject: string; body: string; lang: string; format: 'html' | 'text'; preheader: string; audience: string; track: boolean };
const blank: Form = { subject: '', body: '', lang: '', format: 'html', preheader: '', audience: 'all', track: true };

/** /newsletter/new and /newsletter/:id – the editor for a draft or a scheduled one, the report for the rest. */
export function NewsletterEditorPage() {
  const id = Number(useParams().id) || 0;
  const q = useQuery({ queryKey: ['newsletter', id], queryFn: () => api<One>('GET', `/api/admin/newsletters/${id}`), enabled: id > 0, refetchInterval: (x) => (x.state.data?.newsletter.state === 'sending' ? 15_000 : false) });
  const list = useNewsletters();
  if (id && !q.data) return q.error ? <Alert tone="danger">{(q.error as Error).message}</Alert> : null;
  if (!list.data) return null;
  const n = q.data?.newsletter;
  if (n && n.state !== 'draft' && n.state !== 'scheduled') return <Report one={q.data!} state={list.data} />;
  return <Editor key={id} n={n ?? null} state={list.data} />;
}

function Editor({ n, state }: { n: Newsletter | null; state: ListState }) {
  const { t, languageName } = useI18n();
  const nav = useNavigate();
  const [sp] = useSearchParams();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [f, setF] = useState<Form>(n ? { subject: n.subject, body: n.body, lang: n.lang, format: n.format, preheader: n.preheader, audience: n.audience, track: n.track } : blank);
  const [id, setId] = useState(n?.id ?? 0);
  const [tab, setTab] = useState<'write' | 'preview'>('write');
  const [gallery, setGallery] = useState(!n && !sp.get('from'));
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const [saved, setSaved] = useState(true);
  const [at, setAt] = useState('');
  const [saveTpl, setSaveTpl] = useState(false);
  const count = useQuery({ queryKey: ['nl-audience', f.lang, f.audience], queryFn: () => api<{ count: number; skipped?: number }>('GET', `/api/admin/newsletters/audience?lang=${f.lang}&audience=${f.audience}`) });
  const audience = count.data?.count;
  const leave = useLeaveGuard(!saved);
  const ready = !!f.subject.trim() && !!f.body.trim();
  // a copy of an earlier newsletter (?from=<id>)
  const from = Number(sp.get('from')) || 0;
  const src = useQuery({ queryKey: ['newsletter', from], queryFn: () => api<One>('GET', `/api/admin/newsletters/${from}`), enabled: from > 0 && !n });
  useEffect(() => {
    const x = src.data?.newsletter;
    if (x) { setF({ subject: x.subject, body: x.body, lang: x.lang, format: x.format, preheader: x.preheader, audience: x.audience, track: x.track }); setSaved(false); }
  }, [src.data]);
  const change = (v: Partial<Form>) => { setF((x) => ({ ...x, ...v })); setSaved(false); };
  const run = async (fn: () => Promise<void>) => { setBusy(true); setErr(''); try { await fn(); } catch (e) { setErr(e instanceof ApiError ? e.message : String(e)); } finally { setBusy(false); } };
  const shown = useRef(f); // what the page shows now
  shown.current = f;
  const onPanel = useRef(id);
  const written = useRef<Form | null>(null); // what the panel has of it
  const save = async () => {
    const sent = shown.current, nid = onPanel.current;
    const r = await api<Newsletter>(nid ? 'PUT' : 'POST', nid ? `/api/admin/newsletters/${nid}` : '/api/admin/newsletters', sent);
    written.current = sent;
    onPanel.current = r.id;
    setId(r.id);
    if (shown.current === sent) setSaved(true); // typed meanwhile: not saved yet
    qc.setQueryData<One>(['newsletter', r.id], (x) => x && { ...x, newsletter: { ...x.newsletter, ...sent } }); // it is opened again from here
    qc.invalidateQueries({ queryKey: ['newsletters'] });
    qc.invalidateQueries({ queryKey: ['newsletter', r.id] });
    return r.id;
  };
  /** Saves until the panel has what the page shows: that is what goes out. */
  const saveAll = async () => { let nid = await save(); while (written.current !== shown.current) nid = await save(); return nid; };
  // A new one gets its own address when the action is through, not before: that opens another editor, and
  // an error of the action would be shown in the one that is gone.
  const settle = (nid: number) => { if (!n && written.current === shown.current) leave(() => nav(`/newsletter/${nid}`, { replace: true })); };
  const test = () => run(async () => {
    const nid = await save();
    const r = await api<{ ok: boolean; error?: string; to?: string }>('POST', `/api/admin/newsletters/${nid}/test`);
    if (!r.ok) throw new Error(r.error);
    toast(t('admin.nl_test_sent', { to: r.to ?? '' })); settle(nid);
  });
  const send = () => run(async () => {
    const msg = t('admin.nl_send_confirm_own', { n: audience ?? 0 });
    if (!(await confirm({ title: t('admin.nl_send_confirm_title'), description: msg, confirmLabel: t('admin.nl_send'), cancelLabel: t('admin.cancel') }))) return;
    const nid = await saveAll();
    await api('POST', `/api/admin/newsletters/${nid}/send`);
    qc.invalidateQueries({ queryKey: ['newsletters'] }); qc.invalidateQueries({ queryKey: ['newsletter', nid] });
    toast(t('admin.nlx_sending')); if (!n) leave(() => nav(`/newsletter/${nid}`, { replace: true }));
  });
  const schedule = () => run(async () => {
    const nid = await saveAll();
    await api('POST', `/api/admin/newsletters/${nid}/schedule`, { at: new Date(at).toISOString() });
    qc.invalidateQueries({ queryKey: ['newsletters'] }); qc.invalidateQueries({ queryKey: ['newsletter', nid] });
    toast(t('admin.nl_scheduled', { when: dateTime(at) })); leave(() => nav('/newsletter'));
  });
  const del = () => run(async () => {
    if (!(await confirm({ title: t('admin.nl_delete'), description: f.subject, confirmLabel: t('admin.nl_delete'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    await api('DELETE', `/api/admin/newsletters/${id}`); qc.invalidateQueries({ queryKey: ['newsletters'] }); leave(() => nav('/newsletter'));
  });
  const placeholders = ['name', 'email', 'panel_name', 'shop_url', 'account_url'].map((k) => ({ key: k, label: t(`admin.nlph_${k}`) }));
  const pick = (v: Partial<Form>) => { change(v); setGallery(false); setTab('write'); };
  return (
    <div className="space-y-5">
      {/* the bar: back, the subject, the state, the actions */}
      <div className="flex flex-wrap items-center gap-3">
        <Link to="/newsletter" className="inline-flex items-center gap-1 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('admin.nl_title')}</Link>
        <span className="text-text-2">/</span>
        <h1 className="min-w-0 flex-1 truncate text-lg font-semibold text-text">{f.subject || t('admin.nl_new')}</h1>
        {n?.state === 'scheduled' ? <Badge tone="info">{t('admin.nl_state_scheduled')}</Badge> : <Badge tone="neutral">{t('admin.nl_state_draft')}</Badge>}
        <span className="text-xs text-text-2">{saved ? (id ? t('admin.nlx_saved') : '') : t('admin.nlx_unsaved')}</span>
      </div>
      {err && <Alert tone="danger">{err}</Alert>}
      {n?.state === 'scheduled' && <Alert tone="info">{t('admin.nl_scheduled_edit')}</Alert>}
      {gallery ? <Gallery onPick={pick} onBlank={() => pick({ subject: '', preheader: '', body: '<p>{{name|there}},</p><p></p>', format: 'html' })} /> : (
        <div className="grid gap-5 xl:grid-cols-[minmax(0,1fr)_360px]">
          {/* writing and the preview */}
          <div className="min-w-0 space-y-4">
            <div className="flex flex-wrap items-center gap-2">
              <Segmented value={tab} onChange={(v) => setTab(v as 'write' | 'preview')} options={[{ value: 'write', label: <span className="inline-flex items-center gap-1.5"><PenLine className="size-4" />{t('admin.nlx_write')}</span> }, { value: 'preview', label: <span className="inline-flex items-center gap-1.5"><Eye className="size-4" />{t('admin.mt_preview')}</span> }]} />
              <span className="flex-1" />
              {!id && <Button size="sm" variant="ghost" icon={<Sparkles />} onClick={() => setGallery(true)}>{t('admin.nlx_templates')}</Button>}
              <Button size="sm" variant="ghost" icon={<BookmarkPlus />} disabled={!ready} onClick={() => setSaveTpl(true)}>{t('admin.nlx_save_tpl')}</Button>
            </div>
            {tab === 'write' ? (
              <Card><CardBody className="space-y-4">
                <Field label={t('admin.nl_subject')} required>{(fid) => <Input id={fid} value={f.subject} maxLength={200} onChange={(e) => change({ subject: e.target.value })} className="text-base" />}</Field>
                <Field label={t('admin.nl_preheader')} hint={t('admin.nl_preheader_hint')}>{(fid) => <Input id={fid} value={f.preheader} maxLength={200} onChange={(e) => change({ preheader: e.target.value })} />}</Field>
                <Segmented value={f.format} onChange={(v) => change({ format: v as 'html' | 'text' })} options={[{ value: 'html', label: t('admin.nl_format_html') }, { value: 'text', label: t('admin.nl_format_text') }]} />
                {f.format === 'html'
                  ? <Suspense fallback={<div className="h-[480px] rounded-xl border border-border" />}><MailEditor value={f.body} onChange={(b) => change({ body: b })} placeholders={placeholders} placeholder={t('admin.nl_body')} /></Suspense>
                  : <Field label={t('admin.nl_body')} hint={t('admin.nl_body_hint')}>{(fid) => <Textarea id={fid} rows={18} value={f.body} maxLength={20000} onChange={(e) => change({ body: e.target.value })} />}</Field>}
              </CardBody></Card>
            ) : <Preview f={f} />}
          </div>
          {/* the side: audience, limits, tracking, time, the actions */}
          <aside className="space-y-4 xl:sticky xl:top-4 xl:self-start">
            <Card>
              <CardHeader title={t('admin.nl_audience_label')} />
              <CardBody className="space-y-3">
                <Select value={f.audience} onChange={(e) => change({ audience: e.target.value })} aria-label={t('admin.nl_audience_label')}>
                  {AUDIENCES.map((a) => <option key={a} value={a}>{t(`admin.nl_aud_${a}`)}</option>)}
                </Select>
                <Select value={f.lang} onChange={(e) => change({ lang: e.target.value })} aria-label={t('admin.nl_lang')}>
                  <option value="">{t('admin.nl_lang_all')}</option>
                  {state.langs.map((l) => <option key={l} value={l}>{languageName(l)}</option>)}
                </Select>
                {count.isLoadingError ? (
                  <Alert tone="danger" action={<Button size="sm" loading={count.isFetching} onClick={() => void count.refetch()}>{t('ui.retry')}</Button>}>{t('admin.nlx_count_failed')}</Alert>
                ) : <p className="text-2xl font-semibold tabular-nums text-text" aria-busy={audience === undefined}>{audience === undefined ? '…' : audience.toLocaleString(formatLocale())}<span className="ml-1.5 text-sm font-normal text-text-2">{t('admin.nlx_recipients')}</span></p>}
                {!!count.data?.skipped && <p className="-mt-2 text-xs text-text-2">{t('admin.nlx_skipped', { n: count.data.skipped.toLocaleString(formatLocale()) })}</p>}
                <Switch checked={f.track} onChange={(v) => change({ track: v })} label={t('admin.nl_track')} description={t('admin.nl_track_hint')} />
              </CardBody>
            </Card>
            <SendingCard state={state} audience={audience} />
            <Card><CardBody className="space-y-3">
              <Button variant="primary" className="w-full justify-center" icon={<Megaphone />} loading={busy} disabled={!ready || !audience} onClick={send}>{t('admin.nl_send')}</Button>
              <div className="flex gap-2">
                <Input type="datetime-local" value={at} onChange={(e) => setAt(e.target.value)} aria-label={t('admin.nl_schedule_at')} className="min-w-0 flex-1" />
                <Button icon={<CalendarClock />} disabled={!ready || !audience || !at} loading={busy} onClick={schedule}>{t('admin.nl_schedule')}</Button>
              </div>
              <div className="grid grid-cols-2 gap-2">
                <Button icon={<Save />} loading={busy} disabled={!ready} onClick={() => run(async () => { const nid = await save(); toast(t('admin.saved')); settle(nid); })}>{t('admin.nl_save')}</Button>
                <Button icon={<Send />} loading={busy} disabled={!ready} onClick={test}>{t('admin.nlx_test_short')}</Button>
              </div>
              {id > 0 && <Button variant="ghost" className="w-full justify-center text-danger" icon={<Trash2 />} onClick={del}>{t('admin.nl_delete')}</Button>}
            </CardBody></Card>
          </aside>
        </div>
      )}
      {saveTpl && <SaveTemplate f={f} onClose={() => setSaveTpl(false)} />}
    </div>
  );
}

/** The e-mail as the customers get it, wide or as on a phone. */
function Preview({ f }: { f: Form }) {
  const { t } = useI18n();
  const [width, setWidth] = useState<'desktop' | 'mobile'>('desktop');
  const [html, setHtml] = useState('');
  const [subject, setSubject] = useState('');
  useEffect(() => {
    if (!f.subject.trim() || !f.body.trim()) return;
    let current = true; // a slow answer does not replace a later one
    const tm = setTimeout(() => { api<{ html: string; subject: string }>('POST', '/api/admin/newsletters/preview', f).then((r) => { if (!current) return; setHtml(r.html); setSubject(r.subject); }, () => {}); }, 200);
    return () => { current = false; clearTimeout(tm); };
  }, [f]);
  return (
    <Card className="overflow-hidden">
      <div className="flex flex-wrap items-center gap-3 border-b border-border px-4 py-3">
        <div className="min-w-0 flex-1"><p className="truncate text-sm font-semibold text-text">{subject || f.subject}</p><p className="truncate text-xs text-text-2">{f.preheader}</p></div>
        <Segmented value={width} onChange={(v) => setWidth(v as 'desktop' | 'mobile')} options={[{ value: 'desktop', label: <Monitor className="size-4" aria-label="Desktop" /> }, { value: 'mobile', label: <Smartphone className="size-4" aria-label="Mobile" /> }]} />
      </div>
      <div className="bg-[#eef0f3] p-4">
        {html ? <iframe title={t('admin.mt_preview')} sandbox="" srcDoc={html} className="mx-auto block h-[760px] rounded-lg border-0 bg-white shadow-sm transition-all" style={{ width: width === 'mobile' ? 390 : '100%' }} />
          : <p className="p-10 text-center text-sm text-text-2">{t('admin.nl_preview_empty')}</p>}
      </div>
    </Card>
  );
}

/** Where a new newsletter starts: our starters and the panel's own templates. */
function Gallery({ onPick, onBlank }: { onPick: (v: Partial<Form>) => void; onBlank: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const confirm = useConfirm();
  const own = useQuery({ queryKey: ['nl-templates'], queryFn: () => api<OwnTemplate[]>('GET', '/api/admin/newsletter-templates') });
  const remove = async (x: OwnTemplate) => {
    if (!(await confirm({ title: t('admin.nlx_tpl_delete'), description: x.name, confirmLabel: t('admin.nlx_tpl_delete'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    await api('DELETE', `/api/admin/newsletter-templates/${x.id}`); qc.invalidateQueries({ queryKey: ['nl-templates'] });
  };
  const card = 'group flex flex-col overflow-hidden rounded-xl border border-border bg-surface text-left transition hover:border-primary/50 hover:shadow-md';
  return (
    <div className="space-y-5">
      <div><h2 className="text-base font-semibold text-text">{t('admin.nlx_gallery')}</h2><p className="text-sm text-text-2">{t('admin.nlx_gallery_text')}</p></div>
      {(own.data?.length ?? 0) > 0 && (
        <section>
          <p className="mb-2 text-xs font-semibold tracking-wide text-text-2 uppercase">{t('admin.nlx_own_tpls')}</p>
          <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">{own.data!.map((x) => (
            <div key={x.id} className={card}>
              <button type="button" onClick={() => onPick({ subject: x.subject, preheader: x.preheader, body: x.body, format: x.format })} className="flex flex-1 flex-col p-4 text-left">
                <span className="grid size-9 place-items-center rounded-lg bg-primary-soft text-primary [&_svg]:size-4"><FileText /></span>
                <span className="mt-3 font-medium text-text">{x.name}</span>
                <span className="mt-0.5 line-clamp-2 text-xs text-text-2">{x.subject || '–'}</span>
              </button>
              <div className="flex items-center justify-between border-t border-border px-4 py-2 text-xs text-text-2">
                <span className="truncate">{x.created_by}</span>
                <button type="button" onClick={() => remove(x)} className="rounded p-1 hover:text-danger" aria-label={t('admin.nlx_tpl_delete')}><Trash2 className="size-3.5" /></button>
              </div>
            </div>
          ))}</div>
        </section>
      )}
      <section>
        <p className="mb-2 text-xs font-semibold tracking-wide text-text-2 uppercase">{t('admin.nlx_starters')}</p>
        <div className="grid gap-3 sm:grid-cols-2 lg:grid-cols-4">
          {STARTERS.map((s) => (
            <button key={s.key} type="button" className={card} onClick={() => onPick({ subject: t(`admin.nls_${s.key}_subject`), preheader: t(`admin.nls_${s.key}_preheader`), body: t(`admin.nls_${s.key}_body`), format: 'html' })}>
              <span className={cn('flex h-24 items-center justify-center bg-gradient-to-br text-white [&_svg]:size-8', s.tone)}>{s.icon}</span>
              <span className="p-4"><span className="block font-medium text-text">{t(`admin.nls_${s.key}_name`)}</span>
                <span className="mt-0.5 line-clamp-2 block text-xs text-text-2">{t(`admin.nls_${s.key}_preheader`)}</span></span>
            </button>
          ))}
          <button type="button" className={cn(card, 'items-center justify-center border-dashed p-6 text-center')} onClick={onBlank}>
            <span className="grid size-10 place-items-center rounded-full bg-surface-3 text-text-2 [&_svg]:size-5"><PenLine /></span>
            <span className="mt-3 font-medium text-text">{t('admin.nls_blank_name')}</span>
            <span className="mt-0.5 text-xs text-text-2">{t('admin.nlx_blank_text')}</span>
          </button>
        </div>
      </section>
    </div>
  );
}

function SaveTemplate({ f, onClose }: { f: Form; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState(f.subject.slice(0, 80));
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState('');
  const save = async () => {
    setBusy(true); setErr('');
    try { await api('POST', '/api/admin/newsletter-templates', { name, subject: f.subject, preheader: f.preheader, body: f.body, format: f.format }); qc.invalidateQueries({ queryKey: ['nl-templates'] }); toast(t('admin.nlx_tpl_saved')); onClose(); }
    catch (e) { setErr(e instanceof ApiError ? e.message : String(e)); } finally { setBusy(false); }
  };
  return (
    <Modal open onClose={onClose} width={480} title={t('admin.nlx_save_tpl')} description={t('admin.nlx_save_tpl_text')}
      footer={<><Button variant="ghost" onClick={onClose}>{t('admin.cancel')}</Button><Button variant="primary" loading={busy} disabled={!name.trim()} onClick={save}>{t('admin.save')}</Button></>}>
      {err && <Alert tone="danger">{err}</Alert>}
      <Field label={t('admin.nlx_tpl_name')} required>{(id) => <Input id={id} value={name} maxLength={80} onChange={(e) => setName(e.target.value)} autoFocus />}</Field>
    </Modal>
  );
}


/** A newsletter that went (or goes) out: the numbers, the content, pause / resume, a copy. */
function Report({ one, state }: { one: One; state: ListState }) {
  const { t, lang } = useI18n();
  const nav = useNavigate();
  const qc = useQueryClient();
  const [busy, setBusy] = useState(false);
  const { newsletter: n, stats: s } = one;
  const act = async (what: 'pause' | 'send') => { setBusy(true); try { await api('POST', `/api/admin/newsletters/${n.id}/${what}`); qc.invalidateQueries({ queryKey: ['newsletters'] }); qc.invalidateQueries({ queryKey: ['newsletter', n.id] }); } finally { setBusy(false); } };
  const base = s.sent;
  const total = Math.max(one.audience, s.sent + s.failed);
  return (
    <div className="space-y-5">
      <div className="flex flex-wrap items-center gap-3">
        <Link to="/newsletter" className="inline-flex items-center gap-1 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('admin.nl_title')}</Link>
        <span className="text-text-2">/</span>
        <h1 className="min-w-0 flex-1 truncate text-lg font-semibold text-text">{n.subject}</h1>
        <Badge tone={nlTone[n.state]} dot={n.state === 'sending'}>{t(`admin.nl_state_${n.state}`)}</Badge>
        {n.state === 'sending' && <Button size="sm" icon={<Pause />} loading={busy} onClick={() => act('pause')}>{t('admin.nl_pause')}</Button>}
        {n.state === 'paused' && <Button size="sm" variant="primary" icon={<Play />} loading={busy} onClick={() => act('send')}>{t('admin.nl_resume')}</Button>}
        <Button size="sm" icon={<Copy />} onClick={() => nav(`/newsletter/new?from=${n.id}`)}>{t('admin.nlx_copy')}</Button>
      </div>
      {waits(n) && <Alert tone="info">{t('admin.nl_waiting', { when: new Date(n.next_try_at!).toLocaleString(lang) })}</Alert>}
      {n.state === 'paused' && n.pause_reason && <Alert tone="warning">{n.pause_reason}</Alert>}
      <p className="text-sm text-text-2">{t(`admin.nl_aud_${n.audience}`)}{n.lang ? ` · ${n.lang.toUpperCase()}` : ''}{n.started_at ? ` · ${new Date(n.started_at).toLocaleString(lang)}` : ''}{n.finished_at ? ` → ${new Date(n.finished_at).toLocaleString(lang)}` : ''}</p>
      <div className="grid grid-cols-2 gap-5 lg:grid-cols-4">
        <StatCard label={t('admin.nls_sent')} value={`${s.sent.toLocaleString(lang)} / ${total.toLocaleString(lang)}`} icon={<Send />} />
        <StatCard label={t('admin.nls_failed')} value={s.failed.toLocaleString(lang)} icon={<Megaphone />} />
        <StatCard label={t('admin.nls_opened')} value={n.track ? `${s.opened.toLocaleString(lang)} · ${fmtShare(s.opened, base)}` : '–'} icon={<Eye />} />
        <StatCard label={t('admin.nls_clicked')} value={n.track ? `${s.clicked.toLocaleString(lang)} · ${fmtShare(s.clicked, base)}` : '–'} icon={<MousePointerClick />} />
      </div>
      <div className="grid gap-5 xl:grid-cols-[minmax(0,1fr)_360px]">
        <div className="min-w-0 space-y-5">
          <Preview f={{ subject: n.subject, body: n.body, lang: n.lang, format: n.format, preheader: n.preheader, audience: n.audience, track: n.track }} />
          {one.unsent.length > 0 && (
            <Card><CardHeader icon={<Megaphone />} title={t('admin.nls_unsent_title')} description={t('admin.nls_unsent_text')} />
              <CardBody><ul className="divide-y divide-border text-sm">{one.unsent.map((u) => (
                <li key={u.customer_id} className="flex flex-wrap items-start gap-x-3 gap-y-1 py-2">
                  <div className="min-w-0 flex-1">
                    <p className="break-all text-text">{u.email}</p>
                    <p className="break-words text-xs text-text-2">{u.state === 'unclear' ? t('admin.nls_unclear_hint') : u.error}</p>
                  </div>
                  <Badge tone={u.state === 'unclear' ? 'warning' : 'danger'}>{t(u.state === 'failed' ? 'admin.nls_unsent_failed' : `admin.nls_${u.state}`)}</Badge>
                </li>
              ))}</ul></CardBody>
            </Card>
          )}
        </div>
        <aside className="space-y-4">
          <Card><CardBody>
            <dl className="grid grid-cols-2 gap-x-4 gap-y-3 text-sm">
              <div><dt className="text-xs text-text-2">{t('admin.nls_refused')}</dt><dd className="tabular-nums text-text">{s.refused}</dd></div>
              <div><dt className="text-xs text-text-2">{t('admin.nls_unclear')}</dt><dd className="tabular-nums text-text">{s.unclear}</dd></div>
              <div><dt className="text-xs text-text-2">{t('admin.nls_unsubscribed')}</dt><dd className="tabular-nums text-text">{n.unsubscribed}</dd></div>
            </dl>
            <p className="mt-4 text-xs text-text-2">{t('admin.nls_note_own')}</p>
          </CardBody></Card>
          {(n.state === 'sending' || n.state === 'paused') && <SendingCard state={state} />}
        </aside>
      </div>
    </div>
  );
}

