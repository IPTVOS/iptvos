import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Languages as LanguagesIcon, Link2, RotateCcw, Star, Unlink } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import type { Title, TitleVersion, TitleWork, VODItem } from '../../lib/types';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, Menu, Modal, SearchInput, Skeleton, useConfirmAction, useToast } from '../../components/ui';
import { Poster, resLabel } from '../vod/Poster';

const pathOf = (kind: 'movie' | 'series', id: number) => `/${kind === 'movie' ? 'movies' : 'series'}/${id}`;

/** What a version is in: the audio languages of its file when it holds several, else the title's language. */
function VersionLanguages({ v }: { v: TitleVersion }) {
  const { t, languageName } = useI18n();
  const audio = v.audio_langs ?? [];
  const codes = audio.length > 1 ? audio : v.language ? [v.language] : audio;
  if (codes.length === 0) return <Badge tone="warning">{t('admin.tv_language_unknown')}</Badge>;
  return <>{[...new Set(codes.map((c) => c.split('-')[0]))].map((c) => <Badge key={c} tone="info">{languageName(c)}</Badge>)}</>;
}

/** The same film or series as other titles of the panel: its versions, and the decisions by hand. */
export function TitleVersions({ item, canWrite, onChanged }: { item: VODItem; canWrite: boolean; onChanged: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirmAction();
  const [pick, setPick] = useState(false);
  const q = useQuery({ queryKey: ['title-work', item.id], queryFn: () => api<TitleWork>('GET', `/api/admin/titles/${item.id}/work`), retry: false });
  const done = (w: TitleWork) => { qc.setQueryData(['title-work', item.id], w); void qc.invalidateQueries({ queryKey: ['title-work'] }); onChanged(); };
  const others = (q.data?.versions ?? []).filter((v) => v.id !== item.id);
  const separate = () => void confirm({ title: t('admin.tv_separate_title'), description: t('admin.tv_separate_desc'), confirmLabel: t('admin.tv_separate'), success: t('admin.saved'),
    action: async () => done(await api<TitleWork>('DELETE', `/api/admin/titles/${item.id}/work`)) });
  const auto = () => void confirm({ title: t('admin.tv_auto_title'), description: t('admin.tv_auto_desc'), confirmLabel: t('admin.tv_auto'), success: t('admin.saved'),
    action: async () => done(await api<TitleWork>('POST', `/api/admin/titles/${item.id}/work/auto`)) });
  const main = (v: TitleVersion) => void api<TitleWork>('PUT', `/api/admin/titles/${v.id}/work/primary`)
    .then((w) => { toast(t('admin.saved')); done(w); void qc.invalidateQueries({ queryKey: ['title-work', item.id] }); }, (e) => toast((e as Error).message, 'error'));
  return (
    <Card>
      <CardHeader icon={<LanguagesIcon />} title={t('admin.tv_title')} description={t('admin.tv_sub')} />
      <CardBody className="space-y-3 text-[13px]">
        {q.isLoading && <Skeleton className="h-16" />}
        {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
        {q.data && others.length === 0 && <p className="text-muted">{t(q.data.hand === 'separate' ? 'admin.tv_separated' : q.data.hand === 'undone' ? 'admin.tv_undone' : 'admin.tv_none')}</p>}
        {q.data && others.length > 0 && (
          <ul className="divide-y divide-border rounded-md border border-border">
            {q.data.versions.map((v) => (
              <li key={v.id} className="flex items-start gap-2 px-3 py-2">
                <div className="min-w-0 flex-1 space-y-1">
                  <div className="min-w-0 break-words">
                    {v.id === item.id ? <span className="font-medium text-text">{v.title}</span>
                      : <Link to={pathOf(item.kind, v.id)} className="font-medium text-primary hover:underline">{v.title}</Link>}
                    <span className="text-muted"> · {v.library}</span>
                  </div>
                  <div className="flex flex-wrap items-center gap-1.5">
                    <VersionLanguages v={v} />
                    {resLabel(v.resolution) && <Badge>{resLabel(v.resolution)}{v.hdr ? ' HDR' : ''}</Badge>}
                    {item.kind === 'series' && <Badge>{t('admin.n_episodes', { n: v.episodes })}</Badge>}
                    {v.primary && <span title={t('admin.tv_main_hint')}><Badge tone="success">{t('admin.tv_main')}</Badge></span>}
                    {v.id === item.id && <Badge>{t('admin.tv_this')}</Badge>}
                    {v.hand === 'joined' && <span title={t('admin.tv_by_hand_hint')}><Badge>{t('admin.tv_by_hand')}</Badge></span>}
                  </div>
                </div>
                {canWrite && !v.primary && <Menu label={t('admin.actions')} items={[{ label: t('admin.tv_make_main'), icon: <Star />, onSelect: () => main(v) }]} />}
              </li>
            ))}
          </ul>
        )}
        {canWrite && q.data && (
          <div className="flex flex-wrap gap-2">
            <Button icon={<Link2 />} onClick={() => setPick(true)}>{t('admin.tv_same_as')}</Button>
            {others.length > 0 && <Button icon={<Unlink />} onClick={separate}>{t('admin.tv_separate')}</Button>}
            {q.data.hand !== '' && <Button icon={<RotateCcw />} onClick={auto}>{t('admin.tv_auto')}</Button>}
          </div>
        )}
      </CardBody>
      {pick && <SameTitleModal item={item} skip={(q.data?.versions ?? []).map((v) => v.id)} onClose={() => setPick(false)} onDone={(w) => { setPick(false); toast(t('admin.saved')); done(w); }} />}
    </Card>
  );
}

/** Same title as…: another title of the same kind, found by its name. */
function SameTitleModal({ item, skip, onClose, onDone }: { item: VODItem; skip: number[]; onClose: () => void; onDone: (w: TitleWork) => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const [q, setQ] = useState(item.title);
  const [debounced, setDebounced] = useState(item.title);
  const [busy, setBusy] = useState(0);
  useEffect(() => { const h = setTimeout(() => setDebounced(q.trim()), 300); return () => clearTimeout(h); }, [q]);
  const search = useQuery({
    queryKey: ['title-same-as', item.kind, debounced], enabled: debounced.length > 1,
    queryFn: () => api<{ titles: Title[] }>('GET', `/api/admin/titles?${new URLSearchParams({ kind: item.kind, q: debounced, source: 'library', per_page: '24' })}`),
  });
  const hits = (search.data?.titles ?? []).filter((h) => h.item_id && h.item_id !== item.id && !skip.includes(h.item_id));
  const choose = async (other: number) => {
    setBusy(other);
    try { onDone(await api<TitleWork>('POST', `/api/admin/titles/${item.id}/work`, { same_as: other })); } catch (e) { toast((e as Error).message, 'error'); setBusy(0); }
  };
  return (
    <Modal open onClose={onClose} width={620} title={t('admin.tv_same_as_title')} description={t('admin.tv_same_as_sub', { name: item.title })} footer={<Button onClick={onClose}>{t('admin.cancel')}</Button>}>
      <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="w-full" />
      {search.isError && <Alert tone="danger">{(search.error as Error).message}</Alert>}
      {search.isLoading && <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-20" />)}</div>}
      {search.data && hits.length === 0 && <EmptyState title={t('admin.no_results')} />}
      <div className="space-y-2">
        {hits.map((h) => (
          <button key={h.key} type="button" onClick={() => void choose(h.item_id!)} disabled={busy > 0}
            className="flex w-full gap-3 rounded-lg border border-border p-2 text-left hover:bg-surface-2 disabled:opacity-60">
            <Poster item={{ poster: h.poster, title: h.title }} className="w-14 shrink-0" />
            <div className="min-w-0">
              <div className="font-medium break-words">{h.title} {h.year && <span className="text-muted">({h.year})</span>}</div>
              <div className="text-xs text-muted">{h.library_name}{h.tmdb_id > 0 && ` · TMDB ${h.tmdb_id}`}</div>
              {resLabel(h.max_resolution) && <div className="mt-1"><Badge>{resLabel(h.max_resolution)}</Badge></div>}
            </div>
          </button>
        ))}
      </div>
    </Modal>
  );
}
