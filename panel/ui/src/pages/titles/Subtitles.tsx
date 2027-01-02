import { useState } from 'react';
import { Link } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Captions, Download, Replace, Search, Trash2, Upload } from 'lucide-react';
import { api } from '../../lib/api';
import { useAuth } from '../../lib/auth';
import { useI18n } from '../../lib/i18n';
import { dateTime, fmtDate } from '../../lib/format';
import { uploadFile } from '../../lib/upload';
import type { VODEpisode } from '../../lib/types';
import { downloadsLeft, useSubtitleLanguage } from '../SubtitleSettings';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Checkbox, Field, FormModal, Menu, Modal, Select, Skeleton, cn, useConfirmAction, useToast } from '../../components/ui';

/** A subtitle added to a title: uploaded, or taken from OpenSubtitles. */
interface Added {
  id: number; episode_id: number; lang: string; source: 'upload' | 'opensubtitles'; forced: boolean; hearing: boolean; machine: boolean;
  name: string; release: string; auto: boolean; created_by: string; created_at: string;
}
interface Want { episode_id: number; lang: string; manual: boolean; tries: number; next_at: string; error: string }
interface TitleSubtitles {
  items: Added[]; wants: Want[]; configured: boolean; languages: string[]; all: [string, string][];
  limit: number; remaining: number; reset_at: string | null;
  /** of the movie or the episode asked for; none for a series as a whole */
  info?: { delivery: 'server' | 'external' | 'none'; tracks: { codec: string; lang: string; forced?: boolean }[] };
  /** the stream server whose agent is too old to take added subtitles */
  update_server?: string;
}
interface Hit {
  file_id: number; language: string; name: string; release: string; downloads: number; hearing: boolean; machine: boolean; forced: boolean;
  trusted: boolean; uploaded: string;
}

const useTitleSubtitles = (itemId: number, episodeId: number) =>
  useQuery({ queryKey: ['title-subtitles', itemId, episodeId], queryFn: () => api<TitleSubtitles>('GET', `/api/admin/titles/${itemId}/subtitles?episode=${episodeId}`) });

/** A movie's subtitles, or a series' seasons to fill (an episode's own are behind its Subtitles button). */
export function SubtitlesCard({ itemId, series, episodes }: { itemId: number; series: boolean; episodes: VODEpisode[] }) {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader icon={<Captions />} title={t('admin.subs_title')} description={series ? t('admin.subs_series_sub') : undefined} />
      <CardBody className="space-y-3">
        {series ? <SeasonSubtitles itemId={itemId} episodes={episodes} /> : <SubtitleList itemId={itemId} episodeId={0} />}
      </CardBody>
    </Card>
  );
}

/** An episode's subtitles. */
export function EpisodeSubtitlesModal({ itemId, episode, onClose }: { itemId: number; episode: VODEpisode; onClose: () => void }) {
  const { t } = useI18n();
  return (
    <Modal open onClose={onClose} width={640} title={t('admin.subs_episode_title', { season: episode.season, episode: episode.episode })} description={episode.title || undefined}
      footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      <div className="space-y-3"><SubtitleList itemId={itemId} episodeId={episode.id} /></div>
    </Modal>
  );
}

function NotSetUp() {
  const { t } = useI18n();
  return <p className="text-xs text-muted">{t('admin.subs_not_set_up')} <Link to="/settings#integrations" className="font-medium text-primary hover:underline">{t('admin.tmdb_configure_link')}</Link></p>;
}

