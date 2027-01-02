import { useRef, useState, type ReactNode } from 'react';
import { ImageUp } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { LANGUAGES } from '../../lib/languages';
import { uploadFile } from '../../lib/upload';
import type { VODEpisode, VODItem, VODSeason } from '../../lib/types';
import { Alert, Badge, Button, DateInput, Field, FormModal, Input, Textarea, cn, useToast } from '../../components/ui';

/** What was found for a field, as the form shows it ('' = nothing). */
const shown = (v: unknown): string => (Array.isArray(v) ? v.join(', ') : v === null || v === undefined || v === 0 ? '' : String(v));

/** "A, B ,C" as a list without empty names. */
const names = (s: string) => s.split(',').map((x) => x.trim()).filter(Boolean);

/**
 * The fields of a form whose values may be the operator's own: which are, which he gives back, and
 * what the request carries – only what he changed, and the fields given back.
 */
function useOwnFields<K extends string>(init: Record<K, string>, ownFields: string[], found: Record<string, unknown>) {
  const [form, setForm] = useState(init);
  const [released, setReleased] = useState<K[]>([]);
  /** what the field has when nothing is typed: the found value once it is given back */
  const base = (k: K) => (released.includes(k) ? shown(found[k]) : init[k]);
  const keys = Object.keys(init) as K[];
  return {
    form,
    set: (k: K) => (v: string) => setForm((f) => ({ ...f, [k]: v })),
    /** the field is the operator's own (and not given back in this form) */
    own: (k: K) => ownFields.includes(k) && !released.includes(k),
    release: (k: K) => { setReleased((r) => [...r, k]); setForm((f) => ({ ...f, [k]: shown(found[k]) })); },
    released,
    changed: keys.filter((k) => form[k] !== base(k)),
    dirty: released.length > 0 || keys.some((k) => form[k] !== base(k)),
  };
}

/** A field's label with the mark of the operator's own value, and the way back to the found one under it. */
function OwnField({ label, hint, own, onRelease, className, children }: { label: string; hint?: string; own: boolean; onRelease: () => void; className?: string; children: (id: string) => ReactNode }) {
  const { t } = useI18n();
  return (
    <Field className={className} label={<span className="flex flex-wrap items-center gap-2">{label}{own && <Badge tone="info">{t('admin.te_own')}</Badge>}</span>}
      hint={own ? <button type="button" className="font-medium text-primary hover:underline" onClick={onRelease}>{t('admin.te_use_found')}</button> : hint}>
      {children}
    </Field>
  );
}

/** A picture by its address or uploaded (PNG, JPEG): the upload answers with the address on the panel. */
function PictureInput({ id, value, onChange, wide }: { id: string; value: string; onChange: (v: string) => void; wide?: boolean }) {
  const { t } = useI18n();
  const toast = useToast();
  const file = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const upload = async (img: File) => {
    setBusy(true);
    try { onChange((await uploadFile<{ url: string }>('/api/admin/titles/picture', img)).url); } catch (e) { toast((e as Error).message, 'error'); }
    setBusy(false);
  };
  return (
    <div className="flex items-center gap-2">
      {value && <img src={value} alt="" className={cn('h-9 shrink-0 rounded bg-surface-3 object-cover', wide ? 'w-16' : 'w-6')} />}
      <Input id={id} className="min-w-0 flex-1" value={value} onChange={(e) => onChange(e.target.value)} placeholder="https://…" />
      <input ref={file} type="file" accept="image/png,image/jpeg" className="hidden"
        onChange={(e) => { const x = e.target.files?.[0]; if (x) void upload(x); e.target.value = ''; }} />
      <Button icon={<ImageUp />} loading={busy} onClick={() => file.current?.click()}>{t('admin.te_upload')}</Button>
    </div>
  );
}

/** The language the texts of a title are in: it has one set of them. */
function TextLanguage({ language }: { language: string }) {
  const { t } = useI18n();
  const name = LANGUAGES.find(([code]) => code === language)?.[1];
  return <Alert tone="info">{t('admin.te_language', { language: name ? `${name} (${language})` : language })} {t('admin.te_hint')}</Alert>;
}

/** An age as typed: digits, at most 21; empty is "not rated". */
const ageOf = (v: string) => { const d = v.replace(/\D/g, '').slice(0, 2); return d === '' ? '' : String(Math.min(21, Number(d))); };

