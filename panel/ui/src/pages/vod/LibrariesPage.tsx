import { useState } from 'react';
import { Link } from 'react-router';
import { Clapperboard, Eye, Library, Link2, MonitorPlay, Pencil, Plus, Sparkles, Trash2, Tv } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { fmtBytes } from '../../lib/format';
import {
  useBouquets, useLibraries, useLibraryAction, useSaveBouquet, useSaveLibrary, useTMDBStatus, type LibraryInput } from '../../lib/queries';
import type { VODLibrary, YearRange } from '../../lib/types';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, FormModal, EmptyState, Field, Input, Menu, MultiSelect, PageHeader, Segmented, Select, Switch,
  useConfirm, useToast,
} from '../../components/ui';

import { LANGUAGES } from '../../lib/languages';
import { EngineVODCard } from '../EngineVODCard';
import { useEngineOverview } from '../EngineSettings';

/** TMDB status; the key is entered in Settings › Integrations. */
function TMDBStatus() {
  const { t } = useI18n();
  const status = useTMDBStatus();
  if (!status.data) return null;
  const ok = status.data.configured;
  return (
    <p className="mb-5 flex flex-wrap items-center gap-2 text-[13px] text-muted">
      <Clapperboard className="size-4" />
      <span className="font-medium text-text-2">TMDB</span>
      {ok ? <Badge tone="success" dot>{t('admin.configured')}</Badge> : <Badge tone="warning" dot>{t('admin.not_configured')}</Badge>}
      {!ok && <span>{t('admin.tmdb_needed')}</span>}
      <Link to="/settings#integrations" className="font-medium text-primary hover:underline">{t('admin.tmdb_configure_link')}</Link>
    </p>
  );
}