/** The subtitles of one movie or episode: what its files carry, what was added, and the ways to add one. */
function SubtitleList({ itemId, episodeId }: { itemId: number; episodeId: number }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const q = useTitleSubtitles(itemId, episodeId);
  const qc = useQueryClient();
  const confirm = useConfirmAction();
  const name = useSubtitleLanguage();
  const [search, setSearch] = useState<string | null>(null); // the language to start with ('': the first wanted)
  const [upload, setUpload] = useState<string | null>(null);
  const [uploadForced, setUploadForced] = useState(false); // replacing a forced one
  const d = q.data;
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!d) return <Skeleton className="h-16" />;
  const changed = () => void qc.invalidateQueries({ queryKey: ['title-subtitles', itemId] });
  const added = d.items.filter((x) => x.episode_id === episodeId);
  const wants = d.wants.filter((w) => w.episode_id === episodeId);
  const tracks = d.info?.tracks ?? [];
  const delivery = d.info?.delivery ?? 'none';
  const ofTrack = (code: string) => { const own = d.all.find(([, track]) => track === code); return own ? name(own[0]) : code ? code.toUpperCase() : t('admin.subs_unknown_language'); };
  const row = 'flex min-w-0 items-center gap-2 rounded-md bg-surface-2 px-3 py-2 text-[13px]';
  return (
    <>
      {delivery === 'external' && <Alert tone="info">{t('admin.subs_external')}</Alert>}
      {delivery === 'none' && <Alert tone="warning">{t('admin.subs_no_file')}</Alert>}
      {d.update_server && <Alert tone="warning">{t('admin.subs_update_server', { name: d.update_server })}</Alert>}
      {tracks.length + added.length === 0 && <p className="text-[13px] text-muted">{t('admin.subs_none')}</p>}
      {tracks.map((x, i) => (
        <div key={`f${i}`} className={row}>
          <div className="flex min-w-0 flex-1 flex-wrap items-center gap-1.5">
            <span className="font-medium">{ofTrack(x.lang)}</span>
            <Badge>{t('admin.subs_from_file')}</Badge>
            <Badge>{x.codec.toUpperCase()}</Badge>
            {x.forced && <Badge>{t('admin.subs_forced')}</Badge>}
          </div>
        </div>
      ))}
      {added.map((x) => (
        <div key={x.id} className={row}>
          <div className="min-w-0 flex-1 space-y-1">
            <div className="flex flex-wrap items-center gap-1.5">
              <span className="font-medium">{name(x.lang)}</span>
              <Badge tone={x.source === 'upload' ? 'info' : 'success'}>{t(x.source === 'upload' ? 'admin.subs_uploaded' : 'admin.subs_downloaded')}</Badge>
              {x.forced && <Badge>{t('admin.subs_forced')}</Badge>}
              {x.hearing && <Badge>{t('admin.subs_hearing')}</Badge>}
              {x.machine && <Badge tone="warning">{t('admin.subs_machine')}</Badge>}
            </div>
            <p className="break-words text-xs text-muted">
              {[x.release || x.name, x.auto ? t('admin.subs_by_itself') : x.created_by, fmtDate(x.created_at, lang)].filter(Boolean).join(' · ')}
            </p>
          </div>
          {canWrite && <Menu label={t('admin.actions')} items={[
            { label: t('admin.subs_replace_file'), icon: <Replace />, onSelect: () => { setUploadForced(x.forced); setUpload(x.lang); } },
            ...(d.configured ? [{ label: t('admin.subs_replace_search'), icon: <Search />, onSelect: () => setSearch(x.lang) }] : []),
            'separator',
            { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => void confirm({ title: t('admin.subs_delete_title', { language: name(x.lang) }), description: t('admin.subs_delete_desc'),
              confirmLabel: t('admin.delete'), danger: true, success: t('admin.deleted'), action: async () => { await api('DELETE', `/api/admin/titles/${itemId}/subtitles/${x.id}`); changed(); } }) },
          ]} />}
        </div>
      ))}
      {delivery === 'server' && !d.update_server && <p className="text-xs text-muted">{t('admin.subs_server_hint')}</p>}
      {wants.length > 0 && <p className="text-xs text-muted">{t('admin.subs_looking', { languages: wants.map((w) => name(w.lang)).join(', '), when: dateTime(wants[0].next_at) })}</p>}
      {canWrite && delivery !== 'none' && (
        <div className="flex flex-wrap items-center justify-end gap-2">
          {!d.configured && <div className="min-w-0 flex-1"><NotSetUp /></div>}
          <Button size="sm" icon={<Upload />} onClick={() => { setUploadForced(false); setUpload(''); }}>{t('admin.subs_upload')}</Button>
          <Button size="sm" icon={<Search />} disabled={!d.configured} onClick={() => setSearch('')}>{t('admin.subs_search')}</Button>
        </div>
      )}
      {search !== null && <SearchModal itemId={itemId} episodeId={episodeId} d={d} start={search} has={added.map(kindOf)} external={delivery === 'external'} onDone={changed} onClose={() => setSearch(null)} />}
      {upload !== null && <UploadModal itemId={itemId} episodeId={episodeId} d={d} start={upload} startForced={uploadForced} has={added.map(kindOf)} onDone={changed} onClose={() => setUpload(null)} />}
    </>
  );
}

/** A title has one subtitle per language with the whole text, and one with only the foreign-language parts (forced). */
const kindOf = (x: { lang: string; forced?: boolean }) => `${x.lang}${x.forced ? ' forced' : ''}`;

