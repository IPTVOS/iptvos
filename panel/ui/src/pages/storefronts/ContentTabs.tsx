import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, Eye, EyeOff, Newspaper, Plus, Reply, Save, Sparkles, Star, Trash2 } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { fmtDate } from '../../lib/format';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, Input, Segmented, Select, Skeleton, Textarea, cn, useAskLeave, useDeleteAction, useLeaveGuard, useToast, useToastError, type Tone,
} from '../../components/ui';
import { sfApi, type PostInput, type PostKind, type StorefrontPost, type StorefrontReview } from './api';
import { AssetField, POST_KINDS, RichText, type EditorApi } from './shared';

// Posts (blog, news, offers, help articles) and the reviews of buyers.

const slugify = (s: string) => s.toLowerCase().replace(/ß/g, 'ss').replace(/ı/g, 'i').normalize('NFD').replace(/[̀-ͯ]/g, '')
  .replace(/[^a-z0-9]+/g, '-').replace(/^-+|-+$/g, '').slice(0, 60);
/** An ISO time as the value of a datetime-local input (local time), and back. */
const toLocal = (iso: string | null) => {
  if (!iso) return '';
  const d = new Date(iso);
  return new Date(d.getTime() - d.getTimezoneOffset() * 60000).toISOString().slice(0, 16);
};

export function PostsTab({ ed }: { ed: EditorApi }) {
  const { t, lang, languageName } = useI18n();
  const id = ed.sf.id;
  const q = useQuery({ queryKey: ['storefront-posts', id], queryFn: () => sfApi.posts(id) });
  const [editing, setEditing] = useState<StorefrontPost | 'new' | null>(null);
  const [kind, setKind] = useState<'all' | PostKind>('all');
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const [adding, setAdding] = useState(false);
  const addSample = async () => {
    setAdding(true);
    try {
      const saved = await sfApi.samplePost(id);
      qc.invalidateQueries({ queryKey: ['storefront-posts', id] });
      toast(t('admin.sf_sample_post_added', { name: saved[0]?.title ?? '' }));
    } catch (e) { toastError(e); } finally { setAdding(false); }
  };
  if (editing) return <PostEditor key={editing === 'new' ? 0 : editing.id} ed={ed} post={editing === 'new' ? null : editing} onClose={() => setEditing(null)} />;
  const rows = (q.data ?? []).filter((p) => kind === 'all' || p.kind === kind);
  return (
    <Card>
      <CardHeader icon={<Newspaper />} title={t('admin.sf_posts_title')} description={t('admin.sf_posts_sub')}
        actions={!ed.ro && (
          <div className="flex flex-wrap gap-2">
            <Button size="sm" icon={<Sparkles />} loading={adding} title={t('admin.sf_sample_post_hint')} onClick={addSample}>{t('admin.sf_sample_post')}</Button>
            <Button size="sm" variant="primary" icon={<Plus />} onClick={() => setEditing('new')}>{t('admin.sf_post_new')}</Button>
          </div>
        )} />
      {(q.data?.length ?? 0) > 0 && (
        <CardBody className="border-b border-border py-3">
          <Segmented size="sm" value={kind} onChange={setKind} options={[{ value: 'all' as const, label: t('admin.all') }, ...POST_KINDS.map((k) => ({ value: k, label: t(`admin.sf_post_kind_${k}`) }))]} />
        </CardBody>
      )}
      {q.isError && <CardBody><Alert tone="danger">{(q.error as Error).message}</Alert></CardBody>}
      {q.isLoading && <CardBody><Skeleton className="h-32" /></CardBody>}
      {q.data && rows.length === 0 && <EmptyState icon={<Newspaper />} title={t('admin.sf_posts_empty')} description={t('admin.sf_posts_empty_desc')} />}
      <ul className="divide-y divide-border">
        {rows.map((p) => (
          <li key={p.id}>
            <button type="button" onClick={() => setEditing(p)} className="flex w-full flex-wrap items-center gap-x-3 gap-y-1 px-5 py-3 text-left hover:bg-surface-2">
              {p.cover ? <img src={p.cover} alt="" className="h-10 w-16 shrink-0 rounded object-cover" /> : <span className="grid h-10 w-16 shrink-0 place-items-center rounded bg-surface-3 text-muted"><Newspaper className="size-4" /></span>}
              <span className="min-w-40 flex-1">
                <span className="block truncate text-sm font-medium text-text">{p.title || p.slug}</span>
                <span className="block truncate text-xs text-muted">{t(`admin.sf_post_kind_${p.kind}`)} · {languageName(p.lang)} · {fmtDate(p.published_at ?? p.created_at, lang)}</span>
              </span>
              {p.sample && <span title={t('admin.sf_demo_post_hint')}><Badge tone="warning">{t('admin.sf_demo')}</Badge></span>}
              <Badge tone={p.status === 'published' ? 'success' : 'warning'} dot>{t(`admin.sf_status_${p.status}`)}</Badge>
            </button>
          </li>
        ))}
      </ul>
    </Card>
  );
}

