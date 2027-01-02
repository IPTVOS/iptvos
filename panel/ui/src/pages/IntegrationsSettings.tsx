import { useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Bell, Captions, Clapperboard, Cloud, Inbox, Mail, Plus, Save, Settings2, ShieldCheck, Trash2, Wallet } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { useSetTMDB, useTMDBStatus } from '../lib/queries';
import type { MatchRule, SettingsValues } from '../lib/types';
import { NumberField } from './NumberField';
import { OpenSubtitlesCard } from './SubtitleSettings';
import { Badge, Button, Card, CardBody, CardGrid, CardHeader, Field, Input, PasswordInput, Segmented, Select, Skeleton, buttonClass, useConfirm, useToast, type Accent } from '../components/ui';

type Key = 'mail' | 'ticket_mailbox' | 'tmdb' | 'opensubtitles' | 'cloudflare' | 'proxycheck' | '11pay' | 'notify';
interface Integration { key: Key; state: 'ok' | 'off' | 'error'; count?: number; detail?: string; error?: string; problem?: string; error_at?: string; ok_at?: string }

// Where each service is set up: a tab of this page (go) or another page (to).
const META: Record<Key, { icon: ReactNode; accent: Accent; tab?: string; to?: string }> = {
  mail: { icon: <Mail />, accent: 'blue', tab: 'mail' },
  ticket_mailbox: { icon: <Inbox />, accent: 'blue', tab: 'mail' },
  tmdb: { icon: <Clapperboard />, accent: 'violet' },
  opensubtitles: { icon: <Captions />, accent: 'green' },
  cloudflare: { icon: <Cloud />, accent: 'orange', tab: 'domains' },
  proxycheck: { icon: <ShieldCheck />, accent: 'green', tab: 'protection' },
  '11pay': { icon: <Wallet />, accent: 'blue', to: '/storefronts?tab=setup' },
  notify: { icon: <Bell />, accent: 'violet', tab: 'notify' },
};

export const useIntegrations = () =>
  useQuery({ queryKey: ['integrations'], queryFn: () => api<{ items: Integration[] }>('GET', '/api/admin/integrations') });

function StateBadge({ s }: { s: Integration['state'] }) {
  const { t } = useI18n();
  if (s === 'ok') return <Badge tone="success" dot>{t('admin.configured')}</Badge>;
  if (s === 'error') return <Badge tone="danger" dot>{t('admin.int_error')}</Badge>;
  return <Badge>{t('admin.not_configured')}</Badge>;
}

// what a service lacks, in plain words (the panel's keys, integrations.go)
const PROBLEM: Record<string, string> = {
  'cloudflare.ip': 'admin.int_cloudflare_ip', 'cloudflare.token': 'error.cloudflare_token', 'cloudflare.zones': 'error.cloudflare_zones',
  'cloudflare.dns': 'error.cloudflare_dns', 'mail.connect': 'admin.int_mail_connect', 'mail.tls': 'admin.int_mail_tls',
  'mail.login': 'admin.int_mail_login', 'mail.address': 'admin.int_mail_address', 'tmdb.key': 'error.tmdb_key_invalid', 'opensubtitles.login': 'error.subtitles_login', 'opensubtitles.key': 'error.subtitles_key', 'proxycheck.refused': 'admin.int_proxycheck_refused',
};

/** How the service was used last: when it worked, or when and why not. */
function LastUse({ it }: { it: Integration }) {
  const { t, lang } = useI18n();
  if (it.state !== 'error') return it.ok_at && it.state === 'ok' ? <p className="text-xs text-muted">{t('admin.int_ok_at', { when: fmtRelative(it.ok_at, lang) })}</p> : null;
  const plain = PROBLEM[`${it.key}.${it.problem ?? ''}`] ?? (it.error ? undefined : 'admin.int_failed'); // error: only the owner gets it
  return (
    <div className="space-y-1 text-xs">
      {plain && <p className="text-danger">{t(plain)}</p>}
      {it.error && <p className={plain ? 'line-clamp-3 break-words font-mono text-muted' : 'line-clamp-3 break-words text-danger'} title={it.error}>{it.error}</p>}
      {it.error_at && <p className="text-muted">{t('admin.int_error_at', { when: fmtRelative(it.error_at, lang) })}{it.ok_at ? ` · ${t('admin.int_ok_at', { when: fmtRelative(it.ok_at, lang) })}` : ''}</p>}
    </div>
  );
}

/** Settings › Integrations: every external service at a glance, with a way to where it is set up. */
/** The page's own values (the TMDB card's rate and refresh are saved with the page's Save). */
type PageValues = { v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean };

