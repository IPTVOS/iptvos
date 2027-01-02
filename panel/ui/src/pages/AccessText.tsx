import { useEffect, useMemo, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Copy, MessageSquareText, Share2 } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { copyText } from '../lib/clipboard';
import { useI18n } from '../lib/i18n';
import { Alert, Button, Card, CardActions, CardBody, CardHeader, Field, Select, Skeleton, Textarea, errorMessage, useToast } from '../components/ui';
import { usePreview } from './LineRules';

// The access text: what "Copy access" on a line gives to pass on to its
// customer. The team writes one per language (Settings › Playlist), a
// reseller can write its own (My account). Plain text; the panel sends nothing.

interface AccessTexts {
  langs: string[]; texts: Record<string, string>; inherited: Record<string, string>; placeholders: string[];
  max: number; max_apps: number; own: boolean; apps?: string;
}

/** A line's access text with "Copy access" and, where the device has it, "Share". */
export function AccessTextBox({ text }: { text: string }) {
  const { t } = useI18n();
  const [copied, setCopied] = useState(false);
  const copy = async () => {
    if (await copyText(text)) { setCopied(true); setTimeout(() => setCopied(false), 1500); }
  };
  const share = () => { void navigator.share({ text }).catch(() => { /* closed without sharing */ }); };
  return (
    <section className="space-y-3 border-b border-border pb-5">
      <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{t('admin.at_title')}</h3>
      <pre className="max-h-56 overflow-auto rounded-md border border-border-strong bg-surface-2 px-3 py-2 font-mono text-[13px] break-words whitespace-pre-wrap text-text">{text}</pre>
      <div className="flex flex-wrap gap-2">
        <Button size="sm" icon={copied ? <Check /> : <Copy />} onClick={() => { void copy(); }}>{copied ? t('admin.copied_short') : t('admin.at_copy')}</Button>
        {typeof navigator.share === 'function' && <Button size="sm" icon={<Share2 />} onClick={share}>{t('admin.at_share')}</Button>}
      </div>
    </section>
  );
}

/** Settings › Playlist (the panel's text and app links) and a reseller's account page (its own text). */
export function AccessTextCard({ className }: { className?: string }) {
  const { t, lang: uiLang, languageName } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const q = useQuery({ queryKey: ['access-text'], queryFn: () => api<AccessTexts>('GET', '/api/admin/access-text') });
  const d = q.data;
  const [lang, setLang] = useState(uiLang);
  const [body, setBody] = useState('');
  const [apps, setApps] = useState('');
  const [busy, setBusy] = useState(false);
  const stored = d?.texts[lang] ?? '';
  useEffect(() => { setBody(stored); }, [stored, lang]);
  useEffect(() => { setApps(d?.apps ?? ''); }, [d?.apps]);
  const dirty = !!d && (body.trim() !== stored || (!d.own && apps.trim() !== (d.apps ?? '')));
  // the text as an invented line would get it, with the app links as typed
  const preview = usePreview<{ text: string }>(`/api/admin/access-text/${lang}/preview`,
    useMemo(() => (d && canWrite ? { body, ...(d.own ? {} : { apps }) } : null), [d, canWrite, body, apps]));

  const save = async () => {
    if (!d) return;
    setBusy(true);
    try {
      if (body.trim() !== stored) await api('PUT', `/api/admin/access-text/${lang}`, { body });
      if (!d.own && apps.trim() !== (d.apps ?? '')) await api('PUT', '/api/admin/access-text/apps', { body: apps });
      await qc.invalidateQueries({ queryKey: ['access-text'] });
      void qc.invalidateQueries({ queryKey: ['line-access'] });
      toast(t('admin.saved'));
    } catch (e) { toast(errorMessage(e), 'error'); } finally { setBusy(false); }
  };

  return (
    <Card className={className}>
      <CardHeader icon={<MessageSquareText />} accent="teal" title={t('admin.at_title')} description={t(d?.own ? 'admin.at_sub_own' : 'admin.at_sub')} />
      <CardBody className="space-y-4">
        {q.isLoading && <Skeleton className="h-40" />}
        {q.error && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
        {d && (
          <div className="grid items-start gap-x-8 gap-y-4 md:grid-cols-2">
            <div className="min-w-0 space-y-4">
              <Field label={t('admin.at_language')} hint={t('admin.at_language_hint')}>
                {(id) => (
                  <Select id={id} value={lang} onChange={(e) => setLang(e.target.value)}>
                    {d.langs.map((l) => <option key={l} value={l}>{languageName(l)}{d.texts[l] ? '' : ` (${t(d.own ? 'admin.at_inherited' : 'admin.at_builtin')})`}</option>)}
                  </Select>
                )}
              </Field>
              <Field label={t('admin.at_text')} hint={`${t('admin.at_text_hint', { list: d.placeholders.map((p) => `{${p}}`).join(' ') })} ${t('admin.at_left', { n: d.max - body.length })}`}>
                {(id) => <Textarea id={id} rows={9} maxLength={d.max} value={body} disabled={!canWrite} onChange={(e) => setBody(e.target.value)} placeholder={d.inherited[lang]} className="font-mono text-[13px]" />}
              </Field>
              {!d.own && (
                <Field label={t('admin.at_apps')} hint={t('admin.at_apps_hint')}>
                  {(id) => <Textarea id={id} rows={3} maxLength={d.max_apps} value={apps} disabled={!canWrite} onChange={(e) => setApps(e.target.value)} placeholder="https://apps.example.com/android" className="font-mono text-[13px]" />}
                </Field>
              )}
            </div>
            <div className="min-w-0 space-y-1.5">
              <div className="text-[13px] font-medium text-text-2">{t('admin.at_preview')}</div>
              <pre className="min-h-40 overflow-auto rounded-md border border-border-strong bg-surface-2 px-3 py-2 font-mono text-[13px] break-words whitespace-pre-wrap text-text">{preview.pre?.text ?? ''}</pre>
              <p className="text-[13px] text-muted">{t('admin.at_preview_hint')}</p>
              {preview.error && <Alert tone="danger">{preview.error}</Alert>}
            </div>
          </div>
        )}
      </CardBody>
      {canWrite && d && (
        <CardActions>
          {stored && <Button disabled={busy} onClick={() => setBody('')}>{t(d.own ? 'admin.at_use_inherited' : 'admin.at_use_builtin')}</Button>}
          <Button variant="primary" loading={busy} disabled={!dirty} onClick={() => { void save(); }}>{t('admin.save')}</Button>
        </CardActions>
      )}
    </Card>
  );
}
