import { useEffect, useRef, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { FileText, Monitor, RotateCcw, Save, Send, Smartphone } from 'lucide-react';
import { api, ApiError } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { Alert, Badge, Button, Card, CardBody, CardGrid, CardHeader, Field, Input, Modal, Segmented, Select, Textarea, useAskLeave, useConfirm, useToast } from '../ui';

// E-mail templates (internal/mailkit) – shared by the panel's CMS (the customer
// e-mails, admin/mailtemplates.go) and the vendor (its customer e-mails,
// vendor/mailtemplates.go): subject, text and button per language,
// placeholders by click, a live preview in the sender's layout, a test to
// oneself, back to the default. The API under `api` answers the same way in both.

interface Var { name: string; example: string }
interface Def { key: string; vars: Var[]; changed: string[]; group?: string; title?: string; text?: string; marketing?: boolean }
interface Content { subject: string; body: string; button: string }
interface One { content: Content; default: Content; custom: boolean; vars: Var[] }

/** The titles: the server's (vendor), else the panel's locale keys. */
function useTitles() {
  const { t } = useI18n();
  return { title: (d: Def) => d.title ?? t(`admin.mt_k_${d.key}`), text: (d: Def) => d.text ?? t(`admin.mt_k_${d.key}_text`) };
}

export function MailTemplateList({ api: base }: { api: string }) {
  const { t, lang: uiLang } = useI18n();
  const { title, text } = useTitles();
  const q = useQuery({ queryKey: ['mail-templates', base], queryFn: () => api<{ templates: Def[]; langs: string[] }>('GET', base) });
  const [open, setOpen] = useState<Def | null>(null);
  if (!q.data) return null;
  const lang = q.data.langs.includes(uiLang) ? uiLang : q.data.langs[0];
  // grouped where the server names groups (in its order)
  const groups: [string, Def[]][] = [];
  for (const d of q.data.templates) {
    const g = d.group ?? '';
    const last = groups[groups.length - 1];
    if (last && last[0] === g) last[1].push(d); else groups.push([g, [d]]);
  }
  return (
    <>
      {groups.map(([g, list]) => (
      <div key={g} className="space-y-3">
      {g && <h2 className="pt-2 text-sm font-semibold text-text-2">{g}</h2>}
      <CardGrid>
        {list.map((d) => (
          <Card key={d.key}>
            <CardHeader icon={<FileText />} title={title(d)} description={text(d)}
              actions={d.changed.length ? <Badge tone="info">{t('admin.mt_changed', { langs: d.changed.join(', ').toUpperCase() })}</Badge> : <Badge>{t('admin.mt_default')}</Badge>} />
            <Thumb base={base} def={d} lang={lang} onOpen={() => setOpen(d)} label={title(d)} />
            <CardBody className="flex items-center justify-between gap-2">
              <span className="text-xs text-muted">{d.marketing ? t('admin.mt_marketing') : ''}</span>
              <Button size="sm" onClick={() => setOpen(d)}>{t('admin.mt_edit')}</Button>
            </CardBody>
          </Card>
        ))}
      </CardGrid>
      </div>
      ))}
      {open && <Editor base={base} def={open} langs={q.data.langs} onClose={() => setOpen(null)} />}
    </>
  );
}

/** The e-mail as it goes out now, small: opens the editor. */
function Thumb({ base, def, lang, onOpen, label }: { base: string; def: Def; lang: string; onOpen: () => void; label: string }) {
  const q = useQuery({ queryKey: ['mail-template-preview', base, def.key, lang], retry: false, staleTime: 60_000,
    queryFn: () => api<{ subject: string; html: string }>('GET', `${base}/${def.key}/${lang}/preview`) });
  if (q.isError) return null; // an older server without the small preview
  return (
    <button type="button" onClick={onOpen} aria-label={label} title={q.data?.subject}
      className="relative mx-4 mb-1 block h-56 w-[calc(100%-2rem)] overflow-hidden rounded-lg border border-border bg-[#f4f4f5] text-left outline-none transition hover:border-border-strong focus-visible:border-primary">
      {q.data && <iframe title={label} sandbox="" srcDoc={q.data.html} tabIndex={-1} loading="lazy"
        className="pointer-events-none absolute left-1/2 top-0 h-[820px] w-[620px] border-0" style={{ transform: 'translateX(-50%) scale(0.55)', transformOrigin: 'top center' }} />}
    </button>
  );
}

function Editor({ base, def, langs, onClose }: { base: string; def: Def; langs: string[]; onClose: () => void }) {
  const { t, lang: uiLang, languageName } = useI18n();
  const { title, text } = useTitles();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [lang, setLang] = useState(langs.includes(uiLang) ? uiLang : langs[0]);
  const q = useQuery({ queryKey: ['mail-template', base, def.key, lang], queryFn: () => api<One>('GET', `${base}/${def.key}/${lang}`) });
  const [c, setC] = useState<Content | null>(null);
  const shown = useRef(c);
  shown.current = c;
  const [dirty, setDirty] = useState(false); // typed and not saved
  const change = (v: Content) => { setC(v); setDirty(true); };
  const ask = useAskLeave();
  /** Another language, or closing: what was typed is not given up without a question. */
  const leave = async (go: () => void) => { if (!dirty || await ask()) { setDirty(false); go(); } };
  const [focus, setFocus] = useState<'subject' | 'body' | 'button'>('body');
  const [html, setHtml] = useState('');
  const [err, setErr] = useState('');
  const [busy, setBusy] = useState(false);
  const [width, setWidth] = useState<'desktop' | 'mobile'>('desktop');
  const body = useRef<HTMLTextAreaElement>(null);
  useEffect(() => { if (q.data && !dirty) setC(q.data.content); }, [q.data, dirty]);
  // the live preview, a moment after typing
  useEffect(() => {
    if (!c) return;
    let current = true; // a slow answer does not replace a later one
    const id = setTimeout(() => {
      api<{ html: string }>('POST', `${base}/${def.key}/${lang}/preview`, c)
        .then((r) => { if (current) { setHtml(r.html); setErr(''); } }, (e) => { if (current) setErr(e instanceof ApiError ? e.message : String(e)); });
    }, 350);
    return () => { current = false; clearTimeout(id); };
  }, [c, base, def.key, lang]);
  const insert = (name: string) => {
    if (!c) return;
    const tag = `{{${name}}}`;
    if (focus === 'body' && body.current) {
      const el = body.current;
      const s = el.selectionStart ?? c.body.length, e = el.selectionEnd ?? s;
      change({ ...c, body: c.body.slice(0, s) + tag + c.body.slice(e) });
      requestAnimationFrame(() => { el.focus(); el.setSelectionRange(s + tag.length, s + tag.length); });
    } else change({ ...c, [focus]: c[focus] + tag });
  };
  const run = async (fn: () => Promise<void>) => { setBusy(true); try { await fn(); } catch (e) { setErr(e instanceof ApiError ? e.message : String(e)); } finally { setBusy(false); } };
  const save = () => run(async () => {
    await api('PUT', `${base}/${def.key}/${lang}`, c);
    qc.setQueryData<One>(['mail-template', base, def.key, lang], (x) => x && c ? { ...x, content: c, custom: true } : x);
    if (shown.current === c) setDirty(false); // typed meanwhile: not saved yet
    qc.invalidateQueries({ queryKey: ['mail-templates', base] }); qc.invalidateQueries({ queryKey: ['mail-template', base, def.key, lang] }); qc.invalidateQueries({ queryKey: ['mail-template-preview', base] });
    toast(t('admin.saved'));
  });
  const reset = () => run(async () => {
    if (!(await confirm({ title: t('admin.mt_reset'), description: t('admin.mt_reset_text'), confirmLabel: t('admin.mt_reset'), cancelLabel: t('admin.cancel') }))) return;
    await api('DELETE', `${base}/${def.key}/${lang}`);
    qc.invalidateQueries({ queryKey: ['mail-templates', base] }); qc.invalidateQueries({ queryKey: ['mail-template-preview', base] }); await q.refetch(); setDirty(false);
  });
  const test = () => run(async () => {
    const r = await api<{ ok: boolean; error?: string; to?: string }>('POST', `${base}/${def.key}/${lang}/test`, c);
    if (!r.ok) throw new Error(r.error);
    toast(t('admin.mt_test_sent', { to: r.to ?? '' }));
  });
  return (
    <Modal open onClose={() => void leave(onClose)} width={1100} title={title(def)} description={text(def)}
      footer={<>
        {q.data?.custom && <Button variant="ghost" icon={<RotateCcw />} onClick={reset} className="mr-auto">{t('admin.mt_reset')}</Button>}
        <Button icon={<Send />} loading={busy} onClick={test}>{t('admin.mt_test')}</Button>
        <Button variant="primary" icon={<Save />} loading={busy} onClick={save}>{t('admin.save')}</Button>
      </>}>
      {!c ? null : (
        <div className="grid gap-5 lg:grid-cols-[minmax(0,1fr)_minmax(0,1fr)]">
          <div className="space-y-4">
            {err && <Alert tone="danger">{err}</Alert>}
            <Field label={t('admin.mt_lang')}>{(id) => (
              <Select id={id} value={lang} onChange={(e) => { const l = e.target.value; void leave(() => { setC(null); setLang(l); }); }}>
                {langs.map((l) => <option key={l} value={l}>{languageName(l)}{def.changed.includes(l) ? ' •' : ''}</option>)}
              </Select>)}</Field>
            <Field label={t('admin.mt_subject')}>{(id) => <Input id={id} value={c.subject} onFocus={() => setFocus('subject')} onChange={(e) => change({ ...c, subject: e.target.value })} />}</Field>
            <Field label={t('admin.mt_body')} hint={t('admin.mt_body_hint')}>{(id) => (
              <Textarea id={id} rows={12} value={c.body} onFocus={(e) => { setFocus('body'); body.current = e.currentTarget; }} onChange={(e) => change({ ...c, body: e.target.value })} className="font-mono text-[13px]" />)}</Field>
            <Field label={t('admin.mt_button')} hint={t('admin.mt_button_hint')}>{(id) => <Input id={id} value={c.button} onFocus={() => setFocus('button')} onChange={(e) => change({ ...c, button: e.target.value })} />}</Field>
            <div>
              <p className="mb-1.5 text-xs font-medium text-text-2">{t('admin.mt_placeholders')}</p>
              <div className="flex flex-wrap gap-1.5">
                {(q.data?.vars ?? def.vars).map((v) => (
                  <button key={v.name} type="button" title={v.example} onClick={() => insert(v.name)}
                    className="rounded-md border border-border bg-surface-2 px-2 py-0.5 font-mono text-[12px] text-text hover:border-primary hover:text-primary">{`{{${v.name}}}`}</button>
                ))}
              </div>
              <p className="mt-2 text-xs text-muted">{t('admin.mt_sections')}</p>
            </div>
          </div>
          <div className="space-y-2">
            <div className="flex items-center justify-between">
              <p className="text-xs font-medium text-text-2">{t('admin.mt_preview')}</p>
              <Segmented value={width} onChange={(v) => setWidth(v as 'desktop' | 'mobile')} options={[{ value: 'desktop', label: <Monitor className="size-4" aria-label="Desktop" /> }, { value: 'mobile', label: <Smartphone className="size-4" aria-label="Mobile" /> }]} />
            </div>
            <div className="overflow-hidden rounded-lg border border-border bg-[#f4f4f5]">
              <iframe title={t('admin.mt_preview')} sandbox="" srcDoc={html} className="mx-auto block h-[560px] border-0 bg-white transition-all" style={{ width: width === 'mobile' ? 375 : '100%' }} />
            </div>
          </div>
        </div>
      )}
    </Modal>
  );
}
