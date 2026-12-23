import { useState } from 'react';
import { useMutation, useQueryClient } from '@tanstack/react-query';
import { BookOpen, Eye, MonitorSmartphone, Pencil, Plus, ThumbsDown, ThumbsUp, Trash2 } from 'lucide-react';
import { api } from '../../lib/api';
import { useI18n } from '../../lib/i18n';
import { useAuth } from '../../lib/auth';
import { Markdown } from '../../lib/markdown';
import { useKB, useTicketMeta, type KBArticle } from '../../lib/tickets';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, Checkbox, EmptyState, Field, Input, NumberInput, SearchInput, Segmented, Select, Skeleton, Textarea, useDeleteAction, useToast,
} from '../../components/ui';

/** Knowledge base: articles and device guides customers find before they write (the team edits). */
export function KnowledgeBaseView() {
  const { t } = useI18n();
  const { isStaff, canWrite } = useAuth();
  const [q, setQ] = useState('');
  const list = useKB(q);
  const meta = useTicketMeta().data;
  const [edit, setEdit] = useState<Partial<KBArticle> | null>(null);
  const [read, setRead] = useState<KBArticle | null>(null);
  const qc = useQueryClient();
  const deleteWith = useDeleteAction();
  const del = useMutation({ mutationFn: (id: number) => api('DELETE', `/api/admin/tickets/kb/${id}`), onSuccess: () => qc.invalidateQueries({ queryKey: ['ticket-kb'] }) });
  const team = isStaff && canWrite;
  const cat = (id: number | null) => meta?.categories.find((c) => c.id === id)?.name;
  if (edit) return <KBEditor a={edit} onDone={() => setEdit(null)} />;
  if (read) {
    return (
      <Card>
        <CardHeader icon={read.kind === 'guide' ? <MonitorSmartphone /> : <BookOpen />} title={read.title}
          actions={<Button size="sm" onClick={() => setRead(null)}>{t('admin.back')}</Button>} />
        <CardBody><Markdown text={read.body} /></CardBody>
      </Card>
    );
  }
  return (
    <div className="space-y-4">
      <div className="flex flex-wrap items-center gap-3">
        <p className="min-w-0 flex-1 text-[13px] text-text-2">{t('admin.kb_sub')}</p>
        <SearchInput value={q} onChange={setQ} placeholder={t('admin.kb_search')} />
        {team && <Button variant="primary" icon={<Plus />} onClick={() => setEdit({ kind: 'article', title: '', body: '', audience: 'all', published: true, sort: 100, translations: {} })}>{t('admin.kb_new')}</Button>}
      </div>
      {list.isError && <Alert tone="danger">{(list.error as Error).message}</Alert>}
      {list.isLoading && <Skeleton className="h-40" />}
      {list.data && list.data.length === 0 && <Card><EmptyState icon={<BookOpen />} title={t('admin.kb_empty')} /></Card>}
      <div className="grid gap-3 md:grid-cols-2">
        {(list.data ?? []).map((a) => (
          <Card key={a.id}>
            <CardBody className="space-y-2">
              <div className="flex items-start gap-2">
                {a.kind === 'guide' ? <MonitorSmartphone className="mt-0.5 size-4 shrink-0 text-muted" /> : <BookOpen className="mt-0.5 size-4 shrink-0 text-muted" />}
                <button type="button" className="min-w-0 flex-1 text-left font-medium text-text hover:text-primary" onClick={() => setRead(a)}>{a.title}</button>
                {team && (
                  <>
                    <Button size="icon-sm" variant="ghost" icon={<Pencil />} aria-label={t('admin.edit')} onClick={() => setEdit(a)} />
                    <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.delete')}
                      onClick={() => deleteWith({ title: t('admin.kb_delete'), description: a.title, action: () => del.mutateAsync(a.id) })} />
                  </>
                )}
              </div>
              <div className="flex flex-wrap items-center gap-1.5 text-xs text-muted">
                <Badge>{t(`admin.kb_kind_${a.kind}`)}</Badge>
                {cat(a.category_id) && <Badge tone="info">{cat(a.category_id)}</Badge>}
                {a.audience !== 'all' && <Badge>{t(`admin.tk_audience_${a.audience}`)}</Badge>}
                {!a.published && <Badge tone="warning">{t('admin.kb_draft')}</Badge>}
                {a.translations?.tr?.title && <Badge>TR</Badge>}
                <span className="ml-auto inline-flex items-center gap-2">
                  <span className="inline-flex items-center gap-0.5"><Eye className="size-3.5" />{a.views}</span>
                  <span className="inline-flex items-center gap-0.5"><ThumbsUp className="size-3.5" />{a.helpful_yes}</span>
                  <span className="inline-flex items-center gap-0.5"><ThumbsDown className="size-3.5" />{a.helpful_no}</span>
                </span>
              </div>
            </CardBody>
          </Card>
        ))}
      </div>
    </div>
  );
}

