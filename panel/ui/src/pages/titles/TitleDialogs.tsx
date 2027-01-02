import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { LANGUAGES } from '../../lib/languages';
import { useCategories, useLibraries } from '../../lib/queries';
import type { VODFile } from '../../lib/types';
import { Alert, Badge, Button, Field, FieldError, FormModal, Input, Modal, Select, Skeleton, useToast } from '../../components/ui';
import { ServerPicker, usePickableServers } from '../ServerPicker';

type Kind = 'movie' | 'series';

/** The stream servers a title's links play through; none ticked: Main. */
export function ServersModal({ title, value, onSave, onClose }: { title: string; value: number[]; onSave: (ids: number[]) => Promise<unknown>; onClose: () => void }) {
  const { t } = useI18n();
  const servers = usePickableServers();
  // 0 is Main as the panel itself; ticked it is the same
  const main = servers?.find((s) => s.role === 'main')?.id;
  const [ids, setIds] = useState<number[] | null>(null);
  const shown = ids ?? value.map((id) => (id === 0 ? main ?? 0 : id)).filter((id) => id > 0);
  return (
    <FormModal onClose={onClose} title={t('admin.t_bulk_servers_title')} description={title} onSubmit={() => onSave(shown)} success={false}>
      <Field label={t('admin.sp_label')}>{() => <ServerPicker value={shown} onChange={setIds} titles="only" />}</Field>
    </FormModal>
  );
}

