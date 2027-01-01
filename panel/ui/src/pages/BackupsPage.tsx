import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CloudUpload, DatabaseBackup, Download, FlaskConical, KeyRound, Save, Server, Trash2 } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fmtBytes, fmtRelative } from '../lib/format';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, CopyField, DataTable, EmptyState, Field, Input, Menu, NumberInput, PageHeader, PasswordInput, Select,
  Skeleton, Switch, Textarea, actionsColumn, errorMessage, useConfirm, useDeleteAction, useToast, type Column,
} from '../components/ui';

// The panel's Backups page (owner): its own encrypted backups, kept on this
// server (internal/backup, admin/maintenance.go) – the passphrase, automatic
// backups with their retention, the second place they are copied to, the list to
// download or delete, and how a backup is restored on a new server (the
// installer's --restore).

const BASE = '/api/admin/backups';
const KEY = ['backups'];

interface BackupFile { name: string; size: number; created_at: string; auto: boolean }
interface BackupSettings { schedule: 'off' | 'daily' | 'weekly'; hour: number; keep: number; has_passphrase: boolean; check: boolean }
interface BackupCheck {
  at: string; ok: boolean; name: string; reason?: string; error?: string; accounts: number; lines: number; channels: number; files: number;
}
interface BackupsAnswer {
  settings: BackupSettings; backups: BackupFile[]; running: boolean; dir: string;
  checking: string; last_check?: BackupCheck | null;
  last?: { at: string; ok: boolean; auto: boolean; name?: string; error?: string; missing?: number; missing_first?: string } | null;
  remote: Remote; remote_running: boolean;
  remote_state: { files: BackupFile[] | null; at?: string; name?: string; error?: string };
}
interface Remote {
  kind: 'off' | 'sftp' | 's3'; keep: number; has_secret: boolean; path?: string;
  host?: string; port?: number; user?: string; host_key?: string; with_key?: boolean;
  endpoint?: string; region?: string; bucket?: string; access_key?: string;
}

/** Backups (owner): settings, the copies on this server, the restore on a new one. */
export function BackupsPage() {
  const { t } = useI18n();
  const { isOwner } = useAuth();
  return (
    <>
      <PageHeader title={t('admin.bkp_title')} description={t('admin.bks_sub')} actions={isOwner ? <BackupNowButton /> : undefined} />
      {!isOwner ? <Alert tone="info">{t('admin.bkp_owner_only')}</Alert> : <BackupsBody />}
    </>
  );
}

function useBackups() {
  return useQuery({
    queryKey: KEY, queryFn: () => api<BackupsAnswer>('GET', BASE),
    refetchInterval: (q) => (q.state.data?.running || q.state.data?.checking || q.state.data?.remote_running ? 3000 : 60_000),
  });
}