function PostEditor({ ed, post, onClose }: { ed: EditorApi; post: StorefrontPost | null; onClose: () => void }) {
  const { t, languageName } = useI18n();
  const id = ed.sf.id;
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const del = useDeleteAction();
  const blank: PostInput = { kind: 'blog', slug: '', lang: ed.sf.default_lang, title: '', summary: '', body: '', cover: '', status: 'draft', published_at: null };
  const [f, setF] = useState<PostInput>(post ? { kind: post.kind, slug: post.slug, lang: post.lang, title: post.title, summary: post.summary, body: post.body, cover: post.cover, status: post.status, published_at: post.published_at } : blank);
  const [autoSlug, setAutoSlug] = useState(!post);
  const [busy, setBusy] = useState(false);
  const [dirty, setDirty] = useState(false);
  useLeaveGuard(dirty, { search: true });
  const ask = useAskLeave();
  const close = async () => { if (!dirty || await ask()) onClose(); };
  // the list comes without the texts: the post itself brings its body
  const full = useQuery({ queryKey: ['storefront-post', id, post?.id], queryFn: () => sfApi.post(id, post!.id), enabled: !!post && !post.body, retry: false });
  useEffect(() => { if (full.data && !dirty) setF((x) => ({ ...x, body: full.data.body ?? '' })); }, [full.data]); // eslint-disable-line react-hooks/exhaustive-deps
  const set = (p: Partial<PostInput>) => { setF((x) => ({ ...x, ...p })); setDirty(true); };
  const slugOk = /^[a-z0-9-]{1,60}$/.test(f.slug);
  const loading = !!post && !post.body && full.isLoading;

  const save = async () => {
    setBusy(true);
    try {
      const v = { ...f, title: f.title.trim(), summary: f.summary.trim(), published_at: f.status === 'published' ? f.published_at ?? new Date().toISOString() : f.published_at };
      if (post) await sfApi.savePost(id, post.id, v); else await sfApi.createPost(id, v);
      qc.invalidateQueries({ queryKey: ['storefront-posts', id] });
      qc.removeQueries({ queryKey: ['storefront-post', id] });
      toast(t('admin.saved'));
      onClose();
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };

  return (
    <form onSubmit={(e) => { e.preventDefault(); if (f.title.trim() && slugOk) save(); }}>
      <Card>
        <CardHeader icon={<Newspaper />} title={post ? t('admin.sf_post_edit') : t('admin.sf_post_new')}
          actions={<Button size="sm" variant="ghost" icon={<ArrowLeft />} onClick={close}>{t('admin.sf_posts_back')}</Button>} />
        <CardBody className="space-y-5">
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('admin.sf_post_kind')}>{(fid) => <Select id={fid} disabled={ed.ro} value={f.kind} onChange={(e) => set({ kind: e.target.value as PostKind })}>{POST_KINDS.map((k) => <option key={k} value={k}>{t(`admin.sf_post_kind_${k}`)}</option>)}</Select>}</Field>
            <Field label={t('admin.f_language')}>{(fid) => <Select id={fid} disabled={ed.ro} value={f.lang} onChange={(e) => set({ lang: e.target.value })}>{[...new Set([...ed.sf.langs, f.lang])].map((l) => <option key={l} value={l}>{languageName(l)}</option>)}</Select>}</Field>
            <div className="space-y-1.5">
              <p className="text-[13px] font-medium text-text-2">{t('admin.status')}</p>
              <Segmented value={f.status} onChange={(v) => !ed.ro && set({ status: v })} options={[{ value: 'draft' as const, label: t('admin.sf_status_draft') }, { value: 'published' as const, label: t('admin.sf_status_published') }]} />
            </div>
          </div>
          <Field label={t('admin.sf_post_title')} required>{(fid) => <Input id={fid} disabled={ed.ro} value={f.title} maxLength={160} onChange={(e) => set(autoSlug ? { title: e.target.value, slug: slugify(e.target.value) } : { title: e.target.value })} />}</Field>
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.col_slug')} hint={t('admin.sf_post_slug_hint')} error={f.slug && !slugOk ? t('admin.sf_page_path_bad') : null} required>
              {(fid) => <Input id={fid} disabled={ed.ro} value={f.slug} maxLength={60} autoCapitalize="none" spellCheck={false} className="font-mono" onChange={(e) => { setAutoSlug(false); set({ slug: e.target.value.toLowerCase() }); }} />}
            </Field>
            <Field label={t('admin.sf_post_date')} hint={t('admin.sf_post_date_hint')}>
              {(fid) => <Input id={fid} type="datetime-local" disabled={ed.ro} value={toLocal(f.published_at)} onChange={(e) => set({ published_at: e.target.value ? new Date(e.target.value).toISOString() : null })} />}
            </Field>
          </div>
          <Field label={t('admin.sf_post_summary')} hint={t('admin.sf_post_summary_hint')}>{(fid) => <Textarea id={fid} rows={2} disabled={ed.ro} value={f.summary} maxLength={300} onChange={(e) => set({ summary: e.target.value })} />}</Field>
          <AssetField sfID={id} theme={ed.sf.theme_id} kind="post" label={t('admin.sf_post_cover')} value={f.cover} onChange={(v) => set({ cover: v })} disabled={ed.ro} />
          <div className="space-y-1.5">
            <p className="text-[13px] font-medium text-text-2">{t('admin.sf_post_body')}</p>
            {loading ? <Skeleton className="h-64" />
              : ed.ro ? <div className="rounded-md border border-border p-3 text-sm" dangerouslySetInnerHTML={{ __html: f.body }} />
                : <RichText value={f.body} onChange={(v) => set({ body: v })} />}
            {full.isError && <p className="text-xs text-danger">{t('admin.sf_post_body_failed')}</p>}
          </div>
        </CardBody>
        {!ed.ro && (
          <div className="flex flex-wrap items-center gap-2 border-t border-border px-5 py-3">
            {dirty && <Badge tone="warning" dot>{t('admin.unsaved_changes')}</Badge>}
            <span className="flex-1" />
            {post && <Button variant="danger-ghost" icon={<Trash2 />} onClick={() => del({
              title: t('admin.sf_post_delete', { name: post.title || post.slug }),
              action: async () => { await sfApi.deletePost(id, post.id); qc.invalidateQueries({ queryKey: ['storefront-posts', id] }); onClose(); },
            })}>{t('admin.delete')}</Button>}
            <Button onClick={close}>{t('admin.cancel')}</Button>
            <Button type="submit" variant="primary" icon={<Save />} loading={busy} disabled={!f.title.trim() || !slugOk || loading || full.isError}>{t('admin.save')}</Button>
          </div>
        )}
      </Card>
    </form>
  );
}