/** The languages to choose from: the wanted ones first, then the others by name. */
function useLanguageOptions(d: TitleSubtitles) {
  const name = useSubtitleLanguage();
  const rest = d.all.map(([code]) => code).filter((c) => !d.languages.includes(c)).sort((a, b) => name(a).localeCompare(name(b)));
  return [...d.languages, ...rest].map((code) => ({ code, label: name(code) }));
}

/** Search subtitles: what OpenSubtitles has for the title in one language; choosing one costs a download. */
function SearchModal({ itemId, episodeId, d, start, has, external, onDone, onClose }: { itemId: number; episodeId: number; d: TitleSubtitles; start: string; has: string[]; external: boolean; onDone: () => void; onClose: () => void }) {
  const { t, lang: ui } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const options = useLanguageOptions(d);
  const [lang, setLang] = useState(start || options[0]?.code || 'en');
  const [machine, setMachine] = useState(false);
  const [taking, setTaking] = useState(0);
  const hits = useQuery({ queryKey: ['subtitle-search', itemId, episodeId, lang, machine], retry: false, staleTime: 600_000,
    queryFn: () => api<{ items: Hit[] }>('POST', `/api/admin/titles/${itemId}/subtitles/search`, { episode_id: episodeId, lang, machine }) });
  const take = async (h: Hit) => {
    setTaking(h.file_id);
    try {
      await api('POST', `/api/admin/titles/${itemId}/subtitles/take`, { episode_id: episodeId, file_id: h.file_id });
      toast(t('admin.subs_taken'));
      onDone(); onClose();
    } catch (e) {
      toast((e as Error).message, 'error');
      void qc.invalidateQueries({ queryKey: ['subtitle-search', itemId, episodeId] }); // the panel may have forgotten the search
      onDone();
    } finally { setTaking(0); }
  };
  return (
    <Modal open onClose={onClose} width={720} title={t('admin.subs_search')} description={t('admin.subs_search_sub')} footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>
      <div className="space-y-3">
        <div className="grid gap-3 sm:grid-cols-2 sm:items-end">
          <Field label={t('admin.subs_language')}>
            {(id) => <Select id={id} value={lang} onChange={(e) => setLang(e.target.value)}>{options.map((o) => <option key={o.code} value={o.code}>{o.label}</option>)}</Select>}
          </Field>
          <div className="sm:pb-2"><Checkbox checked={machine} onChange={setMachine} label={t('admin.subs_machine_too')} /></div>
        </div>
        <p className="text-xs text-muted">{downloadsLeft(d, t)}</p>
        {external && <Alert tone="info">{t('admin.subs_external')}</Alert>}
        {has.includes(kindOf({ lang })) && <Alert tone="info">{t('admin.subs_replaces')}</Alert>}
        {hits.isLoading && <Skeleton className="h-24" />}
        {hits.isError && <Alert tone="danger">{(hits.error as Error).message}</Alert>}
        {hits.data && hits.data.items.length === 0 && <p className="text-[13px] text-muted">{t('admin.subs_no_hits')}</p>}
        <div className="space-y-2">
          {(hits.data?.items ?? []).map((h) => (
            <div key={h.file_id} className="flex min-w-0 items-center gap-3 rounded-md bg-surface-2 px-3 py-2 text-[13px]">
              <div className="min-w-0 flex-1 space-y-1">
                <p className="break-all font-medium">{h.release || h.name || `#${h.file_id}`}</p>
                <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted">
                  {h.trusted && <Badge tone="info">{t('admin.subs_trusted')}</Badge>}
                  {h.hearing && <Badge>{t('admin.subs_hearing')}</Badge>}
                  {h.forced && <Badge>{t('admin.subs_forced')}</Badge>}
                  {h.machine && <Badge tone="warning">{t('admin.subs_machine')}</Badge>}
                  <span className={cn('tabular inline-flex items-center gap-1')}><Download className="size-3" aria-hidden />{t('admin.subs_downloads', { n: h.downloads.toLocaleString(ui) })}</span>
                  {h.uploaded && <span>{fmtDate(h.uploaded, ui)}</span>}
                </div>
              </div>
              <Button size="sm" variant="primary" loading={taking === h.file_id} disabled={taking !== 0} onClick={() => void take(h)}>{t('admin.subs_take')}</Button>
            </div>
          ))}
        </div>
      </div>
    </Modal>
  );
}