function BackupNowButton() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const d = useBackups().data;
  const now = useMutation({
    mutationFn: () => api('POST', BASE),
    onSuccess: () => { toast(t('admin.bks_started')); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  if (!d) return null;
  return (
    <Button variant="primary" icon={<DatabaseBackup />} loading={now.isPending || d.running} disabled={!d.settings.has_passphrase || !!d.checking}
      title={d.settings.has_passphrase ? undefined : t('admin.bks_need_pass')} onClick={() => now.mutate()}>
      {t('admin.bks_now')}
    </Button>
  );
}

function BackupsBody() {
  const { t, lang } = useI18n();
  const q = useBackups();
  if (q.isPending) {
    return <div className="space-y-5" aria-busy="true"><Skeleton className="h-48 w-full" /><Skeleton className="h-64 w-full" /></div>;
  }
  if (q.isLoadingError) {
    return <Alert tone="danger" title={t('admin.bkp_load_failed')} action={<Button size="sm" onClick={() => q.refetch()}>{t('admin.bkp_retry')}</Button>}>{errorMessage(q.error)}</Alert>;
  }
  const d = q.data;
  return (
    <div className="space-y-5">
      {d.running && <Alert tone="info">{t('admin.bks_running')}</Alert>}
      {!d.running && d.last && !d.last.ok && <Alert tone="danger">{t('admin.bks_last_failed', { when: fmtRelative(d.last.at, lang), error: d.last.error ?? '' })}</Alert>}
      {!d.running && !!d.last?.missing && <Alert tone="warning">{t('admin.bks_missing', { n: d.last.missing, file: d.last.missing_first ?? '' })}</Alert>}
      {!d.settings.has_passphrase && <Alert tone="warning">{t('admin.bks_need_pass')}</Alert>}
      <SettingsCard s={d.settings} />
      <RemoteCard d={d} />
      <Copies d={d} />
      <RestoreCard />
    </div>
  );
}

/** How the last restore test went. */
function CheckResult({ c }: { c: BackupCheck }) {
  const { t, lang } = useI18n();
  const when = fmtRelative(c.at, lang);
  if (c.ok) {
    return <Alert tone="success"><span className="[overflow-wrap:anywhere]">{t('admin.bkt_ok', { when, name: c.name, accounts: c.accounts, lines: c.lines, channels: c.channels, files: c.files })}</span></Alert>;
  }
  return (
    <Alert tone="danger">
      <span className="[overflow-wrap:anywhere]">{t('admin.bkt_failed', { when, name: c.name, reason: t(c.reason ?? 'admin.bkt_reason_other') })}</span>
      {c.error && <span className="mt-1 block text-xs [overflow-wrap:anywhere]">{t('admin.bkt_detail', { error: c.error })}</span>}
    </Alert>
  );
}

/** The passphrase, the schedule and how many automatic backups stay. */
function SettingsCard({ s }: { s: BackupSettings }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [schedule, setSchedule] = useState(s.schedule);
  const [hour, setHour] = useState(s.hour);
  const [keep, setKeep] = useState(s.keep);
  const [check, setCheck] = useState(s.check);
  const [pass, setPass] = useState('');
  const [changing, setChanging] = useState(!s.has_passphrase);
  useEffect(() => { setSchedule(s.schedule); setHour(s.hour); setKeep(s.keep); setCheck(s.check); setChanging(!s.has_passphrase); }, [s.schedule, s.hour, s.keep, s.check, s.has_passphrase]);
  const save = useMutation({
    mutationFn: () => api('PUT', `${BASE}/settings`, { schedule, hour, keep, check, ...(pass ? { passphrase: pass } : {}) }),
    onSuccess: () => { setPass(''); toast(t('admin.bks_saved')); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const passShort = pass !== '' && [...pass].length < 12;
  const dirty = schedule !== s.schedule || hour !== s.hour || keep !== s.keep || check !== s.check || pass !== '';
  return (
    <Card>
      <CardHeader icon={<KeyRound />} accent="violet" title={t('admin.bks_settings')} description={t('admin.bks_settings_desc')} />
      <CardBody>
        <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (dirty && !passShort) save.mutate(); }}>
          {changing ? (
            <Field label={t('admin.bks_passphrase')} hint={s.has_passphrase ? t('admin.bks_passphrase_new_hint') : t('admin.bks_passphrase_hint')} error={passShort ? t('admin.bks_passphrase_short') : null}>
              {(id) => <PasswordInput id={id} value={pass} onChange={setPass} autoComplete="new-password" invalid={passShort} showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
            </Field>
          ) : (
            <div className="flex flex-wrap items-center gap-3 text-sm">
              <Badge tone="success" dot>{t('admin.bks_passphrase_set')}</Badge>
              <Button size="sm" variant="ghost" onClick={() => setChanging(true)}>{t('admin.bks_passphrase_change')}</Button>
            </div>
          )}
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('admin.bks_schedule')}>
              {(id) => (
                <Select id={id} value={schedule} onChange={(e) => setSchedule(e.target.value as BackupSettings['schedule'])}>
                  <option value="off">{t('admin.bks_off')}</option>
                  <option value="daily">{t('admin.bks_daily')}</option>
                  <option value="weekly">{t('admin.bks_weekly')}</option>
                </Select>
              )}
            </Field>
            <Field label={t('admin.bks_time')} hint={t('admin.bks_time_hint')}>
              {(id) => (
                <Select id={id} value={hour} disabled={schedule === 'off'} onChange={(e) => setHour(Number(e.target.value))}>
                  {Array.from({ length: 24 }, (_, h) => <option key={h} value={h}>{String(h).padStart(2, '0')}:00</option>)}
                </Select>
              )}
            </Field>
            <Field label={t('admin.bks_keep')} hint={t('admin.bks_keep_hint')}>
              {(id) => <NumberInput id={id} min={1} max={60} value={keep} disabled={schedule === 'off'} onChange={setKeep} fallback={1} integer />}
            </Field>
          </div>
          <Switch checked={check && schedule !== 'off'} onChange={setCheck} disabled={schedule === 'off'} label={t('admin.bkt_weekly')} description={t('admin.bkt_weekly_desc')} />
          <div className="flex justify-end">
            <Button type="submit" variant="primary" icon={<Save />} loading={save.isPending} disabled={!dirty || passShort || (schedule !== 'off' && !s.has_passphrase && !pass)}>{t('admin.save')}</Button>
          </div>
        </form>
      </CardBody>
    </Card>
  );
}

/** The second place: every new backup is copied there. Saving tries it first. */
function RemoteCard({ d }: { d: BackupsAnswer }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const r = d.remote;
  const [f, setF] = useState(r);
  const [secret, setSecret] = useState('');
  const stored = JSON.stringify(r);
  useEffect(() => { setF(JSON.parse(stored) as Remote); }, [stored]);
  const withKey = !!f.with_key; // a key has lines, a password field would drop them
  const set = (p: Partial<Remote>) => setF((v) => ({ ...v, ...p }));
  const reload = () => qc.invalidateQueries({ queryKey: KEY });
  const save = useMutation({
    mutationFn: async () => {
      const put = (hostKey?: string) => api('PUT', `${BASE}/remote`, { ...f, has_secret: undefined, host_key: hostKey, secret });
      try {
        await put(f.host === r.host && f.port === r.port ? r.host_key : undefined);
      } catch (e) {
        if (!(e instanceof ApiError) || e.code !== 'error.backup_host_key') throw e;
        const { host_key, fingerprint, changed } = e.detail as { host_key: string; fingerprint: string; changed: boolean };
        const ok = await confirm({
          title: t('admin.bkr_key_title'), description: <span className="[overflow-wrap:anywhere]">{t(changed ? 'admin.bkr_key_changed' : 'admin.bkr_key_desc', { fingerprint })}</span>,
          confirmLabel: t('admin.bkr_key_accept'), cancelLabel: t('admin.cancel'), danger: changed,
        });
        if (!ok) return false;
        await put(host_key);
      }
      return true;
    },
    onSuccess: (done) => { if (done) { setSecret(''); toast(t(f.kind === 'off' ? 'admin.bkr_off_saved' : 'admin.bkr_saved')); reload(); } },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const retry = useMutation({
    mutationFn: () => api('POST', `${BASE}/remote/retry`),
    onSuccess: () => { toast(t('admin.bkr_retrying')); window.setTimeout(reload, 1500); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const st = d.remote_state;
  const last = st.files?.at(-1);
  const sameAccount = f.kind === 's3' ? f.endpoint === r.endpoint && f.access_key === r.access_key : f.host === r.host && f.port === r.port && f.user === r.user && withKey === !!r.with_key;
  const kept = r.has_secret && sameAccount;
  const complete = f.kind === 'off' || ((f.kind === 's3' ? f.endpoint && f.bucket && f.access_key : f.host && f.user) && (secret || kept));
  // after a failure the same settings can be tried again: a changed server key is accepted that way
  const dirty = secret !== '' || JSON.stringify(f) !== stored || (r.kind !== 'off' && !!st.error);
  const text = (key: 'host' | 'user' | 'path' | 'endpoint' | 'region' | 'bucket' | 'access_key', label: string, hint?: string) => (
    <Field label={t(label)} hint={hint && t(hint)}>
      {(id) => <Input id={id} value={f[key] ?? ''} autoComplete="off" spellCheck={false} onChange={(e) => set({ [key]: e.target.value })} />}
    </Field>
  );
  return (
    <Card>
      <CardHeader icon={<CloudUpload />} accent="blue" title={t('admin.bkr_title')} description={t('admin.bkr_desc')} />
      <CardBody>
        <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (dirty && complete) save.mutate(); }}>
          {r.kind !== 'off' && (d.remote_running ? <Alert tone="info">{t('admin.bkr_running')}</Alert>
            : st.error ? (
              <Alert tone="danger" action={<Button size="sm" loading={retry.isPending} onClick={() => retry.mutate()}>{t('admin.bkr_retry')}</Button>}>
                {t('admin.bkr_failed', { when: st.at ? fmtRelative(st.at, lang) : '', error: st.error })}
              </Alert>
            ) : <p className="break-words text-sm text-muted">{last ? t('admin.bkr_last', { when: fmtRelative(last.created_at, lang), name: last.name }) : t('admin.bkr_none')}</p>)}
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('admin.bkr_kind')}>
              {(id) => (
                <Select id={id} value={f.kind} onChange={(e) => { setSecret(''); set({ kind: e.target.value as Remote['kind'] }); }}>
                  <option value="off">{t('admin.bkr_kind_off')}</option>
                  <option value="sftp">{t('admin.bkr_kind_sftp')}</option>
                  <option value="s3">{t('admin.bkr_kind_s3')}</option>
                </Select>
              )}
            </Field>
            {f.kind === 'sftp' && <>
              {text('host', 'admin.bkr_host')}
              <Field label={t('admin.bkr_port')}>
                {(id) => <NumberInput id={id} min={1} max={65535} value={f.port || 22} onChange={(port) => set({ port })} fallback={22} integer />}
              </Field>
              {text('user', 'admin.bkr_user')}
              <Field label={t('admin.bkr_auth')}>
                {(id) => (
                  <Select id={id} value={withKey ? 'key' : 'password'} onChange={(e) => { setSecret(''); set({ with_key: e.target.value === 'key' }); }}>
                    <option value="password">{t('admin.bkr_auth_password')}</option>
                    <option value="key">{t('admin.bkr_auth_key')}</option>
                  </Select>
                )}
              </Field>
              {!withKey && (
                <Field label={t('admin.bkr_auth_password')} hint={kept ? t('admin.bkr_secret_kept') : undefined}>
                  {(id) => <PasswordInput id={id} value={secret} onChange={setSecret} autoComplete="new-password" showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
                </Field>
              )}
            </>}
            {f.kind === 's3' && <>
              {text('endpoint', 'admin.bkr_endpoint', 'admin.bkr_endpoint_hint')}
              {text('bucket', 'admin.bkr_bucket')}
              {text('region', 'admin.bkr_region', 'admin.bkr_region_hint')}
              {text('access_key', 'admin.bkr_access_key')}
              <Field label={t('admin.bkr_secret_s3')} hint={kept ? t('admin.bkr_secret_kept') : undefined}>
                {(id) => <PasswordInput id={id} value={secret} onChange={setSecret} autoComplete="new-password" showLabel={t('admin.show')} hideLabel={t('admin.hide')} />}
              </Field>
            </>}
            {f.kind !== 'off' && <>
              {text('path', 'admin.bkr_folder', 'admin.bkr_folder_hint')}
              <Field label={t('admin.bkr_keep')} hint={t('admin.bkr_keep_hint')}>
                {(id) => <NumberInput id={id} min={1} max={365} value={f.keep} onChange={(keep) => set({ keep })} fallback={14} integer />}
              </Field>
            </>}
          </div>
          {f.kind === 'sftp' && withKey && (
            <Field label={t('admin.bkr_auth_key')} hint={t(kept ? 'admin.bkr_secret_kept' : 'admin.bkr_auth_key_hint')}>
              {(id) => <Textarea id={id} rows={6} className="font-mono text-xs" value={secret} autoComplete="off" spellCheck={false} onChange={(e) => setSecret(e.target.value)} />}
            </Field>
          )}
          <div className="flex justify-end">
            <Button type="submit" variant="primary" icon={<Save />} loading={save.isPending} disabled={!dirty || !complete}>{t(f.kind === 'off' ? 'admin.save' : 'admin.bkr_save')}</Button>
          </div>
        </form>
      </CardBody>
    </Card>
  );
}

/** The backups on this server: test, download or delete. */
function Copies({ d }: { d: BackupsAnswer }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const del = useDeleteAction();
  const toast = useToast();
  const test = useMutation({
    mutationFn: (name: string) => api('POST', `${BASE}/${encodeURIComponent(name)}/check`),
    onSuccess: () => { toast(t('admin.bkt_started')); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const copied = new Set((d.remote_state.files ?? []).map((b) => b.name));
  const cols: Column<BackupFile>[] = [
    { key: 'name', header: t('admin.bks_col_name'), cell: (b) => <span className="break-all font-mono text-xs">{b.name}</span> },
    { key: 'type', header: t('admin.bks_col_type'), cell: (b) => <Badge tone={b.auto ? 'info' : 'neutral'}>{t(b.auto ? 'admin.bks_auto' : 'admin.bks_manual')}</Badge> },
    ...(d.remote.kind === 'off' ? [] : [{ key: 'remote', header: t('admin.bkr_col'), cell: (b: BackupFile) => (copied.has(b.name) ? <Badge tone="success">{t('admin.bkr_copied')}</Badge> : '–') }]),
    { key: 'created', header: t('admin.bks_col_created'), sortValue: (b) => b.created_at, cell: (b) => <span title={dateTime(b.created_at)}>{fmtRelative(b.created_at, lang)}</span> },
    { key: 'size', header: t('admin.bks_col_size'), align: 'right', sortValue: (b) => b.size, cell: (b) => <span className="tabular">{fmtBytes(b.size)}</span> },
    actionsColumn(t('admin.actions'), (b) => (
      <Menu label={t('admin.actions')} items={[
        ...(d.running || d.checking || !d.settings.has_passphrase ? [] : [{ label: t('admin.bkt_test'), icon: <FlaskConical />, onSelect: () => test.mutate(b.name) }]),
        { label: t('admin.download'), icon: <Download />, onSelect: () => { location.href = `${BASE}/${encodeURIComponent(b.name)}/download`; } },
        {
          label: t('admin.delete'), icon: <Trash2 />, danger: true,
          onSelect: () => del({
            title: t('admin.bks_delete_title'), description: t('admin.bks_delete_desc', { name: b.name }),
            action: async () => { await api('DELETE', `${BASE}/${encodeURIComponent(b.name)}`); await qc.invalidateQueries({ queryKey: KEY }); },
          }),
        },
      ]} />
    )),
  ];
  return (
    <Card>
      <CardHeader icon={<Server />} accent="blue" title={t('admin.bks_list')} description={<span className="[overflow-wrap:anywhere]">{t('admin.bks_list_desc', { dir: d.dir })}</span>} />
      {(d.checking || d.last_check) && <div className="border-b border-border p-5">
        {d.checking ? <Alert tone="info">{t('admin.bkt_running', { name: d.checking })}</Alert> : d.last_check && <CheckResult c={d.last_check} />}
      </div>}
      {d.backups.length === 0
        ? <CardBody><EmptyState icon={<DatabaseBackup />} title={t('admin.bks_none')} description={t('admin.bks_none_hint')} /></CardBody>
        : <DataTable rows={d.backups} columns={cols} rowKey={(b) => b.name} />}
    </Card>
  );
}

/** How a backup comes back: the installer on a new server, with the file and the passphrase. */
function RestoreCard() {
  const { t } = useI18n();
  return (
    <Card>
      <CardHeader icon={<DatabaseBackup />} accent="slate" title={t('admin.bks_restore_title')} description={t('admin.bks_restore_desc')} />
      <CardBody>
        <CopyField label={t('admin.bks_restore_cmd')} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} mono value="curl -fsSL https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh | sudo bash -s -- --restore /root/iptvos-backup-file.iptvos-backup" />
      </CardBody>
    </Card>
  );
}