const reviewTone: Record<StorefrontReview['status'], Tone> = { invited: 'neutral', pending: 'warning', published: 'success', hidden: 'neutral' };

function Stars({ n }: { n: number | null }) {
  const { t } = useI18n();
  if (!n) return null;
  return (
    <span className="inline-flex items-center gap-0.5" role="img" aria-label={t('admin.sf_review_stars', { n })}>
      {[1, 2, 3, 4, 5].map((i) => <Star key={i} className={cn('size-3.5', i <= n ? 'fill-warning text-warning' : 'text-border-strong')} />)}
    </span>
  );
}

export function ReviewsTab({ ed }: { ed: EditorApi }) {
  const { t } = useI18n();
  const id = ed.sf.id;
  const q = useQuery({ queryKey: ['storefront-reviews', id], queryFn: () => sfApi.reviews(id) });
  const [show, setShow] = useState<'all' | 'pending' | 'published' | 'hidden'>('all');
  const all = q.data ?? [];
  const written = all.filter((r) => r.status !== 'invited');
  const invited = all.length - written.length;
  const rows = written.filter((r) => show === 'all' || r.status === show);
  const count = (s: string) => written.filter((r) => r.status === s).length;
  return (
    <div className="space-y-5">
      <Alert tone="info" title={t('admin.sf_reviews_rule_title')}>
        {t('admin.sf_reviews_rule')}
        {!ed.sf.options?.reviews && <> {t('admin.sf_reviews_off')} <button type="button" className="font-medium text-primary underline" onClick={() => ed.jump({ tab: 'options' })}>{t('admin.sf_tab_options')}</button></>}
      </Alert>
      <Card>
        <CardHeader icon={<Star />} title={t('admin.sf_reviews_title')} description={invited > 0 ? t('admin.sf_reviews_invited', { n: invited }) : t('admin.sf_reviews_sub')} />
        {written.length > 0 && (
          <CardBody className="border-b border-border py-3">
            <Segmented size="sm" value={show} onChange={setShow} options={[
              { value: 'all' as const, label: t('admin.all'), count: written.length }, { value: 'pending' as const, label: t('admin.sf_review_status_pending'), count: count('pending') },
              { value: 'published' as const, label: t('admin.sf_review_status_published'), count: count('published') }, { value: 'hidden' as const, label: t('admin.sf_review_status_hidden'), count: count('hidden') },
            ]} />
          </CardBody>
        )}
        {q.isError && <CardBody><Alert tone="danger">{(q.error as Error).message}</Alert></CardBody>}
        {q.isLoading && <CardBody><Skeleton className="h-32" /></CardBody>}
        {q.data && rows.length === 0 && <EmptyState icon={<Star />} title={t('admin.sf_reviews_empty')} description={t('admin.sf_reviews_empty_desc')} />}
        <ul className="divide-y divide-border">{rows.map((r) => <ReviewRow key={r.id} r={r} ed={ed} />)}</ul>
      </Card>
    </div>
  );
}