export function IntegrationsSettings({ go, ...page }: { go: (tab: string) => void } & PageValues) {
  const { t } = useI18n();
  const q = useIntegrations();
  if (!q.data) return <Skeleton className="h-96" />;
  return (
    <>
      <p className="mb-4 text-[13px] text-muted">{t('admin.int_intro')}</p>
      <CardGrid cols={3}>
        {q.data.items.map((it) => {
          if (it.key === 'tmdb') return <TMDBCard key={it.key} it={it} page={page} />;
          if (it.key === 'opensubtitles') return <OpenSubtitlesCard key={it.key} lastUse={<LastUse it={it} />} badge={(on) => <StateBadge s={!on ? 'off' : it.state === 'error' ? 'error' : 'ok'} />} />;
          const m = META[it.key];
          if (!m) return null;
          const label = <><Settings2 />{t('admin.int_configure')}</>;
          return (
            <Card key={it.key}>
              <CardHeader icon={m.icon} accent={m.accent} title={t(`admin.int_${it.key}`)} description={t(`admin.int_${it.key}_sub`)} actions={<StateBadge s={it.state} />} />
              <CardBody className="space-y-3 text-[13px]">
                {(it.detail || !!it.count) && (
                  <div className="flex flex-wrap gap-x-3 text-text-2">
                    {!!it.count && <span>{t('admin.int_count', { n: it.count })}</span>}
                    {it.detail && <span className="truncate font-mono text-xs">{it.detail === 'active' ? t('admin.int_proxycheck_active') : it.detail}</span>}
                  </div>
                )}
                <LastUse it={it} />
                <div className="flex justify-end">
                  {m.tab
                    ? <Button size="sm" onClick={() => go(m.tab!)}>{label}</Button>
                    : <Link to={m.to!} className={buttonClass({ size: 'sm' })}>{label}</Link>}
                </div>
              </CardBody>
            </Card>
          );
        })}
      </CardGrid>
    </>
  );
}

/** TMDB is set up right here: the key is checked on save and never shown again. */
function TMDBCard({ it, page }: { it: Integration; page: PageValues }) {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const status = useTMDBStatus();
  const set = useSetTMDB();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [key, setKey] = useState('');
  const configured = status.data?.configured ?? it.state === 'ok';
  const save = (k: string, msg: string) => set.mutateAsync(k).then(() => {
    setKey('');
    qc.invalidateQueries({ queryKey: ['integrations'] });
    toast(msg);
  }, (e) => toast((e as Error).message, 'error'));
  const remove = async () => {
    if (!(await confirm({ title: t('admin.tmdb_remove'), description: t('admin.tmdb_remove_confirm'), confirmLabel: t('admin.remove'), cancelLabel: t('admin.cancel'), danger: true }))) return;
    save('', t('admin.saved'));
  };
  return (
    <Card>
      <CardHeader icon={<Clapperboard />} accent="violet" title={t('admin.int_tmdb')} description={t('admin.tmdb_sub')} actions={<StateBadge s={!configured ? 'off' : it.state === 'error' ? 'error' : 'ok'} />} />
      <CardBody className="space-y-3">
        {configured && <LastUse it={it} />}
        {configured && <p className="text-[13px] text-muted">{t('admin.tmdb_stored')}</p>}
        {canWrite && <>
          <PasswordInput value={key} onChange={setKey} autoComplete="off" placeholder={configured ? '••••••' : t('admin.tmdb_key')} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />
          <div className="flex justify-end gap-2">
            {configured && <Button size="sm" variant="danger-ghost" icon={<Trash2 />} loading={set.isPending && !key} onClick={remove}>{t('admin.remove')}</Button>}
            <Button size="sm" variant="primary" icon={<Save />} loading={set.isPending && !!key} disabled={key.trim().length < 16}
              onClick={() => save(key, t('admin.tmdb_saved'))}>{configured ? t('admin.tmdb_replace') : t('admin.save')}</Button>
          </div>
        </>}
        <TMDBLimits {...page} />
        <MatchRules />
      </CardBody>
    </Card>
  );
}

/** Matching rules: a new movie or series called like a file or playlist entry is looked up under
 *  another title, or is the TMDB title with an id. Each is saved as it is added. */