function KBEditor({ a, onDone }: { a: Partial<KBArticle>; onDone: () => void }) {
  const { t } = useI18n();
  const meta = useTicketMeta().data;
  const qc = useQueryClient();
  const toast = useToast();
  const [v, setV] = useState(a);
  const [langTab, setLangTab] = useState<'en' | 'tr'>('en');
  const [preview, setPreview] = useState(false);
  const save = useMutation({
    mutationFn: () => api<KBArticle>(v.id ? 'PUT' : 'POST', `/api/admin/tickets/kb${v.id ? `/${v.id}` : ''}`, {
      kind: v.kind, title: v.title, body: v.body, translations: v.translations ?? {}, category_id: v.category_id ?? null,
      audience: v.audience, device: v.device ?? '', published: !!v.published, sort: v.sort ?? 0,
    }),
    onSuccess: () => { qc.invalidateQueries({ queryKey: ['ticket-kb'] }); toast(t('admin.saved')); onDone(); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const title = langTab === 'en' ? v.title ?? '' : v.translations?.tr?.title ?? '';
  const body = langTab === 'en' ? v.body ?? '' : v.translations?.tr?.body ?? '';
  const setText = (k: 'title' | 'body', val: string) => langTab === 'en' ? setV({ ...v, [k]: val }) : setV({ ...v, translations: { ...v.translations, tr: { ...v.translations?.tr, [k]: val } } });
  return (
    <Card>
      <CardHeader icon={<BookOpen />} title={v.id ? t('admin.kb_edit') : t('admin.kb_new')}
        actions={<Segmented size="sm" value={langTab} onChange={setLangTab} options={[{ value: 'en', label: 'English' }, { value: 'tr', label: 'Türkçe' }]} />} />
      <CardBody className="space-y-4">
        <div className="grid gap-3 sm:grid-cols-4">
          <Field label={t('admin.kb_kind')}>
            {(id) => (
              <Select id={id} value={v.kind} onChange={(e) => setV({ ...v, kind: e.target.value as KBArticle['kind'] })}>
                <option value="article">{t('admin.kb_kind_article')}</option><option value="guide">{t('admin.kb_kind_guide')}</option>
              </Select>
            )}
          </Field>
          <Field label={t('admin.tk_category')}>
            {(id) => (
              <Select id={id} value={v.category_id ?? ''} onChange={(e) => setV({ ...v, category_id: Number(e.target.value) || null })}>
                <option value="">—</option>
                {(meta?.categories ?? []).map((c) => <option key={c.id} value={c.id}>{c.name}</option>)}
              </Select>
            )}
          </Field>
          <Field label={t('admin.tk_category_audience')}>
            {(id) => (
              <Select id={id} value={v.audience} onChange={(e) => setV({ ...v, audience: e.target.value as KBArticle['audience'] })}>
                {(['all', 'customer', 'reseller'] as const).map((x) => <option key={x} value={x}>{t(`admin.tk_audience_${x}`)}</option>)}
              </Select>
            )}
          </Field>
          <Field label={t('admin.tk_category_sort')}>{(id) => <NumberInput id={id} value={v.sort ?? 0} onChange={(n) => setV({ ...v, sort: n })} />}</Field>
        </div>
        <Field label={t('admin.kb_title')} required={langTab === 'en'}>{(id) => <Input id={id} value={title} maxLength={200} onChange={(e) => setText('title', e.target.value)} />}</Field>
        <div className="space-y-1.5">
          <div className="flex items-center justify-between text-[13px] font-medium text-text-2">
            {t('admin.kb_body')}
            <button type="button" className="font-normal text-primary" onClick={() => setPreview(!preview)}>{t(preview ? 'admin.kb_write' : 'admin.kb_preview')}</button>
          </div>
          {preview ? <div className="rounded-md border border-border p-4"><Markdown text={body || '—'} /></div>
            : <Textarea rows={14} value={body} onChange={(e) => setText('body', e.target.value)} className="font-mono text-[13px]" />}
          <p className="text-xs text-muted">{t(v.kind === 'guide' ? 'admin.kb_hint_guide' : 'admin.kb_hint')}</p>
        </div>
        <Checkbox checked={!!v.published} onChange={(x) => setV({ ...v, published: x })} label={t('admin.kb_published')} />
        <div className="flex justify-end gap-2">
          <Button onClick={onDone}>{t('admin.cancel')}</Button>
          <Button variant="primary" loading={save.isPending} disabled={!v.title?.trim() || !v.body?.trim()} onClick={() => save.mutate()}>{t('admin.save')}</Button>
        </div>
      </CardBody>
    </Card>
  );
}