/** Upload a subtitle file (.srt or .vtt) in a language. */
function UploadModal({ itemId, episodeId, d, start, startForced, has, onDone, onClose }: { itemId: number; episodeId: number; d: TitleSubtitles; start: string; startForced: boolean; has: string[]; onDone: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const options = useLanguageOptions(d);
  const [lang, setLang] = useState(start || options[0]?.code || 'en');
  const [file, setFile] = useState<File | null>(null);
  const [forced, setForced] = useState(startForced);
  const [hearing, setHearing] = useState(false);
  return (
    <FormModal title={t('admin.subs_upload')} description={t('admin.subs_upload_sub')} onClose={onClose} submitLabel={t('admin.subs_upload')} submitIcon={<Upload />} submitDisabled={!file}
      onSubmit={async () => {
        const q = new URLSearchParams({ episode: String(episodeId), language: lang, name: file!.name.slice(0, 200) });
        if (forced) q.set('forced', '1');
        if (hearing) q.set('hearing', '1');
        await uploadFile(`/api/admin/titles/${itemId}/subtitles/upload?${q}`, file!);
        onDone();
      }}>
      <div className="space-y-4">
        <Field label={t('admin.subs_file')} hint={t('admin.subs_file_hint')}>
          {(id) => (
            <label className="flex h-9 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] hover:bg-surface-2 focus-within:ring-2 focus-within:ring-[var(--primary)]">
              <Upload className="size-4 shrink-0 text-muted" />
              <span className={cn('truncate', file ? 'text-text' : 'text-muted')}>{file?.name ?? t('admin.subs_file_pick')}</span>
              <input id={id} type="file" accept=".srt,.vtt,text/vtt,application/x-subrip" className="sr-only" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
            </label>
          )}
        </Field>
        <Field label={t('admin.subs_language')}>
          {(id) => <Select id={id} value={lang} onChange={(e) => setLang(e.target.value)}>{options.map((o) => <option key={o.code} value={o.code}>{o.label}</option>)}</Select>}
        </Field>
        <Checkbox checked={forced} onChange={setForced} label={t('admin.subs_forced_label')} />
        <Checkbox checked={hearing} onChange={setHearing} label={t('admin.subs_hearing_label')} />
        {has.includes(kindOf({ lang, forced })) && <Alert tone="info">{t('admin.subs_replaces')}</Alert>}
      </div>
    </FormModal>
  );
}

/** A series: every episode of a season that lacks a wanted language, in one go. */
function SeasonSubtitles({ itemId, episodes }: { itemId: number; episodes: VODEpisode[] }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const name = useSubtitleLanguage();
  const q = useTitleSubtitles(itemId, 0);
  const seasons = [...new Set(episodes.map((e) => e.season))];
  const [season, setSeason] = useState(String(seasons[0] ?? 1));
  const [busy, setBusy] = useState(false);
  const d = q.data;
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!d) return <Skeleton className="h-16" />;
  const inSeason = new Set(episodes.filter((e) => String(e.season) === season).map((e) => e.id));
  const added = d.items.filter((x) => inSeason.has(x.episode_id)).length;
  const waiting = d.wants.filter((w) => inSeason.has(w.episode_id)).length;
  const get = () => {
    setBusy(true);
    api<{ queued: number }>('POST', `/api/admin/titles/${itemId}/subtitles/season`, { season: Number(season), languages: [] })
      .then((r) => toast(r.queued ? t('admin.subs_season_queued', { n: r.queued }) : t('admin.subs_season_nothing')), (e) => toast((e as Error).message, 'error'))
      .finally(() => { setBusy(false); void qc.invalidateQueries({ queryKey: ['title-subtitles', itemId] }); });
  };
  return (
    <>
      <Field label={t('admin.season')}>
        {(id) => <Select id={id} value={season} onChange={(e) => setSeason(e.target.value)}>{seasons.map((s) => <option key={s} value={s}>{s === 0 ? t('admin.specials') : t('admin.season_n', { n: s })}</option>)}</Select>}
      </Field>
      <p className="text-[13px] text-text-2">{t('admin.subs_season_state', { added, waiting })}</p>
      {d.configured
        ? <p className="text-xs text-muted">{d.languages.length ? t('admin.subs_season_hint', { languages: d.languages.map(name).join(', ') }) : t('admin.subs_season_no_languages')} {downloadsLeft(d, t)}</p>
        : <NotSetUp />}
      {canWrite && <div className="flex justify-end"><Button size="sm" icon={<Download />} loading={busy} disabled={!d.configured || d.languages.length === 0} onClick={get}>{t('admin.subs_season_get')}</Button></div>}
    </>
  );
}
