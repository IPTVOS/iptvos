import { useEffect, useState } from 'react';
import { Check, Inbox, Plus, Settings2, Trash2, X } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtRelative } from '../../lib/format';
import { saveChanges, withEdits } from '../../lib/edits';
import { useLibraries, useLookup, useRequestAction, useRequests, useSaveSettings, useSettings } from '../../lib/queries';
import type { LookupHit, MediaRequest, SettingsValues } from '../../lib/types';
import { Alert, Badge, Button, Card, Modal, EmptyState, Field, NumberInput, PageHeader, SearchInput, Segmented, Skeleton, Switch, Textarea, useDeleteAction, useToast, type Tone } from '../../components/ui';
import { Poster } from '../vod/VODPage';

const reqTone: Record<MediaRequest['status'], Tone> = { pending: 'warning', approved: 'info', declined: 'danger', available: 'success' };

function NewRequestDrawer({ onClose }: { onClose: () => void }) {
  const { t, lang } = useI18n();
  const act = useRequestAction();
  const toast = useToast();
  const libs = useLibraries();
  // the languages of the libraries; a request is searched in one of them
  const languages = [...new Set((libs.data ?? []).map((l) => l.language.slice(0, 2)))];
  if (languages.length === 0) languages.push(lang.slice(0, 2));
  const names = new Intl.DisplayNames([lang], { type: 'language' });
  const [kind, setKind] = useState<'movie' | 'series'>('movie');
  const [chosenLang, setLanguage] = useState('');
  const language = languages.includes(chosenLang) ? chosenLang : languages[0];
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  useEffect(() => { const h = setTimeout(() => setDebounced(q), 300); return () => clearTimeout(h); }, [q]);
  const hits = useLookup(debounced, kind, language);
  const [picked, setPicked] = useState<LookupHit | null>(null);
  const [note, setNote] = useState('');
  const submit = async () => {
    if (!picked) return;
    try {
      await act.mutateAsync({ action: 'create', body: { kind, tmdb_id: picked.id, language, note } });
      toast(t('admin.request_sent', { title: picked.title }));
      onClose();
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={submit} width={600} title={t('admin.request_new')} description={t('admin.request_new_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={act.isPending} disabled={!picked}>{t('admin.request_send')}</Button></>}>
      <div className="flex flex-wrap gap-2">
        <Segmented value={kind} onChange={(v) => { setKind(v); setPicked(null); }} options={[{ value: 'movie', label: t('admin.movies') }, { value: 'series', label: t('admin.series') }]} />
        <Segmented value={language} onChange={(v) => { setLanguage(v); setPicked(null); }} options={languages.map((l) => ({ value: l, label: names.of(l) ?? l.toUpperCase() }))} />
      </div>
      {!picked ? (
        <>
          <SearchInput value={q} onChange={setQ} placeholder={t('admin.tmdb_search')} className="w-full" />
          {hits.isError && <Alert tone="danger">{(hits.error as Error).message}</Alert>}
          {hits.data?.length === 0 && <EmptyState title={t('admin.no_results')} />}
          <div className="space-y-1.5">
            {(hits.data ?? []).map((h) => {
              const blocked = h.in_library || h.requested;
              return (
                <button key={h.id} type="button" disabled={blocked} onClick={() => setPicked(h)}
                  className="flex w-full gap-3 rounded-lg border border-border p-2 text-left hover:bg-surface-2 disabled:opacity-60">
                  <Poster item={{ poster: h.poster, title: h.title }} className="w-12 shrink-0" />
                  <div className="min-w-0 flex-1">
                    <div className="font-medium">{h.title} {h.year > 0 && <span className="text-muted">({h.year})</span>}</div>
                    <p className="line-clamp-2 text-xs text-text-2">{h.overview}</p>
                  </div>
                  <div className="shrink-0">
                    {h.in_library ? <Badge tone="success">{t('admin.in_library')}</Badge> : h.requested ? <Badge>{t('admin.requested')}</Badge> : null}
                  </div>
                </button>
              );
            })}
          </div>
        </>
      ) : (
        <>
          <div className="flex gap-3 rounded-lg border border-primary/40 bg-primary-soft p-3">
            <Poster item={{ poster: picked.poster, title: picked.title }} className="w-16 shrink-0" />
            <div className="min-w-0 flex-1">
              <div className="font-semibold">{picked.title} ({picked.year})</div>
              <p className="line-clamp-3 text-xs text-text-2">{picked.overview}</p>
              <button type="button" className="mt-1 text-xs font-medium text-primary hover:underline" onClick={() => setPicked(null)}>{t('admin.choose_other')}</button>
            </div>
          </div>
          <Field label={t('admin.note_optional')}>{(id) => <Textarea id={id} rows={2} maxLength={500} value={note} onChange={(e) => setNote(e.target.value)} />}</Field>
        </>
      )}
    </Modal>
  );
}

function DecideDrawer({ req, mode, onClose }: { req: MediaRequest; mode: 'approve' | 'decline'; onClose: () => void }) {
  const { t } = useI18n();
  const act = useRequestAction();
  const toast = useToast();
  const [reply, setReply] = useState('');
  const submit = async () => {
    try {
      if (mode === 'approve') await act.mutateAsync({ action: 'approve', id: req.id });
      else await act.mutateAsync({ action: 'decline', id: req.id, reply });
      toast(mode === 'approve' ? t('admin.request_approved') : t('admin.request_declined'));
      onClose();
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Modal open onClose={onClose} onSubmit={submit} title={`${req.title}${req.year ? ` (${req.year})` : ''}`} description={`${t('admin.requested_by')} ${req.requester_name}`}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant={mode === 'approve' ? 'primary' : 'danger'} loading={act.isPending}>{mode === 'approve' ? t('admin.approve') : t('admin.decline')}</Button></>}>
      {req.note && <blockquote className="rounded-md border-l-2 border-border-strong bg-surface-2 px-3 py-2 text-[13px] text-text-2">{req.note}</blockquote>}
      {mode === 'decline' && (
        <Field label={t('admin.reply_optional')} hint={t('admin.reply_hint')}>{(id) => <Textarea id={id} rows={3} maxLength={500} value={reply} onChange={(e) => setReply(e.target.value)} />}</Field>
      )}
    </Modal>
  );
}

/** Whether resellers and lines may request titles, and how many a day (Settings on the Requests page). */
function RequestSettings({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const settings = useSettings();
  const save = useSaveSettings();
  const toast = useToast();
  const values = settings.data?.values;
  const [edits, setEdits] = useState<Partial<SettingsValues>>({}); // only what was changed here (lib/edits.ts)
  const v = values && withEdits(values, edits);
  const submit = () => values && saveChanges(values, edits, save.mutateAsync)
    .then(() => { toast(t('admin.saved')); onClose(); }, (e) => toast((e as Error).message, 'error'));
  return (
    <Modal open onClose={onClose} onSubmit={(e) => { e.preventDefault(); void submit(); }} title={t('admin.nav_settings')} description={t('admin.requests_settings_sub')}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button><Button type="submit" variant="primary" loading={save.isPending} disabled={!values}>{t('admin.save')}</Button></>}>
      {settings.isError && <Alert tone="danger">{(settings.error as Error).message}</Alert>}
      {!values && !settings.isError ? <Skeleton className="h-28" /> : <>
        <Switch checked={!!v?.requests_enabled} onChange={(x) => setEdits((e) => ({ ...e, requests_enabled: x }))} label={t('admin.requests_enabled')} description={t('admin.requests_enabled_desc')} />
        <Field label={t('admin.requests_per_day')} hint={t('admin.zero_unlimited')}>
          {(id) => <NumberInput id={id} min={0} max={100} value={v?.requests_per_day ?? 10} onChange={(x) => setEdits((e) => ({ ...e, requests_per_day: x }))} />}
        </Field>
      </>}
    </Modal>
  );
}

export function RequestsPage() {
  const { t, lang } = useI18n();
  const { isReseller, isOwner, admin, can } = useAuth();
  const canDecide = isOwner || admin?.role === 'admin'; // only the owner and admins approve or decline
  const canSettings = canDecide && can('settings', 'write'); // the settings API needs the settings area
  const [status, setStatus] = useState(isReseller ? '' : 'pending');
  const list = useRequests(status);
  const act = useRequestAction();
  const deleteWith = useDeleteAction();
  const remove = (r: MediaRequest) => deleteWith({ title: t('admin.request_delete_title', { title: r.title }), description: t('admin.request_delete_desc'), action: () => act.mutateAsync({ action: 'delete', id: r.id }) });
  const [creating, setCreating] = useState(false);
  const [settingsOpen, setSettingsOpen] = useState(false);
  const [decide, setDecide] = useState<{ req: MediaRequest; mode: 'approve' | 'decline' } | null>(null);
  return (
    <>
      <PageHeader title={t('admin.nav_requests')} description={isReseller ? t('admin.requests_sub_reseller') : t('admin.requests_sub')}
        actions={<>{canSettings && !isReseller && <Button icon={<Settings2 />} onClick={() => setSettingsOpen(true)}>{t('admin.nav_settings')}</Button>}
          <Button variant="primary" icon={<Plus />} onClick={() => setCreating(true)}>{t('admin.request_new')}</Button></>} />
      <Card>
        <div className="flex items-center gap-2 border-b border-border p-3">
          <Segmented value={status} onChange={setStatus} size="sm" options={[
            { value: 'pending', label: t('admin.req_pending') }, { value: 'approved', label: t('admin.req_approved') },
            { value: 'available', label: t('admin.req_available') }, { value: 'declined', label: t('admin.req_declined') }, { value: '', label: t('admin.filter_all') },
          ]} />
        </div>
        {list.isLoading && <div className="space-y-2 p-4">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-12" />)}</div>}
        {list.isError && <div className="p-4"><Alert tone="danger">{(list.error as Error).message}</Alert></div>}
        {list.data?.length === 0 && (status
          ? <EmptyState icon={<Inbox />} title={t('admin.no_results')} action={<Button onClick={() => setStatus('')}>{t('admin.filter_reset')}</Button>} />
          : <EmptyState icon={<Inbox />} title={t('admin.requests_empty')} />)}
        <div className="divide-y divide-border">
          {(list.data ?? []).map((r) => (
            <div key={r.id} className="flex items-center gap-3 px-4 py-2.5">
              <Poster item={r} className="w-10 shrink-0" />
              <div className="min-w-0 flex-1">
                <div className="flex items-center gap-2">
                  <span className="truncate font-medium">{r.title}</span>{r.year && <span className="text-xs text-muted">{r.year}</span>}
                  <Badge tone="neutral">{r.kind === 'movie' ? t('admin.movie') : t('admin.series_one')} · {r.language.slice(0, 2).toUpperCase()}</Badge>
                  {r.votes > 1 && <Badge tone="info">+{r.votes - 1}</Badge>}
                </div>
                <div className="truncate text-xs text-muted">
                  {r.requester_kind === 'line' ? t('admin.line') : t('admin.reseller')} <span className="font-medium text-text-2">{r.requester_name}</span> · {fmtRelative(r.created_at, lang)}
                  {r.decided_by && ` · ${r.decided_by}`}
                </div>
                {r.note && <div className="truncate text-xs text-text-2">“{r.note}”</div>}
                {r.reply && <div className="truncate text-xs text-primary">↳ {r.reply}</div>}
              </div>
              <Badge tone={reqTone[r.status]} dot>{t(`admin.req_${r.status}`)}</Badge>
              {canDecide && r.status === 'pending' && (
                <div className="flex gap-1">
                  <Button size="sm" variant="primary" icon={<Check />} onClick={() => setDecide({ req: r, mode: 'approve' })}>{t('admin.approve')}</Button>
                  <Button size="sm" variant="ghost" icon={<X />} aria-label={t('admin.decline')} onClick={() => setDecide({ req: r, mode: 'decline' })} />
                </div>
              )}
              {(isReseller ? r.status === 'pending' : canDecide && r.status !== 'pending') && (
                <Button size="sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')} onClick={() => remove(r)} />
              )}
            </div>
          ))}
        </div>
      </Card>
      {creating && <NewRequestDrawer onClose={() => setCreating(false)} />}
      {settingsOpen && <RequestSettings onClose={() => setSettingsOpen(false)} />}
      {decide && <DecideDrawer {...decide} onClose={() => setDecide(null)} />}
    </>
  );
}