function LibraryCard({ l, onEdit }: { l: VODLibrary; onEdit: () => void }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const act = useLibraryAction();
  const saveBq = useSaveBouquet();
  const confirm = useConfirm();
  const toast = useToast();
  const remote = l.source === 'remote';
  const run = async (a: 'refresh-metadata' | 'delete') => {
    if (a === 'delete' && !(await confirm({ title: t('admin.delete_library_title', { name: l.name }), description: t('admin.delete_library_desc'), confirmLabel: t('admin.delete'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    try {
      await act.mutateAsync({ id: l.id, action: a });
      toast(a === 'delete' ? t('admin.deleted') : t('admin.metadata_queued'));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <Card>
      <CardHeader
        title={<span className="flex items-center gap-2">{l.kind === 'movie' ? <Clapperboard className="size-4 text-muted" /> : <Tv className="size-4 text-muted" />}{l.name}{remote && <Badge tone="info"><Link2 className="size-3" />{l.remote_mode === 'direct' ? t('admin.lib_remote_badge') : t('admin.lib_remote_mode_relay')}</Badge>}{!l.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}</span>}
        description={`${l.kind === 'movie' ? t('admin.kind_movie') : t('admin.kind_series')} · ${LANGUAGES.find((x) => x[0] === l.language)?.[1] ?? l.language}${l.prefix ? ` · ${t('admin.prefix')} „${l.prefix}“` : ''}`}
        actions={canWrite && (
          <Menu label={t('admin.actions')} items={[
            { label: t('admin.refresh_metadata'), icon: <Sparkles />, onSelect: () => run('refresh-metadata') },
            { label: t('admin.edit'), icon: <Pencil />, onSelect: onEdit }, 'separator',
            { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => run('delete') },
          ]} />
        )} />
      <CardBody className="space-y-4">
        <div className="grid grid-cols-3 gap-3 text-center">
          <Link to={`/${l.kind === 'movie' ? 'movies' : 'series'}?library=${l.id}&state=library`} className="rounded-md bg-surface-2 p-2 hover:bg-surface-3">
            <div className="text-lg font-semibold tabular">{l.items.toLocaleString()}</div><div className="text-xs text-muted">{l.kind === 'movie' ? t('admin.movies') : t('admin.series')}</div>
          </Link>
          <div className="rounded-md bg-surface-2 p-2"><div className="text-lg font-semibold tabular">{l.files.toLocaleString()}</div><div className="text-xs text-muted">{remote ? t('admin.lib_links') : t('admin.files')}</div></div>
          {!remote && <div className="rounded-md bg-surface-2 p-2"><div className="text-lg font-semibold tabular">{fmtBytes(l.bytes)}</div><div className="text-xs text-muted">{t('admin.size')}</div></div>}
        </div>
        {l.enabled && l.bouquet_ids.length === 0 && (
          <Alert tone="warning">
            {t('admin.lib_no_bouquet')}
            {canWrite && <div className="mt-2 flex flex-wrap gap-2">
              <Button size="sm" variant="primary" loading={saveBq.isPending} onClick={() => saveBq.mutateAsync({ body: { name: l.name, library_ids: [l.id] } })
                .then(() => toast(t('admin.lib_bouquet_made', { name: l.name })), (e) => toast((e as Error).message, 'error'))}>{t('admin.lib_make_bouquet')}</Button>
              <Button size="sm" onClick={onEdit}>{t('admin.lib_pick_bouquet')}</Button>
            </div>}
          </Alert>
        )}
        <Link to={`/vod/preview?kind=${l.kind}&as=all`} className="inline-flex items-center gap-1 text-xs font-medium text-primary hover:underline"><Eye className="size-3.5" />{t('admin.lib_preview')}</Link>
        {l.pending_metadata > 0 && (
          <div className="flex flex-wrap gap-2">
            <Badge tone="info"><Sparkles className="size-3" />{t('admin.metadata_pending', { n: l.pending_metadata })}</Badge>
          </div>
        )}
        <p className="text-[13px] text-muted">{t(remote ? 'admin.lib_remote_note' : 'admin.lib_folders_gone')}</p>
      </CardBody>
    </Card>
  );
}

const SMART_ROWS = ['recent', 'this_year', 'top_rated', 'uhd', 'family', 'documentary', 'classics'] as const;

function defaultYears(): YearRange[] {
  const y = new Date().getFullYear();
  return [{ from: y, to: 0, label: String(y) }, { from: 2021, to: y - 1, label: `2021–${y - 1}` }, { from: 2011, to: 2020, label: '2011–2020' },
    { from: 2000, to: 2010, label: '2000–2010' }, { from: 1990, to: 1999, label: '1990–1999' }, { from: 0, to: 1989, label: '≤ 1989' }];
}

/** A library's category setting as the drawer edits it. */
export interface CatConfig { mode: VODLibrary['cat_mode']; smart: string[]; years: YearRange[]; prefix: boolean; genres: number; min: number }

/** One-click settings; "custom" is anything else. */
const CAT_PRESETS: { key: string; cfg: Omit<CatConfig, 'prefix' | 'years'> }[] = [
  { key: 'streaming', cfg: { mode: 'genre', genres: 2, min: 3, smart: ['recent', 'top_rated', 'uhd', 'family'] } },
  { key: 'simple', cfg: { mode: 'genre', genres: 1, min: 1, smart: [] } },
  { key: 'years', cfg: { mode: 'years', genres: 0, min: 1, smart: ['recent'] } },
  { key: 'one', cfg: { mode: 'off', genres: 0, min: 1, smart: [] } },
];

const presetOf = (c: CatConfig) => CAT_PRESETS.find((p) => p.cfg.mode === c.mode && (c.mode === 'off' || (
  (c.mode === 'years' || (p.cfg.genres === c.genres && p.cfg.min === c.min)) && p.cfg.smart.length === c.smart.length && p.cfg.smart.every((x) => c.smart.includes(x)))))?.key ?? 'custom';

/** How the library's titles are grouped for the players: a preset, or genres / years / both / one list with its details. */
function CategorySettings({ cfg, set, libPrefix }: { cfg: CatConfig; set: (c: CatConfig) => void; libPrefix: string }) {
  const { t } = useI18n();
  const preset = presetOf(cfg);
  const [open, setOpen] = useState(preset === 'custom');
  const shown = cfg.years.length ? cfg.years : defaultYears();
  const edit = (i: number, patch: Partial<YearRange>) => set({ ...cfg, years: shown.map((y, j) => (j === i ? { ...y, ...patch } : y)) });
  const ex = (n: string) => (cfg.prefix && libPrefix ? `${libPrefix} | ${n}` : n);
  const genre = cfg.mode === 'genre' || cfg.mode === 'genre_years';
  return (
    <div className="space-y-3 rounded-lg border border-border p-3">
      <div>
        <p className="text-sm font-medium text-text">{t('admin.lc_title')}</p>
        <p className="text-xs text-text-2">{t('admin.lc_sub')}</p>
      </div>
      <div className="grid grid-cols-2 gap-2">
        {CAT_PRESETS.map((p) => {
          const on = preset === p.key;
          return (
            <button key={p.key} type="button" aria-pressed={on} onClick={() => set({ ...cfg, ...p.cfg })}
              className={`rounded-lg border p-2.5 text-left ${on ? 'border-primary bg-primary-soft' : 'border-border hover:bg-surface-2'}`}>
              <span className={`block text-sm font-medium ${on ? 'text-primary' : 'text-text'}`}>{t(`admin.lc_p_${p.key}`)}</span>
              <span className="mt-0.5 block text-xs text-text-2">{t(`admin.lc_p_${p.key}_desc`)}</span>
            </button>
          );
        })}
      </div>
      {/* what the players get, as an example */}
      <p className="text-xs text-text-2">
        <span className="font-medium text-text">{t('admin.lc_example')}: </span>
        {cfg.mode === 'off' ? ex(t('admin.lc_example_lib'))
          : [...cfg.smart.slice(0, 2).map((r) => ex(t(`admin.lc_s_${r}`))), ...(genre ? [ex(t('admin.lc_example_genre')), ex(t('admin.lc_example_genre2'))] : []),
            ...(cfg.mode !== 'genre' ? [ex(shown[0]?.label ?? '')] : [])].join(' · ')}
        {genre && <> — {cfg.genres === 1 ? t('admin.lc_g_one_note') : cfg.genres > 1 ? t('admin.lc_g_n_note', { n: cfg.genres }) : t('admin.lc_g_all_note')}</>}
      </p>
      <button type="button" className="text-xs font-medium text-primary hover:underline" aria-expanded={open} onClick={() => setOpen(!open)}>
        {open ? t('admin.lc_hide_settings') : t('admin.lc_settings')}{preset === 'custom' ? ` (${t('admin.lc_p_custom')})` : ''}
      </button>
      {open && <div className="space-y-3 border-t border-border pt-3">
        <Segmented<VODLibrary['cat_mode']> value={cfg.mode} onChange={(mode) => set({ ...cfg, mode })} options={[
          { value: 'genre', label: t('admin.lc_genre') }, { value: 'years', label: t('admin.lc_years') },
          { value: 'genre_years', label: t('admin.lc_both') }, { value: 'off', label: t('admin.lc_off') },
        ]} />
        <p className="text-xs text-text-2">{t(`admin.lc_${cfg.mode === 'genre_years' ? 'both' : cfg.mode}_desc`)}</p>
        {genre && <div className="grid gap-3 sm:grid-cols-2">
          <Field label={t('admin.lc_genres_per')} hint={t('admin.lc_genres_per_hint')}>
            {() => <Segmented<string> value={String(cfg.genres)} onChange={(g) => set({ ...cfg, genres: Number(g) })} options={[
              { value: '1', label: t('admin.lc_g_primary') }, { value: '2', label: '2' }, { value: '3', label: '3' }, { value: '0', label: t('admin.lc_g_all') },
            ]} />}
          </Field>
          <Field label={t('admin.lc_min')} hint={t('admin.lc_min_hint')}>
            {(id) => <Select id={id} value={cfg.min} onChange={(e) => set({ ...cfg, min: Number(e.target.value) })}>
              {[1, 3, 5, 10, 20, 50].map((n) => <option key={n} value={n}>{n === 1 ? t('admin.lc_min_any') : t('admin.lc_min_n', { n })}</option>)}
            </Select>}
          </Field>
        </div>}
        {cfg.mode !== 'off' && <>
          <div>
            <p className="mb-1.5 text-xs font-medium text-text-2">{t('admin.lc_smart')}</p>
            <div className="flex flex-wrap gap-1.5">
              {SMART_ROWS.map((row) => {
                const on = cfg.smart.includes(row);
                return (
                  <button key={row} type="button" aria-pressed={on} title={t(`admin.lc_s_${row}_desc`)}
                    onClick={() => set({ ...cfg, smart: on ? cfg.smart.filter((x) => x !== row) : [...cfg.smart, row] })}
                    className={`rounded-full border px-2.5 py-1 text-xs font-medium ${on ? 'border-primary bg-primary-soft text-primary' : 'border-border text-text-2 hover:bg-surface-2'}`}>
                    {t(`admin.lc_s_${row}`)}
                  </button>
                );
              })}
            </div>
          </div>
          {(cfg.mode === 'years' || cfg.mode === 'genre_years') && (
            <div className="space-y-1.5">
              <p className="text-xs font-medium text-text-2">{t('admin.lc_ranges')}</p>
              {shown.map((y, i) => (
                <div key={i} className="grid grid-cols-[1fr_5rem_5rem_2rem] items-center gap-2">
                  <Input value={y.label} onChange={(e) => edit(i, { label: e.target.value })} aria-label={t('admin.lc_label')} />
                  <Input type="number" value={y.from || ''} placeholder={t('admin.lc_open')} onChange={(e) => edit(i, { from: Number(e.target.value) || 0 })} aria-label={t('admin.lc_from')} />
                  <Input type="number" value={y.to || ''} placeholder={t('admin.lc_open')} onChange={(e) => edit(i, { to: Number(e.target.value) || 0 })} aria-label={t('admin.lc_to')} />
                  <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.remove')} onClick={() => set({ ...cfg, years: shown.filter((_, j) => j !== i) })} />
                </div>
              ))}
              <div className="flex flex-wrap gap-2">
                <Button size="sm" icon={<Plus />} onClick={() => set({ ...cfg, years: [...shown, { from: 0, to: 0, label: '' }] })}>{t('admin.lc_add_range')}</Button>
                <Button size="sm" variant="ghost" icon={<Sparkles />} onClick={() => set({ ...cfg, years: [] })}>{t('admin.lc_default_ranges')}</Button>
              </div>
            </div>
          )}
          {libPrefix && <Switch checked={cfg.prefix} onChange={(prefix) => set({ ...cfg, prefix })} label={t('admin.lc_prefix', { prefix: libPrefix })} description={t('admin.lc_prefix_desc', { example: `${libPrefix} | ${t('admin.lc_example_genre')}` })} />}
        </>}
      </div>}
    </div>
  );
}

function LibraryDrawer({ library, onClose }: { library?: VODLibrary; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSaveLibrary();
  const bouquets = useBouquets();
  const prefixOf = (lang: string) => lang.slice(0, 2).toUpperCase();
  const [name, setName] = useState(library?.name ?? '');
  const [kind, setKind] = useState<'movie' | 'series'>(library?.kind ?? 'movie');
  const remote = !library || library.source === 'remote'; // a new library is remote: the stream servers' imports land there
  const [remoteMode, setRemoteMode] = useState<'direct' | 'relay'>(library?.remote_mode === 'direct' ? 'direct' : library ? 'relay' : 'direct');
  const [language, setLanguage] = useState(library?.language ?? 'de-DE');
  const [prefix, setPrefix] = useState(library?.prefix ?? prefixOf(library?.language ?? 'de-DE'));
  // the prefix follows the language until it is edited by hand
  const changeLanguage = (v: string) => { if (prefix === prefixOf(language)) setPrefix(prefixOf(v)); setLanguage(v); };
  const [enabled, setEnabled] = useState(library?.enabled ?? true);
  const [bouquetIds, setBouquetIds] = useState<number[]>(library?.bouquet_ids ?? []);
  const [cat, setCat] = useState<CatConfig>(library
    ? { mode: library.cat_mode, smart: library.cat_smart, years: library.cat_years, prefix: library.cat_prefix, genres: library.cat_genres, min: library.cat_min }
    : { ...CAT_PRESETS[0].cfg, years: [], prefix: true });
  const submit = async () => {
    const body: LibraryInput = { name: name.trim(), language, prefix: prefix.trim(), enabled, bouquet_ids: bouquetIds,
      cat_mode: cat.mode, cat_smart: cat.smart, cat_years: cat.years.filter((y) => y.label.trim()), cat_prefix: cat.prefix, cat_genres: cat.genres, cat_min: cat.min };
    if (!library) { body.kind = kind; body.source = 'remote'; }
    if (remote) body.remote_mode = remoteMode;
    await save.mutateAsync({ id: library?.id, body });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} width={520} title={library ? library.name : t('admin.add_library')} description={t('admin.library_drawer_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} placeholder={t('admin.library_name_placeholder')} />}</Field>
      <Field label={t('admin.f_type')} hint={library ? t('admin.library_kind_fixed') : undefined}>
        {() => <fieldset disabled={!!library} aria-disabled={!!library} className={library ? 'opacity-60' : ''}><Segmented<'movie' | 'series'> value={kind} onChange={setKind} options={[
          { value: 'movie', label: <><Clapperboard className="size-3.5" />{t('admin.kind_movie')}</> }, { value: 'series', label: <><Tv className="size-3.5" />{t('admin.kind_series')}</> },
        ]} /></fieldset>}
      </Field>
      {remote && (
        <Field label={t('admin.lib_remote_mode')} hint={t(`admin.lib_remote_mode_${remoteMode}_hint`)}>
          {(id) => <Select id={id} value={remoteMode} onChange={(e) => setRemoteMode(e.target.value as 'direct' | 'relay')}>
            <option value="direct">{t('admin.lib_remote_mode_direct')}</option>
            <option value="relay">{t('admin.lib_remote_mode_relay')}</option>
          </Select>}
        </Field>
      )}
      <div className="grid grid-cols-2 gap-4">
        <Field label={t('admin.metadata_language')}>
          {(id) => <Select id={id} value={language} onChange={(e) => changeLanguage(e.target.value)}>{LANGUAGES.map(([v, n]) => <option key={v} value={v}>{n}</option>)}</Select>}
        </Field>
        <Field label={t('admin.prefix')} hint={t('admin.prefix_hint')}>{(id) => <Input id={id} value={prefix} onChange={(e) => setPrefix(e.target.value)} maxLength={10} />}</Field>
      </div>
      <Field label={t('admin.nav_bouquets')} hint={bouquetIds.length ? t('admin.library_bouquets_some') : t('admin.library_bouquets_none')}>
        {() => <MultiSelect value={bouquetIds} onChange={setBouquetIds} placeholder={t('admin.add_bouquet')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')}
          options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name }))} />}
      </Field>
      <CategorySettings cfg={cat} set={setCat} libPrefix={prefix.trim()} />
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.library_enabled_desc')} />
    </FormModal>
  );
}

export function LibrariesPage() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const libs = useLibraries();
  const [drawer, setDrawer] = useState<VODLibrary | 'new' | null>(null);
  // the files on the stream servers (#143: from the Servers page), while the 2.0 engine runs
  const engine = useEngineOverview(false);
  return (
    <>
      <PageHeader title={t('admin.nav_libraries')} description={t('admin.libraries_sub')}
        actions={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.add_library')}</Button>} />
      <TMDBStatus />
      {libs.data?.length === 0 && <Card><EmptyState icon={<Library />} title={t('admin.empty_libraries')} description={t('admin.libraries_sub')}
        action={canWrite && <Button variant="primary" icon={<Plus />} onClick={() => setDrawer('new')}>{t('admin.add_library')}</Button>} /></Card>}
      <div className="grid gap-5 lg:grid-cols-2">
        {(libs.data ?? []).map((l) => (
          <LibraryCard key={l.id} l={l} onEdit={() => setDrawer(l)} />
        ))}
      </div>
      <p className="mt-4 flex items-center gap-1.5 text-xs text-muted"><MonitorPlay className="size-3.5" />{t('admin.libraries_footer')}</p>
      {engine.data && <section id="server-files" className="mt-5 scroll-mt-20"><EngineVODCard /></section>}
      {drawer && <LibraryDrawer library={drawer === 'new' ? undefined : drawer} onClose={() => setDrawer(null)} />}
    </>
  );
}
