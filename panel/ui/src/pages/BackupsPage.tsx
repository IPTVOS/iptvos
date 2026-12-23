import { useEffect, useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { DatabaseBackup, Download, KeyRound, Save, Server, Trash2 } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fmtBytes, fmtRelative } from '../lib/format';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, CopyField, DataTable, EmptyState, Field, Menu, NumberInput, PageHeader, PasswordInput, Select,
  Skeleton, actionsColumn, errorMessage, useDeleteAction, useToast, type Column,
} from '../components/ui';

// The panel's Backups page (owner): its own encrypted backups, kept on this
// server (internal/backup, admin/maintenance.go) – the passphrase, automatic
// backups with their retention, the list to download or delete, and how a
// backup is restored on a new server (the installer's --restore).

const BASE = '/api/admin/backups';
const KEY = ['backups'];

interface BackupFile { name: string; size: number; created_at: string; auto: boolean }
interface BackupSettings { schedule: 'off' | 'daily' | 'weekly'; hour: number; keep: number; has_passphrase: boolean }
interface BackupsAnswer {
  settings: BackupSettings; backups: BackupFile[]; running: boolean; dir: string;
  last?: { at: string; ok: boolean; auto: boolean; name?: string; error?: string } | null;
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
    refetchInterval: (q) => (q.state.data?.running ? 3000 : 60_000),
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
    <Button variant="primary" icon={<DatabaseBackup />} loading={now.isPending || d.running} disabled={!d.settings.has_passphrase}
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
  if (q.isError) {
    return <Alert tone="danger" title={t('admin.bkp_load_failed')} action={<Button size="sm" onClick={() => q.refetch()}>{t('admin.bkp_retry')}</Button>}>{errorMessage(q.error)}</Alert>;
  }
  const d = q.data;
  return (
    <div className="space-y-5">
      {d.running && <Alert tone="info">{t('admin.bks_running')}</Alert>}
      {!d.running && d.last && !d.last.ok && <Alert tone="danger">{t('admin.bks_last_failed', { when: fmtRelative(d.last.at, lang), error: d.last.error ?? '' })}</Alert>}
      {!d.settings.has_passphrase && <Alert tone="warning">{t('admin.bks_need_pass')}</Alert>}
      <SettingsCard s={d.settings} />
      <Copies d={d} />
      <RestoreCard />
    </div>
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
  const [pass, setPass] = useState('');
  const [changing, setChanging] = useState(!s.has_passphrase);
  useEffect(() => { setSchedule(s.schedule); setHour(s.hour); setKeep(s.keep); setChanging(!s.has_passphrase); }, [s.schedule, s.hour, s.keep, s.has_passphrase]);
  const save = useMutation({
    mutationFn: () => api('PUT', `${BASE}/settings`, { schedule, hour, keep, ...(pass ? { passphrase: pass } : {}) }),
    onSuccess: () => { setPass(''); toast(t('admin.bks_saved')); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const passShort = pass !== '' && [...pass].length < 12;
  const dirty = schedule !== s.schedule || hour !== s.hour || keep !== s.keep || pass !== '';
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
          <div className="flex justify-end">
            <Button type="submit" variant="primary" icon={<Save />} loading={save.isPending} disabled={!dirty || passShort || (schedule !== 'off' && !s.has_passphrase && !pass)}>{t('admin.save')}</Button>
          </div>
        </form>
      </CardBody>
    </Card>
  );
}

/** The backups on this server: download or delete. */
function Copies({ d }: { d: BackupsAnswer }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const del = useDeleteAction();
  const cols: Column<BackupFile>[] = [
    { key: 'name', header: t('admin.bks_col_name'), cell: (b) => <span className="break-all font-mono text-xs">{b.name}</span> },
    { key: 'type', header: t('admin.bks_col_type'), cell: (b) => <Badge tone={b.auto ? 'info' : 'neutral'}>{t(b.auto ? 'admin.bks_auto' : 'admin.bks_manual')}</Badge> },
    { key: 'created', header: t('admin.bks_col_created'), sortValue: (b) => b.created_at, cell: (b) => <span title={dateTime(b.created_at)}>{fmtRelative(b.created_at, lang)}</span> },
    { key: 'size', header: t('admin.bks_col_size'), align: 'right', sortValue: (b) => b.size, cell: (b) => <span className="tabular">{fmtBytes(b.size)}</span> },
    actionsColumn(t('admin.actions'), (b) => (
      <Menu label={t('admin.actions')} items={[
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
      <CardHeader icon={<Server />} accent="blue" title={t('admin.bks_list')} description={t('admin.bks_list_desc', { dir: d.dir })} />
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
