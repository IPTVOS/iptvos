import { useEffect, useState } from 'react';
import { Link, useParams, useSearchParams } from 'react-router';
import { keepPreviousData, useMutation, useQuery } from '@tanstack/react-query';
import { AlertTriangle, ArrowLeft, BookOpen, ChevronRight, MonitorSmartphone, Search, ThumbsDown, ThumbsUp } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { Markdown } from '../lib/markdown';
import { Alert, Button, Card, CardBody, EmptyState, Input, Skeleton, buttonClass, cn, useToast } from '../components/ui';
import { Frame, WithSession } from './AccountPage';

export interface HelpItem { id: number; kind: 'article' | 'guide'; title: string; body?: string; excerpt: string; category_id: number | null; device: string }
export interface AccIncident { id: number; title: string; message: string; streams: { id: number; name: string }[]; since: string; severity?: 'minor' | 'warning' | 'critical'; auto?: boolean }

export const useHelp = (q: string, category?: number | null, limit?: number) => useQuery({
  queryKey: ['acc-help', q, category ?? null, limit ?? 0],
  queryFn: () => api<HelpItem[]>('GET', `/api/account/help?q=${encodeURIComponent(q)}${category ? `&category=${category}` : ''}${limit ? `&limit=${limit}` : ''}`),
  placeholderData: keepPreviousData, // the old list stays while the next search loads
});

/** The value once it stopped changing for `ms` (search while typing without a request per keystroke). */
function useDebounced<T>(value: T, ms = 250): T {
  const [v, setV] = useState(value);
  useEffect(() => { const id = setTimeout(() => setV(value), ms); return () => clearTimeout(id); }, [value, ms]);
  return v;
}
export const useAccIncidents = () => useQuery({ queryKey: ['acc-incidents'], queryFn: () => api<AccIncident[]>('GET', '/api/account/incidents'), refetchInterval: 60_000 });

/** Known problems on the customer's channels: shown on top of support pages. */
export function IncidentBanner({ only }: { only?: number | null }) {
  const { t, lang } = useI18n();
  const list = (useAccIncidents().data ?? []).filter((i) => !only || i.streams.some((s) => s.id === only));
  if (list.length === 0) return null;
  return (
    <div className="space-y-2">
      {list.map((i) => (
        <Alert key={i.id} tone={i.severity === "critical" ? "danger" : i.severity === "minor" ? "info" : "warning"} title={i.title}>
          {i.message && <p>{i.message}</p>}
          <p className="mt-1 text-xs opacity-80">
            {i.streams.length > 0 && <>{i.streams.slice(0, 6).map((s) => s.name).join(', ')}{i.streams.length > 6 ? ` +${i.streams.length - 6}` : ''} · </>}
            {t('account.inc_since', { when: fmtRelative(i.since, lang) })} · {t(only ? 'account.inc_known_ticket' : 'account.inc_known')}
          </p>
        </Alert>
      ))}
    </div>
  );
}

/** Matching articles while the customer writes a request: often the answer is already there. */
export function HelpSuggestions({ q, category }: { q: string; category: number | null }) {
  const { t } = useI18n();
  const words = useDebounced(q.trim().length >= 4 ? q.trim() : '');
  const list = useHelp(words, words ? null : category, 3).data ?? [];
  if (!category && !words) return null;
  if (list.length === 0) return null;
  return (
    <div className="rounded-lg border border-border bg-surface-2 p-3">
      <div className="mb-1.5 flex items-center gap-1.5 text-[13px] font-medium text-text"><BookOpen className="size-4 text-primary" />{t('account.kb_suggest')}</div>
      <ul className="space-y-1">
        {list.map((a) => (
          <li key={a.id}>
            <Link to={`/account/help/${a.id}`} target="_blank" className="group block rounded-md px-2 py-1.5 hover:bg-surface">
              <div className="text-[13px] font-medium text-primary group-hover:underline">{a.title}</div>
              <div className="line-clamp-1 text-xs text-text-2">{a.excerpt}</div>
            </Link>
          </li>
        ))}
      </ul>
    </div>
  );
}

export function HelpHome() {
  return <WithSession>{(s) => <Frame s={s}><HelpList /></Frame>}</WithSession>;
}