type ItemKey = 'title' | 'year' | 'release_date' | 'overview' | 'genres' | 'actors' | 'director' | 'runtime' | 'rating' | 'country' | 'age' | 'trailer' | 'poster' | 'backdrop';

/** A movie's or series' details by hand. A changed field becomes the operator's own. */
export function EditDetailsModal({ item, found, language, onDone, onClose }: { item: VODItem; found: Record<string, unknown>; language: string; onDone: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const series = item.kind === 'series';
  const f = useOwnFields<ItemKey>({
    title: item.title, year: shown(item.year), release_date: item.release_date?.slice(0, 10) ?? '', overview: item.overview, genres: item.genres.join(', '),
    actors: item.actors, director: item.director, runtime: shown(item.runtime), rating: shown(item.rating), country: item.country, age: item.age == null ? '' : String(item.age), trailer: item.trailer,
    poster: item.poster, backdrop: item.backdrop,
  }, item.own_fields, found);
  const { form, set } = f;
  const save = async () => {
    const body: Record<string, unknown> = { release: f.released };
    for (const k of f.changed) {
      const v = form[k].trim();
      body[k] = k === 'genres' ? names(v) : k === 'actors' ? names(v).join(', ') : k === 'year' || k === 'runtime' || k === 'rating' ? Number(v.replace(',', '.')) || 0 : v;
    }
    await api('PATCH', `/api/admin/titles/${item.id}/details`, body);
    onDone();
  };
  const field = (k: ItemKey, label: string, hint?: string) => ({ label, hint, own: f.own(k), onRelease: () => f.release(k) });
  return (
    <FormModal onClose={onClose} width={720} title={t('admin.te_title')} description={item.title} onSubmit={save} submitDisabled={!f.dirty || !form.title.trim()}>
      <TextLanguage language={language} />
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <OwnField className="sm:col-span-2" {...field('title', t('admin.te_name'))}>{(id) => <Input id={id} value={form.title} onChange={(e) => set('title')(e.target.value)} maxLength={300} />}</OwnField>
        <OwnField {...field('year', t('admin.te_year'))}>{(id) => <Input id={id} inputMode="numeric" className="tabular" value={form.year} onChange={(e) => set('year')(e.target.value.replace(/\D/g, '').slice(0, 4))} />}</OwnField>
        <OwnField {...field('release_date', t('admin.te_date'))}>{(id) => <DateInput id={id} className="w-full" value={form.release_date} onChange={set('release_date')} />}</OwnField>
        <OwnField className="sm:col-span-2" {...field('overview', t('admin.te_plot'))}>{(id) => <Textarea id={id} rows={5} value={form.overview} onChange={(e) => set('overview')(e.target.value)} maxLength={4000} />}</OwnField>
        <OwnField className="sm:col-span-2" {...field('genres', t('admin.te_genres'), t('admin.te_commas'))}>{(id) => <Input id={id} value={form.genres} onChange={(e) => set('genres')(e.target.value)} />}</OwnField>
        <OwnField className="sm:col-span-2" {...field('actors', t('admin.cast'), t('admin.te_commas'))}>{(id) => <Input id={id} value={form.actors} onChange={(e) => set('actors')(e.target.value)} maxLength={1000} />}</OwnField>
        <OwnField {...field('director', series ? t('admin.created_by') : t('admin.director'))}>{(id) => <Input id={id} value={form.director} onChange={(e) => set('director')(e.target.value)} maxLength={300} />}</OwnField>
        <OwnField {...field('country', t('admin.country'))}>{(id) => <Input id={id} value={form.country} onChange={(e) => set('country')(e.target.value)} maxLength={100} />}</OwnField>
        <OwnField {...field('runtime', t('admin.te_runtime'), t('admin.te_runtime_hint'))}>{(id) => <Input id={id} inputMode="numeric" className="tabular" value={form.runtime} onChange={(e) => set('runtime')(e.target.value.replace(/\D/g, '').slice(0, 4))} />}</OwnField>
        <OwnField {...field('rating', t('admin.te_rating'), t('admin.te_rating_hint'))}>{(id) => <Input id={id} inputMode="decimal" className="tabular" value={form.rating} onChange={(e) => set('rating')(e.target.value.replace(/[^\d.,]/g, '').slice(0, 4))} />}</OwnField>
        <OwnField className="sm:col-span-2" {...field('age', t('admin.te_age'), t('admin.te_age_hint'))}>{(id) => <Input id={id} inputMode="numeric" className="tabular" value={form.age} onChange={(e) => set('age')(ageOf(e.target.value))} />}</OwnField>
        <OwnField className="sm:col-span-2" {...field('trailer', t('admin.trailer'), t('admin.te_trailer_hint'))}>{(id) => <Input id={id} value={form.trailer} onChange={(e) => set('trailer')(e.target.value)} />}</OwnField>
        <OwnField className="sm:col-span-2" {...field('poster', t('admin.te_poster'), t('admin.te_picture_hint'))}>{(id) => <PictureInput id={id} value={form.poster} onChange={set('poster')} />}</OwnField>
        <OwnField className="sm:col-span-2" {...field('backdrop', t('admin.te_backdrop'), t('admin.te_picture_hint'))}>{(id) => <PictureInput id={id} wide value={form.backdrop} onChange={set('backdrop')} />}</OwnField>
      </div>
    </FormModal>
  );
}

type EpisodeKey = 'title' | 'overview' | 'air_date' | 'still';

/** An episode's title, plot, date and picture by hand. */
export function EditEpisodeModal({ itemId, episode: e, language, onDone, onClose }: { itemId: number; episode: VODEpisode; language: string; onDone: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const f = useOwnFields<EpisodeKey>({ title: e.title, overview: e.overview, air_date: e.air_date?.slice(0, 10) ?? '', still: e.still }, e.own_fields ?? [], e.found ?? {});
  const { form, set } = f;
  const save = async () => {
    const body: Record<string, unknown> = { release: f.released };
    for (const k of f.changed) body[k] = form[k].trim();
    await api('PATCH', `/api/admin/titles/${itemId}/episodes/${e.id}`, body);
    onDone();
  };
  const field = (k: EpisodeKey, label: string, hint?: string) => ({ label, hint, own: f.own(k), onRelease: () => f.release(k) });
  return (
    <FormModal onClose={onClose} title={t('admin.te_episode_title')} description={`S${String(e.season).padStart(2, '0')}E${String(e.episode).padStart(2, '0')}`}
      onSubmit={save} submitDisabled={!f.dirty}>
      <TextLanguage language={language} />
      <OwnField {...field('title', t('admin.te_name'))}>{(id) => <Input id={id} value={form.title} onChange={(ev) => set('title')(ev.target.value)} maxLength={300} />}</OwnField>
      <OwnField {...field('overview', t('admin.te_plot'))}>{(id) => <Textarea id={id} rows={4} value={form.overview} onChange={(ev) => set('overview')(ev.target.value)} maxLength={4000} />}</OwnField>
      <OwnField {...field('air_date', t('admin.te_air_date'))}>{(id) => <DateInput id={id} className="w-full" value={form.air_date} onChange={set('air_date')} />}</OwnField>
      <OwnField {...field('still', t('admin.te_picture'), t('admin.te_picture_hint'))}>{(id) => <PictureInput id={id} wide value={form.still} onChange={set('still')} />}</OwnField>
    </FormModal>
  );
}

/** A season's own name, text and poster; empty: "Season <n>" and the poster of the series. */
export function EditSeasonModal({ itemId, season, details, onDone, onClose }: { itemId: number; season: number; details?: VODSeason; onDone: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const init = { name: details?.name ?? '', overview: details?.overview ?? '', poster: details?.poster ?? '' };
  const [form, setForm] = useState(init);
  const dirty = form.name !== init.name || form.overview !== init.overview || form.poster !== init.poster;
  const standard = season === 0 ? t('admin.specials') : t('admin.season_n', { n: season });
  return (
    <FormModal onClose={onClose} title={t('admin.te_season_title')} description={standard} submitDisabled={!dirty}
      onSubmit={async () => { await api('PUT', `/api/admin/titles/${itemId}/seasons/${season}`, { name: form.name.trim(), overview: form.overview.trim(), poster: form.poster.trim() }); onDone(); }}>
      <Field label={t('admin.name')} hint={t('admin.te_season_name_hint', { name: standard })}>{(id) => <Input id={id} value={form.name} onChange={(e) => setForm({ ...form, name: e.target.value })} maxLength={120} />}</Field>
      <Field label={t('admin.te_plot')}>{(id) => <Textarea id={id} rows={4} value={form.overview} onChange={(e) => setForm({ ...form, overview: e.target.value })} maxLength={4000} />}</Field>
      <Field label={t('admin.te_poster')} hint={t('admin.te_season_poster_hint')}>{(id) => <PictureInput id={id} value={form.poster} onChange={(v) => setForm({ ...form, poster: v })} />}</Field>
    </FormModal>
  );
}
