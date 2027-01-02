import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Ban, CircleCheck, Fingerprint, RefreshCw, Settings, ShieldAlert, Undo2 } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { useSaveSettings, useSettings } from '../lib/queries';
import { Alert, Badge, Button, Card, CardBody, CardHeader, DataTable, EmptyState, Field, Input, Menu, Switch, Toolbar, useConfirm, useToast, type Column, type Tone } from '../components/ui';
import { FingerprintDetect, LineFingerprint } from './Fingerprint';

interface Reason { key: string; points: number; detail: string }
interface Suspect {
  user_id: number; username: string; status: string; max_connections: number; owner: string;
  score: number; reasons: Reason[]; updated_at: string; ignored: boolean;
}

const tone = (score: number): Tone => (score >= 60 ? 'danger' : 'warning');

/** A reason's detail as the team reads it: the library reason's three numbers become a sentence. */
function reasonDetail(r: Reason, t: (key: string, vars?: Record<string, string | number>) => string): string {
  const n = r.key === 'library' ? r.detail.match(/\d+/g) : null;
  return n?.length === 3 ? t('admin.rs_d_library', { n: n[0], film: n[1], hours: n[2] }) : r.detail;
}

/** The settings of this page: how many server addresses a restream line may list (whitelist). */
function RestreamSettingsCard() {
  const { t } = useI18n();
  const settings = useSettings();
  const save = useSaveSettings();
  const toast = useToast();
  const saved = settings.data?.values.restream_max_ips;
  const [raw, setRaw] = useState<string | null>(null);
  useEffect(() => { setRaw(null); }, [saved]);
  if (saved === undefined) return null;
  const value = raw === null ? saved : Math.min(1000, Math.max(1, Number(raw) || 1));
  const submit = () => save.mutateAsync({ restream_max_ips: value }).then(() => toast(t('admin.saved')), (e) => toast((e as Error).message, 'error'));
  return (
    <Card className="h-full">
      <CardHeader icon={<Settings />} title={t('admin.nav_settings')} />
      <CardBody>
        <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); submit(); }}>
          <Field label={t('admin.set_restream_max_ips')} hint={t('admin.set_restream_max_ips_hint')} className="max-w-md">
            {(id) => (
              <div className="flex items-center gap-2">
                <Input id={id} type="number" min={1} max={1000} value={raw ?? saved} className="tabular w-28!" onChange={(e) => setRaw(e.target.value)} />
                <span className="text-[13px] text-muted">{t('admin.entries')}</span>
              </div>
            )}
          </Field>
          <Button type="submit" loading={save.isPending} disabled={value === saved}>{t('admin.save')}</Button>
        </form>
      </CardBody>
    </Card>
  );
}

/** The suspects' count for the Incidents tab (the list without the lines marked as fine). */
export const useRestreamCount = (enabled: boolean) =>
  useQuery({ queryKey: ['restream', false], enabled, queryFn: () => api<Suspect[]>('GET', '/api/admin/restream'), select: (l) => l.filter((s) => !s.ignored).length });

/**
 * Lines that look like a restream: score, reasons and the actions – a tab of Incidents
 * (/incidents?tab=restream). Its rights are the lines' (the page's own are the servers').
 */