function HelpList() {
  const { t } = useI18n();
  const [q, setQ] = useState('');
  const list = useHelp(useDebounced(q));
  const items = list.data ?? [];
  const guides = items.filter((a) => a.kind === 'guide');
  const articles = items.filter((a) => a.kind === 'article');
  return (
    <>
      <Link to="/account/tickets" className="inline-flex items-center gap-1.5 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('account.tk_support')}</Link>
      <div>
        <h1 className="text-xl font-semibold tracking-tight text-text">{t('account.kb_title')}</h1>
        <p className="text-sm text-text-2">{t('account.kb_sub')}</p>
      </div>
      <IncidentBanner />
      <div className="relative">
        <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
        <Input value={q} onChange={(e) => setQ(e.target.value)} placeholder={t('account.kb_search')} className="pl-9!" aria-label={t('account.kb_search')} />
      </div>
      {list.isLoading ? <Skeleton className="h-40" /> : list.isError ? <Alert tone="danger">{(list.error as Error).message}</Alert> : items.length === 0 ? (
        <Card><EmptyState icon={<BookOpen />} title={t('account.kb_none')} description={t('account.kb_none_desc')}
          action={<Link to="/account/tickets/new" className={buttonClass({ variant: 'primary' })}>{t('account.tk_new')}</Link>} /></Card>
      ) : (
        <>
          {guides.length > 0 && (
            <section className="space-y-2">
              <h2 className="text-[13px] font-semibold tracking-wide text-muted uppercase">{t('account.kb_guides')}</h2>
              <div className="grid gap-2 sm:grid-cols-2">
                {guides.map((a) => (
                  <Link key={a.id} to={`/account/help/${a.id}`} className="flex items-start gap-3 rounded-lg border border-border bg-surface p-3 hover:border-border-strong">
                    <MonitorSmartphone className="mt-0.5 size-5 shrink-0 text-primary" />
                    <div className="min-w-0">
                      <div className="font-medium text-text">{a.title}</div>
                      <div className="line-clamp-2 text-xs text-text-2">{a.excerpt}</div>
                    </div>
                  </Link>
                ))}
              </div>
            </section>
          )}
          {articles.length > 0 && (
            <section className="space-y-2">
              <h2 className="text-[13px] font-semibold tracking-wide text-muted uppercase">{t('account.kb_articles')}</h2>
              <Card>
                <ul className="divide-y divide-border">
                  {articles.map((a) => (
                    <li key={a.id}>
                      <Link to={`/account/help/${a.id}`} className="flex items-center gap-3 px-5 py-3 hover:bg-surface-2">
                        <div className="min-w-0 flex-1">
                          <div className="truncate text-text">{a.title}</div>
                          <div className="truncate text-xs text-muted">{a.excerpt}</div>
                        </div>
                        <ChevronRight className="size-4 text-muted" />
                      </Link>
                    </li>
                  ))}
                </ul>
              </Card>
            </section>
          )}
        </>
      )}
      <p className="text-center text-sm text-text-2">{t('account.kb_still')} <Link to="/account/tickets/new" className="font-medium text-primary hover:underline">{t('account.tk_new')}</Link></p>
    </>
  );
}

export function HelpArticle() {
  return <WithSession>{(s) => <Frame s={s}><ArticleView /></Frame>}</WithSession>;
}

function ArticleView() {
  const { t } = useI18n();
  const toast = useToast();
  const { id } = useParams();
  const [params] = useSearchParams();
  const line = params.get('line');
  const q = useQuery({ queryKey: ['acc-help-article', id, line], queryFn: () => api<HelpItem>('GET', `/api/account/help/${id}${line ? `?line=${line}` : ''}`) });
  const [voted, setVoted] = useState<boolean | null>(null);
  const vote = useMutation({ mutationFn: (helpful: boolean) => api('POST', `/api/account/help/${id}/vote`, { helpful }), onSuccess: (_, h) => setVoted(h), onError: (e) => toast((e as Error).message, 'error') });
  if (q.isLoadingError) return <Alert tone="danger">{t('account.kb_not_found')}</Alert>;
  if (!q.data) return <Skeleton className="h-96" />;
  const a = q.data;
  return (
    <>
      <Link to="/account/help" className="inline-flex items-center gap-1.5 text-sm text-text-2 hover:text-text"><ArrowLeft className="size-4" />{t('account.kb_title')}</Link>
      <Card>
        <CardBody className="space-y-4">
          <h1 className="text-xl font-semibold tracking-tight text-text">{a.title}</h1>
          {a.kind === 'guide' && <p className="flex items-center gap-1.5 text-xs text-text-2"><AlertTriangle className="size-3.5" />{t('account.kb_guide_hint')}</p>}
          <Markdown text={a.body ?? ''} />
        </CardBody>
      </Card>
      <Card>
        <CardBody className="flex flex-wrap items-center gap-3">
          {voted === null ? (
            <>
              <span className="text-[14px] text-text">{t('account.kb_helpful')}</span>
              <span className="ml-auto flex gap-2">
                <Button size="sm" icon={<ThumbsUp />} loading={vote.isPending && vote.variables} onClick={() => vote.mutate(true)}>{t('account.kb_yes')}</Button>
                <Button size="sm" icon={<ThumbsDown />} loading={vote.isPending && !vote.variables} onClick={() => vote.mutate(false)}>{t('account.kb_no')}</Button>
              </span>
            </>
          ) : (
            <span className={cn('text-[14px]', voted ? 'text-success' : 'text-text-2')}>
              {t(voted ? 'account.kb_thanks' : 'account.kb_sorry')}{' '}
              {!voted && <Link to="/account/tickets/new" className="font-medium text-primary hover:underline">{t('account.tk_new')}</Link>}
            </span>
          )}
        </CardBody>
      </Card>
    </>
  );
}
