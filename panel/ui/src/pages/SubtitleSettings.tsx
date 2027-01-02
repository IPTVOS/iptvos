import { useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowDown, ArrowUp, Captions, PlugZap, Settings2, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { dateTime } from '../lib/format';
import { useLibraries } from '../lib/queries';
import { NumberField } from './NumberField';
import { Alert, Button, Card, CardBody, CardHeader, Field, FormModal, Input, MultiSelect, PasswordInput, Select, Switch, useConfirm, useToast } from '../components/ui';

/** The connection to OpenSubtitles as the panel tells it; no secret is in it. */
export interface SubtitleService {
  configured: boolean; username: string; languages: string[]; auto: boolean; libraries: number[]; budget: number; reserve: number; machine: boolean;
  limit: number; /** -1: not known */ remaining: number; reset_at: string | null; vip: boolean; level: string; refused: boolean;
  auto_budget: number; auto_used: number; kept_by_hand: number; waiting: number; /** [code, ISO 639-2] */ all: [string, string][];
  /** nothing is asked of the service before (pause_why: rate | token) */
  paused_until: string | null; pause_why: string;
  /** the panel fetches nothing by itself before, after failures in a row (auto_pause_why: link | file | service) */
  auto_paused_until: string | null; auto_pause_why: string;
}

export const useSubtitleService = (enabled = true) =>
  useQuery({ queryKey: ['opensubtitles'], queryFn: () => api<SubtitleService>('GET', '/api/admin/integrations/opensubtitles'), enabled });

/** A subtitle language in the words of the page's language ("pt-br" → "Brazilian Portuguese"). */
export function useSubtitleLanguage() {
  const { lang } = useI18n();
  return (code: string) => {
    try {
      const name = new Intl.DisplayNames([lang], { type: 'language' }).of(code) ?? code;
      return name.charAt(0).toLocaleUpperCase(lang) + name.slice(1);
    } catch { return code; }
  };
}

/** What is left of the account's downloads, in one line. */
export function downloadsLeft(s: { limit: number; remaining: number; reset_at: string | null }, t: (k: string, v?: Record<string, string | number>) => string) {
  if (s.limit <= 0) return '';
  const left = s.remaining < 0 ? t('admin.os_left_unknown', { limit: s.limit }) : t('admin.os_left', { n: s.remaining, limit: s.limit });
  return s.reset_at && s.remaining < s.limit ? `${left} · ${t('admin.os_full_again', { when: dateTime(s.reset_at) })}` : left;
}

/** OpenSubtitles in Settings › Integrations: the operator's own API key and account, the languages, and what the panel fetches by itself. */
export function OpenSubtitlesCard({ badge, lastUse }: { /** the card's state, as its neighbours show it */ badge: (configured: boolean) => ReactNode; lastUse: ReactNode }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const q = useSubtitleService();
  const qc = useQueryClient();
  const toast = useToast();
  const name = useSubtitleLanguage();
  const [open, setOpen] = useState(false);
  const [testing, setTesting] = useState(false);
  const s = q.data;
  const done = () => { void qc.invalidateQueries({ queryKey: ['opensubtitles'] }); void qc.invalidateQueries({ queryKey: ['integrations'] }); };
  const test = () => {
    setTesting(true);
    api('POST', '/api/admin/integrations/opensubtitles/test').then(() => toast(t('admin.os_test_ok')), (e) => toast((e as Error).message, 'error')).finally(() => { setTesting(false); done(); });
  };
  return (
    <Card>
      <CardHeader icon={<Captions />} accent="green" title={t('admin.int_opensubtitles')} description={t('admin.int_opensubtitles_sub')} actions={badge(!!s?.configured)} />
      <CardBody className="space-y-3 text-[13px]">
        {s?.configured && (
          <dl className="grid grid-cols-[auto_1fr] gap-x-4 gap-y-1">
            <dt className="text-muted">{t('admin.os_account')}</dt><dd className="min-w-0 truncate">{s.username}{s.vip ? ' · VIP' : ''}</dd>
            {s.limit > 0 && <><dt className="text-muted">{t('admin.os_downloads')}</dt><dd>{downloadsLeft(s, t)}</dd></>}
            <dt className="text-muted">{t('admin.os_languages')}</dt><dd>{s.languages.length ? s.languages.map(name).join(', ') : t('admin.os_no_languages')}</dd>
            <dt className="text-muted">{t('admin.os_auto_short')}</dt>
            <dd>{s.auto ? t('admin.os_auto_state', { used: s.auto_used, budget: s.auto_budget }) : t('admin.off')}{s.waiting > 0 ? ` · ${t('admin.os_waiting', { n: s.waiting })}` : ''}</dd>
          </dl>
        )}
        {s?.refused && <p className="text-xs text-danger">{t('error.subtitles_login')}</p>}
        {s?.paused_until && s.pause_why === 'token' && <p className="text-xs text-danger">{t('admin.os_paused_token', { when: dateTime(s.paused_until) })}</p>}
        {s?.auto_paused_until && (
          <Alert tone="warning">{t('admin.os_auto_paused', { when: dateTime(s.auto_paused_until), why: t(`admin.os_pause_why_${['link', 'file'].includes(s.auto_pause_why) ? s.auto_pause_why : 'service'}`) })}</Alert>
        )}
        {s?.configured && lastUse}
        {canWrite && (
          <div className="flex justify-end gap-2">
            {s?.configured && <Button size="sm" icon={<PlugZap />} loading={testing} onClick={test}>{t('admin.os_test')}</Button>}
            <Button size="sm" disabled={!s} onClick={() => setOpen(true)}><Settings2 />{t('admin.int_configure')}</Button>
          </div>
        )}
      </CardBody>
      {open && s && <OpenSubtitlesModal s={s} onClose={() => setOpen(false)} onDone={done} />}
    </Card>
  );
}

function OpenSubtitlesModal({ s, onClose, onDone }: { s: SubtitleService; onClose: () => void; onDone: () => void }) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const toast = useToast();
  const name = useSubtitleLanguage();
  const libs = useLibraries();
  const [key, setKey] = useState('');
  const [user, setUser] = useState(s.username);
  const [pass, setPass] = useState('');
  const [langs, setLangs] = useState(s.languages);
  const [auto, setAuto] = useState(s.auto);
  const [libraries, setLibraries] = useState(s.libraries);
  const [budget, setBudget] = useState(s.budget);
  const [reserve, setReserve] = useState(s.reserve);
  const [machine, setMachine] = useState(s.machine);
  const more = s.all.map(([code]) => code).filter((c) => !langs.includes(c)).sort((a, b) => name(a).localeCompare(name(b)));
  const move = (i: number, by: number) => setLangs((l) => { const n = [...l]; [n[i], n[i + by]] = [n[i + by], n[i]]; return n; });
  const incomplete = !s.configured && (key.trim().length < 16 || !user.trim() || !pass);
  const remove = async () => {
    if (!(await confirm({ title: t('admin.os_remove'), description: t('admin.os_remove_confirm'), confirmLabel: t('admin.remove'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    try { await api('PUT', '/api/admin/integrations/opensubtitles', { remove: true, languages: langs }); toast(t('admin.saved')); onDone(); onClose(); } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <FormModal title={t('admin.int_opensubtitles')} description={t('admin.os_modal_sub')} onClose={onClose} submitDisabled={incomplete}
      extraFooter={s.configured ? <Button variant="danger-ghost" icon={<Trash2 />} onClick={() => void remove()}>{t('admin.remove')}</Button> : undefined}
      onSubmit={async () => {
        await api('PUT', '/api/admin/integrations/opensubtitles', { api_key: key.trim(), username: user.trim(), password: pass, languages: langs, auto, libraries, budget, reserve, machine });
        onDone();
      }}>
      <div className="space-y-4">
        <Field label={t('admin.os_key')} hint={s.configured ? t('admin.os_stored') : t('admin.os_key_hint')}>
          {(id) => <PasswordInput id={id} value={key} onChange={setKey} autoComplete="off" placeholder={s.configured ? '••••••' : undefined} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
        </Field>
        <div className="grid gap-4 sm:grid-cols-2">
          <Field label={t('admin.os_username')}>{(id) => <Input id={id} value={user} onChange={(e) => setUser(e.target.value)} autoComplete="off" maxLength={200} />}</Field>
          <Field label={t('admin.os_password')}>
            {(id) => <PasswordInput id={id} value={pass} onChange={setPass} autoComplete="new-password" placeholder={s.configured ? '••••••' : undefined} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
          </Field>
        </div>
        <Field label={t('admin.os_languages')} hint={t('admin.os_languages_hint')}>
          {(id) => (
            <div className="space-y-2">
              {langs.length > 0 && (
                <ol className="divide-y divide-border rounded-md border border-border">
                  {langs.map((c, i) => (
                    <li key={c} className="flex items-center gap-2 px-3 py-1.5 text-[13px]">
                      <span className="tabular w-4 text-muted">{i + 1}</span>
                      <span className="min-w-0 flex-1 truncate">{name(c)}</span>
                      <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} aria-label={t('admin.pa_up')} disabled={i === 0} onClick={() => move(i, -1)} />
                      <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} aria-label={t('admin.pa_down')} disabled={i === langs.length - 1} onClick={() => move(i, 1)} />
                      <Button size="icon-sm" variant="danger-ghost" icon={<Trash2 />} aria-label={t('admin.pa_remove')} onClick={() => setLangs(langs.filter((x) => x !== c))} />
                    </li>
                  ))}
                </ol>
              )}
              {langs.length < 8 && (
                <Select id={id} value="" onChange={(e) => { if (e.target.value) setLangs([...langs, e.target.value]); }}>
                  <option value="">{t('admin.os_add_language')}</option>
                  {more.map((c) => <option key={c} value={c}>{name(c)}</option>)}
                </Select>
              )}
            </div>
          )}
        </Field>
        <Switch checked={auto} onChange={setAuto} label={t('admin.os_auto')} description={t('admin.os_auto_hint')} />
        {auto && <>
          {langs.length === 0 && <Alert tone="warning">{t('admin.os_auto_needs_language')}</Alert>}
          <Field label={t('admin.os_libraries')} hint={t('admin.os_libraries_hint')}>
            {() => <MultiSelect options={(libs.data ?? []).map((l) => ({ id: l.id, label: l.name }))} value={libraries} onChange={setLibraries} placeholder={t('admin.os_libraries_pick')} />}
          </Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <NumberField label={t('admin.os_budget')} hint={t('admin.os_budget_hint')} value={budget} onChange={setBudget} min={0} max={1000} />
            <NumberField label={t('admin.os_reserve')} hint={t('admin.os_reserve_hint')} value={reserve} onChange={setReserve} min={0} max={1000} />
          </div>
          <Switch checked={machine} onChange={setMachine} label={t('admin.os_machine')} description={t('admin.os_machine_hint')} />
        </>}
      </div>
    </FormModal>
  );
}