function MatchRules() {
  const { t } = useI18n();
  const { can } = useAuth();
  const canWrite = can('vod', 'write'); // the library's right, not the settings'
  const toast = useToast();
  const qc = useQueryClient();
  const rules = useQuery({ queryKey: ['match-rules'], queryFn: () => api<MatchRule[]>('GET', '/api/admin/vod/match-rules'), enabled: can('vod', 'read') });
  const [kind, setKind] = useState<'movie' | 'series'>('movie');
  const [title, setTitle] = useState('');
  const [by, setBy] = useState<'title' | 'id'>('title');
  const [target, setTarget] = useState('');
  const [busy, setBusy] = useState(false);
  if (!can('vod', 'read')) return null;
  const done = () => qc.invalidateQueries({ queryKey: ['match-rules'] });
  const add = async () => {
    const to = target.trim();
    if (by === 'id' && !(/^\d{1,9}$/.test(to) && Number(to) > 0)) { toast(t('admin.mr_tmdb_id_invalid'), 'error'); return; }
    setBusy(true);
    try {
      await api('POST', '/api/admin/vod/match-rules', { kind, title: title.trim(), ...(by === 'id' ? { tmdb_id: Number(to) } : { search_title: to }) });
      setTitle(''); setTarget('');
      void done();
    } catch (e) { toast((e as Error).message, 'error'); }
    setBusy(false);
  };
  const remove = (id: number) => api('DELETE', `/api/admin/vod/match-rules/${id}`).then(done, (e) => toast((e as Error).message, 'error'));
  return (
    <div className="space-y-3 border-t border-border pt-3">
      <div>
        <p className="text-[13px] font-medium text-text-2">{t('admin.mr_title')}</p>
        <p className="text-xs text-muted">{t('admin.mr_sub')}</p>
      </div>
      {(rules.data ?? []).length > 0 && (
        <ul className="divide-y divide-border rounded-lg border border-border text-[13px]">
          {(rules.data ?? []).map((m) => (
            <li key={m.id} className="flex items-center gap-2 px-3 py-2">
              <div className="min-w-0 flex-1">
                <div className="truncate font-medium" title={m.title}>{m.title}</div>
                <div className="truncate text-xs text-muted">{t(m.kind === 'series' ? 'admin.type_series' : 'admin.movie')} · {m.tmdb_id > 0 ? `TMDB ${m.tmdb_id}` : t('admin.mr_search_as', { title: m.search_title })}</div>
              </div>
              {canWrite && <Button size="icon-sm" variant="ghost" icon={<Trash2 />} aria-label={t('admin.remove')} title={t('admin.remove')} onClick={() => void remove(m.id)} />}
            </li>
          ))}
        </ul>
      )}
      {canWrite && <>
        <Field label={t('admin.mr_file_title')} hint={t('admin.mr_file_hint')}>{(id) => <Input id={id} value={title} onChange={(e) => setTitle(e.target.value)} maxLength={300} />}</Field>
        <Field label={t('admin.mr_target')}>
          {(id) => (
            <div className="space-y-2">
              <Segmented<'title' | 'id'> value={by} onChange={(v) => { setBy(v); setTarget(''); }} options={[
                { value: 'title', label: t('admin.mr_search_title') },
                { value: 'id', label: t('admin.mr_tmdb_id') },
              ]} />
              <Input id={id} value={target} onChange={(e) => setTarget(e.target.value)} maxLength={by === 'id' ? 9 : 300} inputMode={by === 'id' ? 'numeric' : undefined}
                aria-label={t(by === 'id' ? 'admin.mr_tmdb_id' : 'admin.mr_search_title')} />
            </div>
          )}
        </Field>
        <div className="flex items-center justify-end gap-2">
          <div className="w-36"><Select value={kind} onChange={(e) => setKind(e.target.value as 'movie' | 'series')} aria-label={t('admin.mr_kind')}>
            <option value="movie">{t('admin.movie')}</option>
            <option value="series">{t('admin.type_series')}</option>
          </Select></div>
          <Button icon={<Plus />} loading={busy} disabled={!title.trim() || !target.trim()} onClick={add}>{t('admin.mr_add')}</Button>
        </div>
      </>}
    </div>
  );
}

/** How fast metadata is fetched and whether it is refreshed by itself (#516). A new title gets
 *  it once; the Movies and Series pages fetch it again by hand. Saved with the page's Save. */
function TMDBLimits({ v, set, ro }: PageValues) {
  const { t } = useI18n();
  return (
    <div className="space-y-3 border-t border-border pt-3">
      <NumberField label={t('admin.tmdb_rate')} hint={t('admin.tmdb_rate_hint')} value={v.tmdb_rate} onChange={set('tmdb_rate')} min={1} max={40} suffix={t('admin.tmdb_rate_unit')} disabled={ro} />
      <NumberField label={t('admin.tmdb_refresh')} hint={t('admin.tmdb_refresh_hint')} value={v.metadata_refresh_days} onChange={set('metadata_refresh_days')} min={0} max={365} suffix={t('admin.days')} disabled={ro} />
    </div>
  );
}