/** Another library of the same kind. */
export function LibraryModal({ kind, title, from, onSave, onClose }: { kind: Kind; title: string; from?: number; onSave: (id: number) => Promise<unknown>; onClose: () => void }) {
  const { t } = useI18n();
  const libs = useLibraries();
  const options = (libs.data ?? []).filter((l) => l.kind === kind && l.id !== from);
  const [id, setId] = useState(0);
  return (
    <FormModal onClose={onClose} title={t('admin.t_bulk_library_title')} description={title} onSubmit={() => onSave(id)} success={false} submitDisabled={!id}>
      <Field label={t('admin.nav_libraries')} hint={t('admin.t_bulk_library_hint')}>
        {(fid) => <Select id={fid} value={id} onChange={(e) => setId(Number(e.target.value))}>
          <option value={0} disabled>{t('admin.select')}</option>
          {options.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
        </Select>}
      </Field>
    </FormModal>
  );
}

export type CategoryMode = 'replace' | 'add' | 'remove' | 'main';
const CATEGORY_MODES: CategoryMode[] = ['add', 'remove', 'replace', 'main'];

/** The categories the apps list the titles in: into one more, out of one, into one alone, or another primary one. */
export function CategoryModal({ kind, title, onSave, onClose }: { kind: Kind; title: string; onSave: (id: number, mode: CategoryMode) => Promise<unknown>; onClose: () => void }) {
  const { t } = useI18n();
  const cats = useCategories();
  const type = kind === 'series' ? 'series' : 'vod';
  const [mode, setMode] = useState<CategoryMode>('add');
  const [id, setId] = useState(0);
  // "no category" is only a replacement: the titles go back to their automatic ones alone
  const none = mode === 'replace';
  return (
    <FormModal onClose={onClose} title={t('admin.t_bulk_category_title')} description={title} onSubmit={() => onSave(id, mode)} success={false} submitDisabled={!id && !none}>
      <Field label={t('admin.t_bulk_category_mode')} hint={mode === 'main' ? t('admin.t_bulk_category_main_hint') : undefined}>
        {(fid) => <Select id={fid} value={mode} onChange={(e) => setMode(e.target.value as CategoryMode)}>
          {CATEGORY_MODES.map((m) => <option key={m} value={m}>{t(`admin.t_bulk_category_${m}`)}</option>)}
        </Select>}
      </Field>
      <Field label={t('admin.col_category')}>
        {(fid) => <Select id={fid} value={id} onChange={(e) => setId(Number(e.target.value))}>
          {none ? <option value={0}>{t('admin.item_category_auto')}</option> : <option value={0} disabled>{t('admin.select')}</option>}
          {(cats.data ?? []).filter((c) => c.category_type === type && !c.auto).map((c) => <option key={c.id} value={c.id}>{c.name}{c.is_adult ? ' (18+)' : ''}</option>)}
        </Select>}
      </Field>
    </FormModal>
  );
}

/** One link of a title: its address and how it is asked for. */
export function EditLinkModal({ file, onDone, onClose }: { file: VODFile; onDone: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const [url, setUrl] = useState(file.source_url ?? '');
  const [ua, setUa] = useState(file.user_agent ?? '');
  const [referer, setReferer] = useState(file.referer ?? '');
  const save = async () => {
    if (!/^https?:\/\/[^/]+/i.test(url.trim())) throw new FieldError('url', t('error.title_bad_url'));
    await api('PATCH', `/api/admin/vod/files/${file.id}`, { source_url: url.trim(), user_agent: ua.trim(), referer: referer.trim() });
    onDone();
  };
  return (
    <FormModal onClose={onClose} title={t('admin.tt_edit_link_title')} description={file.source_name} width={620} onSubmit={save}>
      <Field name="url" label={t('admin.tt_link')} hint={file.provider || file.source_name ? t('admin.tt_link_hint') : undefined} required>
        {(id) => <Input id={id} value={url} onChange={(e) => setUrl(e.target.value)} spellCheck={false} autoComplete="off" className="font-mono" />}
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.tt_ua')} hint={file.provider ? t('admin.tt_ua_hint') : undefined}>{(id) => <Input id={id} value={ua} onChange={(e) => setUa(e.target.value)} spellCheck={false} autoComplete="off" />}</Field>
        <Field label={t('admin.tt_referer')}>{(id) => <Input id={id} value={referer} onChange={(e) => setReferer(e.target.value)} spellCheck={false} autoComplete="off" />}</Field>
      </div>
    </FormModal>
  );
}

interface Languages { languages: { language: string; sources: number; episodes: number; groups: string[]; keep: boolean }[]; unknown: number }
const languageLabel = (code: string) => LANGUAGES.find((l) => l[0] === code)?.[1] ?? code;

/** A title that holds links in several languages: what each has, and a title of its own for each. */
export function SplitModal({ itemId, title, onDone, onClose }: { itemId: number; title: string; onDone: () => void; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const q = useQuery({ queryKey: ['title-languages', itemId], queryFn: () => api<Languages>('GET', `/api/admin/vod/items/${itemId}/languages`), gcTime: 0 });
  const langs = q.data?.languages ?? [];
  const split = async () => {
    const r = await api<{ item_ids: number[] }>('POST', `/api/admin/vod/items/${itemId}/split`);
    toast(t('admin.tt_split_done', { n: r.item_ids.length }));
    onDone();
  };
  const body = (
    <>
      <p className="text-[13px] text-text-2">{t('admin.tt_split_sub')}</p>
      {q.isLoading && <Skeleton className="h-24" />}
      {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      {q.data && langs.length < 2 && <Alert tone="info">{t('admin.tt_split_one')}</Alert>}
      {langs.length > 1 && (
        <ul className="divide-y divide-border rounded-md border border-border">
          {langs.map((l) => (
            <li key={l.language} className="space-y-1 px-3 py-2 text-[13px]">
              <div className="flex flex-wrap items-center gap-2">
                <span className="font-medium">{languageLabel(l.language)}</span>
                <Badge tone={l.keep ? 'neutral' : 'info'}>{t(l.keep ? 'admin.tt_split_keeps' : 'admin.tt_split_new')}</Badge>
                <span className="ml-auto flex gap-3 text-xs text-muted">
                  {l.episodes > 0 && <span>{t('admin.tt_split_episodes', { n: l.episodes })}</span>}
                  <span>{t('admin.tt_split_links', { n: l.sources })}</span>
                </span>
              </div>
              {l.groups.length > 0 && <p className="truncate text-xs text-muted" title={l.groups.join('\n')}>{l.groups.join(' · ')}</p>}
            </li>
          ))}
        </ul>
      )}
      {langs.length > 1 && q.data!.unknown > 0 && <p className="text-xs text-muted">{t('admin.tt_split_unknown', { n: q.data!.unknown })}</p>}
    </>
  );
  if (langs.length < 2) {
    return <Modal open onClose={onClose} title={t('admin.tt_split_title')} description={title} footer={<Button onClick={onClose}>{t('admin.close')}</Button>}>{body}</Modal>;
  }
  return <FormModal onClose={onClose} title={t('admin.tt_split_title')} description={title} onSubmit={split} submitLabel={t('admin.tt_split_go')} success={false}>{body}</FormModal>;
}