export function RestreamSuspects() {
  const { t, lang } = useI18n();
  const { can } = useAuth();
  const canWrite = can('lines', 'write');
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [all, setAll] = useState(false);
  const [fp, setFp] = useState<Suspect | null>(null);
  const list = useQuery({ queryKey: ['restream', all], queryFn: () => api<Suspect[]>('GET', `/api/admin/restream${all ? '?all=1' : ''}`) });
  const refresh = () => qc.invalidateQueries({ queryKey: ['restream'] });
  const onError = (e: Error) => toast(e.message, 'error');
  const run = useMutation({ mutationFn: () => api<Suspect[]>('POST', '/api/admin/restream/run'), onSuccess: () => { toast(t('admin.rs_checked')); refresh(); }, onError });
  const ignore = useMutation({
    mutationFn: ({ id, ignored }: { id: number; ignored: boolean }) => api('POST', `/api/admin/restream/${id}/ignore`, { ignored }),
    onSuccess: (_, v) => { toast(t(v.ignored ? 'admin.rs_ignored' : 'admin.rs_unignored')); refresh(); },
    onError,
  });
  const disable = useMutation({
    mutationFn: (id: number) => api('PATCH', `/api/admin/lines/${id}`, { status: 'disabled' }),
    onSuccess: () => { toast(t('admin.rs_disabled')); refresh(); qc.invalidateQueries({ queryKey: ['lines'] }); },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  const askDisable = async (s: Suspect) => {
    if (await confirm({ title: t('admin.rs_disable'), description: t('admin.rs_disable_desc', { name: s.username }), confirmLabel: t('admin.rs_disable'), cancelLabel: t('admin.cancel'), danger: true })) disable.mutate(s.user_id);
  };

  const columns: Column<Suspect>[] = [
    {
      key: 'line', header: t('admin.col_line'), sortValue: (s) => s.username,
      cell: (s) => (
        <div className="min-w-0">
          <Link to={`/lines/${s.user_id}/edit`} className="font-medium text-text hover:underline">{s.username}</Link>
          <div className="text-xs text-muted">
            {t(`admin.status_${s.status}`)} · {t('admin.rs_connections', { n: s.max_connections || '∞' })}{s.owner && ` · ${s.owner}`}
          </div>
        </div>
      ),
    },
    {
      key: 'score', header: t('admin.rs_score'), sortValue: (s) => s.score,
      cell: (s) => (
        <div className="w-28">
          <div className="flex items-center gap-2"><Badge tone={s.ignored ? 'neutral' : tone(s.score)}>{s.score}</Badge>{s.ignored && <span className="text-xs text-muted">{t('admin.rs_fine')}</span>}</div>
          <div className="mt-1.5 h-1 rounded-full bg-surface-3"><div className={`h-full rounded-full ${s.score >= 60 ? 'bg-danger' : 'bg-warning'}`} style={{ width: `${s.score}%` }} /></div>
        </div>
      ),
    },
    {
      key: 'reasons', header: t('admin.rs_reasons'),
      cell: (s) => (
        <ul className="space-y-1">
          {s.reasons.map((r) => (
            <li key={r.key} className="text-[13px]">
              <span className="font-medium text-text">{t(`admin.rs_r_${r.key}`)}</span>
              <span className="text-muted"> +{r.points}</span>
              {r.detail && <span className="block truncate text-xs text-muted" title={reasonDetail(r, t)}>{reasonDetail(r, t)}</span>}
            </li>
          ))}
        </ul>
      ),
    },
    { key: 'seen', header: t('admin.rs_checked_at'), hideBelow: 'md', sortValue: (s) => s.updated_at, cell: (s) => <span className="text-text-2">{fmtRelative(s.updated_at, lang)}</span> },
    {
      key: 'actions', header: <span className="sr-only">{t('admin.actions')}</span>, align: 'right',
      cell: (s) => canWrite && (
        <span className="inline-flex gap-1">
          <Button size="sm" variant="ghost" icon={<Fingerprint />} onClick={() => setFp(s)}>{t('admin.fp_short')}</Button>
          <Menu label={t('admin.actions')} items={[
            s.ignored
              ? { label: t('admin.rs_unignore'), icon: <Undo2 />, onSelect: () => ignore.mutate({ id: s.user_id, ignored: false }) }
              : { label: t('admin.rs_ignore'), icon: <CircleCheck />, onSelect: () => ignore.mutate({ id: s.user_id, ignored: true }) },
            ...(s.status === 'active' ? [{ label: t('admin.rs_disable'), icon: <Ban />, danger: true, onSelect: () => askDisable(s) }] : []),
          ]} />
        </span>
      ),
    },
  ];

  return (
    <div className="space-y-5">
      <Alert tone="info"><p className="font-medium">{t('admin.rs_sub')}</p><p className="mt-1">{t('admin.rs_how')}</p></Alert>
      {list.isError && <Alert tone="danger">{(list.error as Error).message}</Alert>}
      <Card>
        <Toolbar>
          <Switch checked={all} onChange={setAll} label={t('admin.rs_show_fine')} />
          <div className="flex-1" />
          {canWrite && <Button icon={<RefreshCw />} loading={run.isPending} onClick={() => run.mutate()}>{t('admin.rs_check_now')}</Button>}
        </Toolbar>
        {list.data && list.data.length === 0 ? (
          <EmptyState icon={<ShieldAlert />} title={t('admin.rs_none')} description={t('admin.rs_none_desc')} />
        ) : (
          <DataTable columns={columns} rows={list.data} rowKey={(s) => s.user_id} loading={list.isLoading} />
        )}
      </Card>
      {canWrite && (
        <div className="grid items-stretch gap-5 lg:grid-cols-2">
          <FingerprintDetect />
          <RestreamSettingsCard />
        </div>
      )}
      {fp && <LineFingerprint lineId={fp.user_id} username={fp.username} onClose={() => setFp(null)} />}
    </div>
  );
}
