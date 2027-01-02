import { useEffect, useState } from 'react';
import { fixed } from '../lib/format';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Lock, LockOpen, Send } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Alert, Badge, Button, Modal, Field, Segmented, Select, SearchInput, Textarea, useToast, type Tone } from '../components/ui';
import type { LookupHit, XC } from './api';
import type { AdultLock } from './adult';
import type { ReportTarget } from './VodView';

const REASONS = ['no_playback', 'buffering', 'wrong_audio', 'bad_quality', 'wrong_epg', 'wrong_content', 'missing_episode', 'other'];

export function ReportDialog({ xc, target, onClose }: { xc: XC; target: ReportTarget; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const [reason, setReason] = useState(target.kind === 'channel' ? 'no_playback' : 'bad_quality');
  const [message, setMessage] = useState('');
  const send = useMutation({ mutationFn: () => xc.report(target.kind, target.id, reason, message) });
  return (
    <Modal open onClose={onClose} title={t('ui.report_problem')} description={target.name}
      onSubmit={() => send.mutateAsync().then(() => { toast(t('admin.report_sent')); onClose(); }, () => {})}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" icon={<Send />} loading={send.isPending}>{t('admin.report_send')}</Button></>}>
      {send.isError && <Alert tone="danger">{(send.error as Error).message}</Alert>}
      <Field label={t('admin.report_reason')}>
        {(id) => <Select id={id} value={reason} onChange={(e) => setReason(e.target.value)}>{REASONS.map((r) => <option key={r} value={r}>{t(`admin.reason_${r}`)}</option>)}</Select>}
      </Field>
      <Field label={t('admin.report_message')}>{(id) => <Textarea id={id} rows={4} maxLength={1000} value={message} onChange={(e) => setMessage(e.target.value)} placeholder={t('ui.report_placeholder')} />}</Field>
    </Modal>
  );
}

/** Closes what the PIN opened again: there while they are open, in Live, the guide, movies and series. */
export function RelockButton({ adult, titles, onLock, className }: { adult: AdultLock; /** in movies and series, where the age lock counts too */ titles?: boolean; onLock: () => void; className?: string }) {
  const { t } = useI18n();
  const age = titles && adult.age;
  if (!(adult.on && !adult.locked) && !(age && !adult.ageLocked)) return null;
  return <Button variant="ghost" className={className} icon={<LockOpen />} onClick={onLock}>{t(age ? 'ui.age_relock' : 'ui.adult_relock')}</Button>;
}

/** Asks for the adult PIN; with no PIN yet the line chooses one first. */
export function PinDialog({ xc, pinSet, age, onUnlock, onClose }: { xc: XC; pinSet: boolean; /** asked for titles the age lock holds, not for adult content */ age?: boolean; onUnlock: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const [pin, setPin] = useState('');
  const [again, setAgain] = useState('');
  const [error, setError] = useState('');
  const create = !pinSet;
  const send = useMutation({
    mutationFn: async () => {
      if (create) {
        if (!/^[0-9]{4,8}$/.test(pin)) throw new Error(t('error.adult_pin_format'));
        if (pin !== again) throw new Error(t('ui.pin_mismatch'));
        await xc.adultSetPin(pin);
      }
      return xc.adultUnlock(pin);
    },
  });
  const digits = (v: string) => v.replace(/[^0-9]/g, '').slice(0, 8);
  const input = 'h-12 w-full rounded-md border border-border-strong bg-surface-2 text-center font-mono text-2xl tracking-[0.5em] text-text outline-none focus:border-primary';
  return (
    <Modal open onClose={onClose} width={380} title={t(create ? 'ui.pin_create_title' : 'ui.pin_title')} description={t(create ? 'ui.pin_create_desc' : age ? 'ui.pin_desc_age' : 'ui.pin_desc')}
      onSubmit={() => { setError(''); send.mutateAsync().then(() => { onUnlock(); onClose(); }, (e: Error) => { setError(e.message); setPin(''); setAgain(''); }); }}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" icon={<Lock />} loading={send.isPending} disabled={pin.length < 4}>{t('ui.pin_unlock')}</Button></>}>
      {error && <Alert tone="danger">{error}</Alert>}
      <Field label={t('ui.pin')}>{(id) => <input id={id} className={input} type="password" inputMode="numeric" autoComplete="off" autoFocus value={pin} onChange={(e) => setPin(digits(e.target.value))} />}</Field>
      {create && <Field label={t('ui.pin_repeat')}>{(id) => <input id={id} className={input} type="password" inputMode="numeric" autoComplete="off" value={again} onChange={(e) => setAgain(digits(e.target.value))} />}</Field>}
    </Modal>
  );
}

const statusTone: Record<string, Tone> = { pending: 'warning', approved: 'info', declined: 'danger', available: 'success' };

export function RequestDialog({ xc, onClose }: { xc: XC; onClose: () => void }) {
  const { t, lang, supported, languageName } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const [tab, setTab] = useState<'new' | 'mine'>('new');
  const [kind, setKind] = useState<'movie' | 'series'>('movie');
  const [chosen, setLanguage] = useState('');
  const has = useQuery({ queryKey: ['line-request-languages', kind], queryFn: () => xc.requestLanguages(kind), retry: false, staleTime: 10 * 60_000 }).data;
  // the player's language, or one the panel has a library in
  const language = chosen || (!has?.length || has.includes(lang) ? lang : has[0]);
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  useEffect(() => { const h = setTimeout(() => setDebounced(q.trim()), 350); return () => clearTimeout(h); }, [q]);
  const hits = useQuery({ queryKey: ['line-lookup', debounced, kind, language], queryFn: () => xc.lookup(debounced, kind, language), enabled: debounced.length > 1, retry: false });
  const mine = useQuery({ queryKey: ['line-requests', xc.acc.username], queryFn: xc.myRequests, retry: false });
  const [source, setSource] = useState<'trending' | 'new' | 'new_shows' | 'new_seasons' | 'popular'>('trending');
  const ideas = useQuery({ queryKey: ['line-suggest', kind, language, source], queryFn: () => xc.suggest(kind, language, source), enabled: debounced.length < 2, retry: false, staleTime: 10 * 60_000 });
  const [picked, setPicked] = useState<LookupHit | null>(null);
  const [note, setNote] = useState('');
  const send = useMutation({
    mutationFn: () => xc.request(kind, picked!.id, language, note),
    onSuccess: () => { toast(t('admin.request_sent', { title: picked!.title })); setPicked(null); setNote(''); setTab('mine'); qc.invalidateQueries({ queryKey: ['line-requests'] }); },
  });

  return (
    <Modal open onClose={onClose} width={560} title={t('ui.request_title')} description={t('ui.request_sub')}
      onSubmit={() => picked && send.mutate()}
      footer={<><Button onClick={onClose}>{t('admin.close')}</Button>{tab === 'new' && <Button type="submit" variant="primary" icon={<Send />} disabled={!picked} loading={send.isPending}>{t('admin.request_send')}</Button>}</>}>
      <Segmented value={tab} onChange={setTab} options={[{ value: 'new', label: t('admin.request_new') }, { value: 'mine', label: `${t('ui.my_requests')}${mine.data?.length ? ` (${mine.data.length})` : ''}` }]} />
      {tab === 'new' && (
        <>
          {send.isError && <Alert tone="danger">{(send.error as Error).message}</Alert>}
          {hits.isError && <Alert tone="danger">{(hits.error as Error).message}</Alert>}
          <div>
            <Segmented value={kind} onChange={(v) => { setKind(v); setPicked(null); if (source.startsWith('new')) setSource('trending'); }} options={[{ value: 'movie', label: t('ui.movies') }, { value: 'series', label: t('ui.series') }]} />
          </div>
          {!picked ? (
            <>
              <div className="flex gap-2">
                <SearchInput value={q} onChange={setQ} placeholder={t('admin.tmdb_search')} className="min-w-0 flex-1" />
                <Select value={language} onChange={(e) => setLanguage(e.target.value)} className="w-40!" aria-label={t('ui.language')}>
                  {supported.map((l) => <option key={l} value={l}>{languageName(l)}</option>)}
                </Select>
              </div>
              {debounced.length < 2 && (
                <>
                  <Segmented size="sm" value={source} onChange={setSource} options={[
                    { value: 'trending', label: t('admin.sg_trending') },
                    ...(kind === 'movie' ? [{ value: 'new' as const, label: t('admin.sg_new_movies') }] : [
                      { value: 'new_shows' as const, label: t('admin.sg_new_shows') },
                      { value: 'new_seasons' as const, label: t('admin.sg_new_seasons') },
                    ]),
                    { value: 'popular', label: t('admin.sg_popular') },
                  ]} />
                  {ideas.isLoading && <p className="text-sm text-muted">{t('ui.loading')}</p>}
                  <div className="grid grid-cols-3 gap-2 sm:grid-cols-4">
                    {(ideas.data ?? []).filter((h) => !h.in_library).slice(0, 24).map((h) => {
                      const asked = h.requested;
                      return (
                        <button key={h.id} type="button" disabled={asked} onClick={() => setPicked(h)} title={h.overview}
                          className="group text-left disabled:opacity-60">
                          <span className="relative block aspect-[2/3] overflow-hidden rounded-md bg-surface-3 ring-primary group-hover:ring-2">
                            {h.poster && <img src={h.poster.replace('/w500/', '/w342/')} alt="" loading="lazy" className="size-full object-cover" />}
                            {asked && <span className="absolute inset-x-1 bottom-1"><Badge>{t('admin.requested')}</Badge></span>}
                          </span>
                          <span className="mt-1 line-clamp-2 block text-xs font-medium leading-tight text-text">{h.title}</span>
                          <span className="block text-[11px] text-muted">{h.year > 0 ? h.year : ''}{h.rating ? ` · ★ ${fixed(h.rating, 1)}` : ''}</span>
                        </button>
                      );
                    })}
                  </div>
                </>
              )}
              <div className="space-y-1.5">
                {(hits.data ?? []).map((h) => {
                  const state = h.in_library ? t('ui.already_available') : h.requested ? t('admin.requested') : '';
                  return (
                    <button key={h.id} type="button" disabled={!!state} onClick={() => setPicked(h)}
                      className="flex w-full gap-3 rounded-lg border border-border p-2 text-left hover:bg-surface-2 disabled:opacity-60">
                      <span className="aspect-[2/3] w-11 shrink-0 overflow-hidden rounded bg-surface-3">{h.poster && <img src={h.poster.replace('/w500/', '/w154/')} alt="" loading="lazy" className="size-full object-cover" />}</span>
                      <span className="min-w-0 flex-1">
                        <span className="block font-medium text-text">{h.title} {h.year > 0 && <span className="text-muted">({h.year})</span>}</span>
                        <span className="line-clamp-2 text-xs text-text-2">{h.overview}</span>
                      </span>
                      {state && <Badge tone={h.in_library ? 'success' : 'neutral'}>{state}</Badge>}
                    </button>
                  );
                })}
              </div>
            </>
          ) : (
            <>
              <div className="flex gap-3 rounded-lg border border-primary/40 bg-primary-soft p-3">
                <span className="aspect-[2/3] w-14 shrink-0 overflow-hidden rounded bg-surface-3">{picked.poster && <img src={picked.poster.replace('/w500/', '/w154/')} alt="" className="size-full object-cover" />}</span>
                <div className="min-w-0 flex-1">
                  <div className="font-semibold text-text">{picked.title} ({picked.year})</div>
                  <p className="line-clamp-3 text-xs text-text-2">{picked.overview}</p>
                  <button type="button" className="mt-1 text-xs font-medium text-primary hover:underline" onClick={() => setPicked(null)}>{t('admin.choose_other')}</button>
                </div>
              </div>
              <Field label={t('admin.note_optional')}>{(id) => <Textarea id={id} rows={2} maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />}</Field>
            </>
          )}
        </>
      )}
      {tab === 'mine' && (
        <div className="space-y-2">
          {mine.isError && <Alert tone="danger">{(mine.error as Error).message}</Alert>}
          {mine.data?.length === 0 && <p className="text-sm text-muted">{t('ui.no_requests')}</p>}
          {(mine.data ?? []).map((r) => (
            <div key={r.id} className="flex items-center gap-3 rounded-lg border border-border p-2">
              <span className="aspect-[2/3] w-10 shrink-0 overflow-hidden rounded bg-surface-3">{r.poster && <img src={r.poster.replace('/w500/', '/w154/')} alt="" loading="lazy" className="size-full object-cover" />}</span>
              <div className="min-w-0 flex-1">
                <div className="truncate text-sm font-medium text-text">{r.title} {r.year && <span className="text-muted">({r.year})</span>}</div>
                {r.reply && <div className="truncate text-xs text-primary">↳ {r.reply}</div>}
              </div>
              <Badge tone={statusTone[r.status] ?? 'neutral'} dot>{t(`admin.req_${r.status}`)}</Badge>
            </div>
          ))}
        </div>
      )}
    </Modal>
  );
}
