import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { keepPreviousData, useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useCategories, useLibraries } from '../../lib/queries';
import { Alert, Badge, Checkbox, EmptyState, Field, FormModal, SearchInput, Select, useToast } from '../../components/ui';
import { Poster } from '../vod/Poster';

type Kind = 'movie' | 'series';
interface PickTitle {
  provider_id: number; key: string; title: string; year: number; poster: string; quality: string; language: string; group: string;
  seasons?: number; episodes?: number; in_library: boolean;
}
interface PickAnswer { titles: PickTitle[]; total: number; providers: { id: number; name: string; loaded: boolean }[] }
interface PickResult { movies: number; streams: number; series: number; series_had: number; episodes: number; already: number; gone: number; rejected: number; library_kept: number }

const idOf = (x: PickTitle) => `${x.provider_id}:${x.key}`;

/** Single films or series of the providers' playlists, found by name and added like an import adds them. */
export function PickFromProviderModal({ kind, onClose }: { kind: Kind; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const cats = useCategories();
  const libs = useLibraries();
  const [q, setQ] = useState('');
  const [provider, setProvider] = useState(0);
  const [picked, setPicked] = useState<Record<string, PickTitle>>({});
  const [category, setCategory] = useState(0);
  const [library, setLibrary] = useState(0);
  const [asked, setAsked] = useState(''); // the search a moment after the typing stopped
  useEffect(() => { const id = setTimeout(() => setAsked(q.trim()), 200); return () => clearTimeout(id); }, [q]);
  const found = useQuery({
    queryKey: ['titles-pick', kind, asked, provider],
    queryFn: () => api<PickAnswer>('GET', `/api/admin/titles/pick?kind=${kind}&q=${encodeURIComponent(asked)}&provider_id=${provider}`),
    placeholderData: keepPreviousData,
  });
  const providers = found.data?.providers ?? [];
  const name = (id: number) => providers.find((p) => p.id === id)?.name ?? '';
  const unloaded = providers.filter((p) => !p.loaded && (!provider || provider === p.id));
  const titles = found.data?.titles ?? [];
  const list = Object.values(picked);
  const toggle = (x: PickTitle, on: boolean) => setPicked((p) => {
    const next = { ...p };
    if (on) next[idOf(x)] = x; else delete next[idOf(x)];
    return next;
  });
  const type = kind === 'series' ? 'series' : 'vod';
  const own = (cats.data ?? []).filter((c) => c.category_type === type && !c.auto); // a title is put in a category made by hand
  const add = async () => {
    const r = await api<PickResult>('POST', '/api/admin/titles/pick', {
      kind, category_id: category, library_id: library, picks: list.map((x) => ({ provider_id: x.provider_id, key: x.key })),
    });
    for (const key of ['titles', 'titles-stats', 'titles-pick', 'categories', 'libraries']) qc.invalidateQueries({ queryKey: [key] });
    const left = r.already + r.gone + r.rejected;
    const said = [
      kind === 'movie' && t('admin.pick_done_movies', { n: r.movies }),
      r.streams > 0 && t('admin.pick_done_streams', { n: r.streams }),
      kind === 'series' && (r.series > 0 || !r.series_had) && t('admin.pick_done_series', { n: r.series, episodes: r.episodes }),
      r.series_had > 0 && t('admin.pick_done_series_had', { n: r.series_had }),
      left > 0 && t('admin.pick_done_left', { already: r.already, gone: r.gone, rejected: r.rejected }),
      r.library_kept > 0 && t('admin.pick_done_library', { n: r.library_kept }),
    ];
    toast(said.filter(Boolean).join(' '));
  };
  return (
    <FormModal onClose={onClose} width={760} title={t('admin.pick_titles')} description={t(kind === 'series' ? 'admin.pick_sub_series' : 'admin.pick_sub_movies')}
      onSubmit={add} success={false} submitLabel={t('admin.pick_add', { n: list.length })} submitDisabled={!list.length || !category}>
      <div className="flex flex-wrap gap-2">
        <SearchInput className="min-w-48 flex-1 sm:w-auto" value={q} onChange={setQ} placeholder={t('admin.pick_titles_search')} />
        <Select className="w-full sm:w-56" aria-label={t('admin.pick_provider')} value={provider} onChange={(e) => setProvider(Number(e.target.value))}>
          <option value={0}>{t('admin.pick_all_providers')}</option>
          {providers.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
        </Select>
      </div>
      {found.error && <Alert tone="danger">{(found.error as Error).message}</Alert>}
      {unloaded.length > 0 && <Alert tone="warning">{t('admin.pick_unloaded', { names: unloaded.map((p) => p.name).join(', ') })}</Alert>}
      {found.data && providers.length === 0 && <Alert tone="info">{t('admin.pick_titles_no_providers')}</Alert>}
      <div className="max-h-[22rem] min-h-40 overflow-y-auto rounded-lg border border-border">
        {titles.length === 0
          ? <EmptyState title={t(asked.length < 2 ? 'admin.pick_type' : found.isFetching ? 'admin.loading' : 'admin.pick_nothing')} />
          : (
            <ul className="divide-y divide-border">
              {titles.map((x) => (
                <li key={idOf(x)} className="flex items-center gap-3 px-3 py-2">
                  <Checkbox checked={!!picked[idOf(x)]} disabled={x.in_library} onChange={(on) => toggle(x, on)}
                    label={<span className="sr-only">{x.title}</span>} />
                  <Poster item={{ poster: x.poster, title: '' }} className="w-9 shrink-0" />
                  <div className="flex min-w-0 flex-1 flex-wrap items-center gap-x-3 gap-y-1">
                    <div className="min-w-0 flex-1 basis-48">
                      <div className="truncate text-sm font-medium text-text">{x.title}{x.year > 0 && <span className="font-normal text-muted"> ({x.year})</span>}</div>
                      <div className="truncate text-xs text-muted">
                        {[name(x.provider_id), x.group, kind === 'series' ? t('admin.pick_seasons', { seasons: x.seasons ?? 0, episodes: x.episodes ?? 0 }) : ''].filter(Boolean).join(' · ')}
                      </div>
                    </div>
                    <div className="flex shrink-0 flex-wrap gap-1">
                      {x.quality && <Badge>{x.quality}</Badge>}
                      {x.language && <Badge>{x.language.toUpperCase()}</Badge>}
                      {x.in_library && <Badge tone="success">{t('admin.pick_in_library')}</Badge>}
                    </div>
                  </div>
                </li>
              ))}
            </ul>
          )}
      </div>
      {found.data && found.data.total > titles.length && <p className="text-xs text-muted">{t('admin.pick_more', { shown: titles.length, total: found.data.total })}</p>}
      <div className="grid items-start gap-4 sm:grid-cols-2">
        <Field label={t('admin.col_category')} hint={cats.data && own.length === 0
          ? <Link to="/categories" className="font-medium text-primary hover:underline">{t('admin.item_category_hint', { type: t(type === 'series' ? 'admin.type_series' : 'admin.type_vod') })}</Link>
          : t('admin.pick_category_hint')}>
          {(id) => <Select id={id} value={category} onChange={(e) => setCategory(Number(e.target.value))}>
            <option value={0} disabled>{t('admin.select')}</option>
            {own.map((c) => <option key={c.id} value={c.id}>{c.name}{c.is_adult ? ' (18+)' : ''}</option>)}
          </Select>}
        </Field>
        <Field label={t('admin.pick_library')} hint={t('admin.pick_library_hint')}>
          {(id) => <Select id={id} value={library} onChange={(e) => setLibrary(Number(e.target.value))}>
            <option value={0}>{t('admin.pick_library_auto')}</option>
            {(libs.data ?? []).filter((l) => l.kind === kind && l.source === 'remote' && !l.adult).map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
          </Select>}
        </Field>
      </div>
    </FormModal>
  );
}