function ReviewRow({ r, ed }: { r: StorefrontReview; ed: EditorApi }) {
  const { t, lang, languageName } = useI18n();
  const id = ed.sf.id;
  const qc = useQueryClient();
  const toastError = useToastError();
  const toast = useToast();
  const del = useDeleteAction();
  const [reply, setReply] = useState(r.reply ?? '');
  const [replying, setReplying] = useState(false);
  const [busy, setBusy] = useState(false);
  const refresh = () => qc.invalidateQueries({ queryKey: ['storefront-reviews', id] });
  const moderate = async (status: 'published' | 'hidden', withReply?: boolean) => {
    setBusy(true);
    try {
      await sfApi.moderateReview(id, r.id, withReply ? { status, reply: reply.trim() } : { status });
      await refresh();
      if (withReply) { setReplying(false); toast(t('admin.saved')); }
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  return (
    <li className="space-y-2 px-5 py-4">
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1">
        <Stars n={r.stars} />
        <span className="text-sm font-medium text-text">{r.name || t('admin.sf_review_anonymous')}</span>
        <span className="text-xs text-muted">{fmtDate(r.written_at ?? r.invited_at, lang)} · {languageName(r.lang || ed.sf.default_lang)}{r.email ? ` · ${r.email}` : ''}</span>
        {r.sample && <span title={t('admin.sf_demo_review_hint')} className="ml-auto"><Badge tone="warning">{t('admin.sf_demo')}</Badge></span>}
        <Badge tone={reviewTone[r.status]} dot className={r.sample ? undefined : 'ml-auto'}>{t(`admin.sf_review_status_${r.status}`)}</Badge>
      </div>
      {r.body && <p className="text-sm whitespace-pre-line text-text-2">{r.body}</p>}
      {r.reply && !replying && <p className="rounded-md border-l-2 border-primary bg-surface-2 px-3 py-2 text-[13px] text-text-2"><span className="font-medium text-text">{t('admin.sf_review_your_reply')}</span> {r.reply}</p>}
      {replying && (
        <div className="space-y-2">
          <Textarea rows={3} value={reply} maxLength={2000} aria-label={t('admin.sf_review_reply')} placeholder={t('admin.sf_review_reply_placeholder')} onChange={(e) => setReply(e.target.value)} />
          <div className="flex flex-wrap gap-2">
            <Button size="sm" variant="primary" loading={busy} onClick={() => moderate(r.status === 'hidden' ? 'hidden' : 'published', true)}>{t(r.status === 'pending' ? 'admin.sf_review_reply_publish' : 'admin.sf_review_reply_save')}</Button>
            <Button size="sm" onClick={() => { setReplying(false); setReply(r.reply ?? ''); }}>{t('admin.cancel')}</Button>
          </div>
        </div>
      )}
      {!ed.ro && !replying && (
        <div className="flex flex-wrap gap-1">
          {r.status !== 'published' && <Button size="sm" icon={<Eye />} loading={busy} onClick={() => moderate('published')}>{t('admin.sf_review_publish')}</Button>}
          {r.status !== 'hidden' && <Button size="sm" variant="ghost" icon={<EyeOff />} disabled={busy} onClick={() => moderate('hidden')}>{t('admin.sf_review_hide')}</Button>}
          <Button size="sm" variant="ghost" icon={<Reply />} onClick={() => setReplying(true)}>{t('admin.sf_review_reply')}</Button>
          <Button size="sm" variant="danger-ghost" icon={<Trash2 />} onClick={() => del({ title: t('admin.sf_review_delete'), description: t('admin.sf_review_delete_desc'), action: () => sfApi.deleteReview(id, r.id).then(refresh) })}>{t('admin.delete')}</Button>
        </div>
      )}
    </li>
  );
}
