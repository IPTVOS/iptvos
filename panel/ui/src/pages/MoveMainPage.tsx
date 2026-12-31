import { useState, type ReactNode } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import {
  ArrowRight, CalendarClock, CircleCheck, DatabaseBackup, Download, ExternalLink, Globe, KeyRound, ListChecks, Loader2, Network, Server, Trash2, Truck, XCircle,
} from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fmtBytes, fmtRelative } from '../lib/format';
import {
  copyCommand, installCommand, moveStep, moveView, movedTarget, reachedCount, validAddress, type MoveAnswer, type MoveRecordDNS, type MoveServer,
} from '../lib/move';
import {
  Alert, Badge, Button, Card, CardBody, CardHeader, CopyField, DataTable, Field, Input, PageHeader, PasswordInput, Skeleton, buttonClass,
  errorMessage, useConfirm, useToast, type Column, type Tone,
} from '../components/ui';

// Maintenance › Move Main (#147, owner only): moving the panel to another server step by step –
// what is needed, the move's backup and its one-time code, the new server's command, the take-over
// (the new Main claims the move: the old one tells its load balancers and stops), the DNS switch
// and the old server's removal. The same page on the new server takes the code (a restored copy of
// a prepared move) and shows which load balancers reached it. The API is admin/mainmove.go.

const KEY = ['move'];
const BASE = '/api/admin/move';

export function MoveMainPage() {
  const { t } = useI18n();
  const { isOwner } = useAuth();
  return (
    <>
      <PageHeader title={t('admin.mv_title')} description={t('admin.mv_sub')} />
      {!isOwner ? <Alert tone="info">{t('admin.mv_owner_only')}</Alert> : <MoveBody />}
    </>
  );
}

function useMove() {
  return useQuery({
    queryKey: KEY, queryFn: () => api<MoveAnswer>('GET', BASE),
    refetchInterval: (q) => {
      const d = q.state.data;
      if (!d) return 30_000;
      if (d.backup_running) return 3000;
      const v = moveView(d);
      return v === 'prepared' || v === 'arrived' ? 5000 : 30_000;
    },
  });
}

function MoveBody() {
  const { t } = useI18n();
  const q = useMove();
  // the code of the move prepared in this browser just now: shown once, never fetched again
  const [code, setCode] = useState<string | null>(null);
  if (q.isPending) return <div className="space-y-5" aria-busy="true"><Skeleton className="h-40 w-full" /><Skeleton className="h-64 w-full" /></div>;
  if (q.isLoadingError) {
    return <Alert tone="danger" title={t('admin.mv_load_failed')} action={<Button size="sm" onClick={() => q.refetch()}>{t('admin.bkp_retry')}</Button>}>{errorMessage(q.error)}</Alert>;
  }
  const d = q.data;
  switch (moveView(d)) {
    case 'claim': return <ClaimView d={d} />;
    case 'moved': return <MovedView d={d} />;
    case 'arrived': return <ArrivedView d={d} />;
    default: return <Wizard d={d} code={code} onCode={setCode} />;
  }
}

type StepState = 'done' | 'now' | 'later';

/** One step of the wizard: its number, title and where the move stands. */
function Step({ n, title, description, icon, state, children }: {
  n: number; title: string; description?: ReactNode; icon: ReactNode; state: StepState; children?: ReactNode;
}) {
  const { t } = useI18n();
  const tone: Record<StepState, Tone> = { done: 'success', now: 'info', later: 'neutral' };
  return (
    <Card>
      <CardHeader icon={icon} accent={state === 'done' ? 'green' : state === 'now' ? 'blue' : 'slate'} title={`${n}. ${title}`} description={description}
        actions={<Badge tone={tone[state]} dot={state === 'now'}>{t(`admin.mv_state_${state}`)}</Badge>} />
      {children && <CardBody className="space-y-4">{children}</CardBody>}
    </Card>
  );
}

function stateOf(n: number, current: number): StepState {
  return n < current ? 'done' : n === current ? 'now' : 'later';
}

function Wizard({ d, code, onCode }: { d: MoveAnswer; code: string | null; onCode: (c: string | null) => void }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const step = moveStep(d);
  const m = d.move;
  const [addr, setAddr] = useState('');
  const [pass, setPass] = useState('');
  const prepare = useMutation({
    mutationFn: () => api<{ code: string }>('POST', BASE, { new_address: addr.trim(), passphrase: pass }),
    onSuccess: (r) => { onCode(r.code); setPass(''); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const cancel = useMutation({
    mutationFn: () => api('POST', `${BASE}/cancel`),
    onSuccess: () => { onCode(null); toast(t('admin.mv_cancelled')); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const addrBad = addr.trim() !== '' && !validAddress(addr);
  const newAddr = m?.new_address ?? (validAddress(addr) ? addr.trim() : '203.0.113.10');
  const backup = d.backup_file?.name ?? m?.backup ?? '';
  const askCancel = async () => {
    if (await confirm({ title: t('admin.mv_cancel_title'), description: t('admin.mv_cancel_desc'), confirmLabel: t('admin.mv_cancel'), cancelLabel: t('admin.cancel'), danger: true })) cancel.mutate();
  };
  return (
    <div className="space-y-5">
      <Step n={1} title={t('admin.mv_s1')} description={t('admin.mv_s1_desc')} icon={<ListChecks />} state={stateOf(1, step)}>
        <ul className="max-w-3xl list-disc space-y-1.5 pl-5 text-sm text-text-2">
          <li>{t('admin.mv_pre_server')}</li>
          <li>{t('admin.mv_pre_ip')}</li>
          <li>{t('admin.mv_pre_dns')}</li>
          <li className="font-medium text-text">{t('admin.mv_pre_files')}</li>
          <li>{t('admin.mv_pre_window')}</li>
        </ul>
        <Alert tone="info" title={t('admin.mv_viewers_title')}
          action={<Link to="/incidents?tab=maintenance" className={buttonClass({ size: 'sm' })}><CalendarClock className="size-4" aria-hidden />{t('admin.mv_announce')}</Link>}>
          {t('admin.mv_viewers')}
        </Alert>
        {!d.engine && <Alert tone="warning">{t('admin.mv_no_engine')}</Alert>}
      </Step>

      <Step n={2} title={t('admin.mv_s2')} description={t('admin.mv_s2_desc')} icon={<DatabaseBackup />} state={m ? stateOf(2, step) : 'now'}>
        {!m ? (
          <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (validAddress(addr) && pass) prepare.mutate(); }}>
            {d.has_passphrase === false && (
              <Alert tone="warning" action={<Link to="/backups" className={buttonClass({ size: 'sm' })}>{t('admin.nav_backups')}<ArrowRight className="size-4" aria-hidden /></Link>}>
                {t('admin.mv_need_pass')}
              </Alert>
            )}
            <div className="grid items-start gap-4 sm:grid-cols-2">
              <Field label={t('admin.mv_address')} hint={t('admin.mv_address_hint')} error={addrBad ? t('error.move_bad_address') : null}>
                {(id) => <Input id={id} value={addr} onChange={(e) => setAddr(e.target.value)} placeholder="203.0.113.10" autoComplete="off" spellCheck={false} aria-invalid={addrBad} />}
              </Field>
              <Field label={t('admin.mv_passphrase')} hint={t('admin.mv_passphrase_hint')}>
                {(id) => <PasswordInput id={id} value={pass} onChange={setPass} autoComplete="off" showLabel={t('admin.show')} hideLabel={t('admin.hide')} disabled={d.has_passphrase === false} />}
              </Field>
            </div>
            <div className="flex justify-end">
              <Button type="submit" variant="primary" icon={<DatabaseBackup />} loading={prepare.isPending}
                disabled={!validAddress(addr) || !pass || d.has_passphrase === false || d.backup_running}>{t('admin.mv_prepare')}</Button>
            </div>
          </form>
        ) : (
          <>
            {code ? (
              <Alert tone="warning" title={t('admin.mv_code_title')}>
                <div className="mt-2 space-y-2">
                  <CopyField label={t('admin.mv_code')} value={code} secret copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
                  <p className="text-[13px]">{t('admin.mv_code_once', { when: dateTime(m.expires_at) })}</p>
                </div>
              </Alert>
            ) : (
              <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_code_hidden', { when: dateTime(m.expires_at) })}</p>
            )}
            {m.voided && <Alert tone="danger">{t('admin.mv_voided')}</Alert>}
            {d.backup_error ? (
              <Alert tone="danger" title={t('admin.mv_backup_failed')}>{d.backup_error}</Alert>
            ) : d.backup_file ? (
              <div className="flex flex-wrap items-center gap-3 rounded-lg border border-border p-4 text-sm">
                <CircleCheck className="size-5 shrink-0 text-success" aria-hidden />
                <div className="min-w-0 flex-1">
                  <p className="font-medium break-all text-text">{d.backup_file.name}</p>
                  <p className="text-xs text-muted">{fmtBytes(d.backup_file.size)} · {fmtRelative(d.backup_file.created_at, lang)} · {t('admin.mv_backup_where', { dir: d.backup_dir ?? '' })}</p>
                </div>
                <a className={buttonClass({ size: 'sm' })} href={`/api/admin/backups/${encodeURIComponent(d.backup_file.name)}/download`}><Download className="size-4" aria-hidden />{t('admin.download')}</a>
              </div>
            ) : (
              <p className="flex items-center gap-2 text-sm text-text-2" role="status"><Loader2 className="size-4 text-primary motion-safe:animate-spin" aria-hidden />{t('admin.mv_backup_running', { name: backup })}</p>
            )}
            {!!d.backup_missing && <Alert tone="warning">{t('admin.bks_missing', { n: d.backup_missing, file: d.backup_missing_first ?? '' })}</Alert>}
            <div className="flex justify-end">
              <Button variant="ghost" icon={<XCircle />} loading={cancel.isPending} onClick={askCancel}>{t('admin.mv_cancel_btn')}</Button>
            </div>
          </>
        )}
      </Step>

      <Step n={3} title={t('admin.mv_s3')} description={t('admin.mv_s3_desc')} icon={<Server />} state={stateOf(3, step)}>
        {step >= 3 && m ? (
          <>
            <CopyField label={t('admin.mv_copy_cmd')} value={copyCommand(d.backup_dir ?? '/var/lib/iptvos/core/backups', backup, newAddr, d.release_token)} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
            <CopyField label={t('admin.mv_install_cmd')} value={installCommand(newAddr, backup, d.release_token)} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
            {d.release_token && <Alert tone="info">{t('admin.mv_token')}</Alert>}
            <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_install_note')}</p>
          </>
        ) : <p className="text-sm text-muted">{t('admin.mv_after_backup')}</p>}
      </Step>

      <Step n={4} title={t('admin.mv_s4')} description={t('admin.mv_s4_desc')} icon={<KeyRound />} state={stateOf(4, step)}>
        {step >= 3 ? (
          <>
            <CopyField label={t('admin.mv_finish_cmd')} value="sudo iptvos move finish" copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
            <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_finish_note')}</p>
            <p className="flex items-center gap-2 text-sm text-text-2" role="status"><Loader2 className="size-4 text-primary motion-safe:animate-spin" aria-hidden />{t('admin.mv_waiting')}</p>
            <ByHand d={d} />
          </>
        ) : <p className="text-sm text-muted">{t('admin.mv_after_install')}</p>}
      </Step>

      <Step n={5} title={t('admin.mv_s5')} description={t('admin.mv_s5_desc')} icon={<Globe />} state={stateOf(5, step)}>
        <DnsText d={d} addr={newAddr} known={!!m || validAddress(addr)} />
      </Step>

      <Step n={6} title={t('admin.mv_s6')} description={t('admin.mv_s6_desc')} icon={<Trash2 />} state={stateOf(6, step)}>
        <RetireText />
      </Step>
    </div>
  );
}

/** The old Main stops by hand: the new one is installed but cannot reach it (or the engine is off). */
function ByHand({ d }: { d: MoveAnswer }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const confirm = useConfirm();
  const [open, setOpen] = useState(false);
  const [url, setUrl] = useState('');
  const ok = /^https?:\/\/[^\s/]+\/?$/i.test(url.trim());
  const finish = useMutation({
    mutationFn: () => api<{ told: number }>('POST', `${BASE}/finish`, { panel_url: url.trim() }),
    onSuccess: (r) => { toast(t('admin.mv_marked', { n: r.told })); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const ask = async () => {
    if (await confirm({ title: t('admin.mv_byhand_title'), description: t('admin.mv_byhand_desc', { url: url.trim() }), confirmLabel: t('admin.mv_byhand_confirm'), cancelLabel: t('admin.cancel'), danger: true })) finish.mutate();
  };
  return (
    <div className="border-t border-border pt-4">
      <button type="button" className="text-sm font-medium text-primary hover:underline" aria-expanded={open} onClick={() => setOpen(!open)}>{t('admin.mv_byhand_toggle')}</button>
      {open && (
        <div className="mt-3 space-y-4">
          <p className="max-w-3xl text-sm text-text-2">{t(d.engine ? 'admin.mv_byhand_text' : 'admin.mv_byhand_text_noengine')}</p>
          <div className="grid items-start gap-4 sm:grid-cols-[minmax(0,1fr)_auto]">
            <Field label={t('admin.mv_new_panel')} hint={t('admin.mv_new_panel_hint')}>
              {(id) => <Input id={id} value={url} onChange={(e) => setUrl(e.target.value)} placeholder="https://panel.example.com" spellCheck={false} />}
            </Field>
            <Button variant="danger" className="sm:mt-[26px]" disabled={!ok} loading={finish.isPending} onClick={ask}>{t('admin.mv_byhand_btn')}</Button>
          </div>
        </div>
      )}
    </div>
  );
}

/** known: false while the address shown is only the example of the empty field */
function DnsText({ d, addr, known = true }: { d: MoveAnswer; addr: string; known?: boolean }) {
  const { t } = useI18n();
  let host = '';
  try { host = d.panel_url ? new URL(d.panel_url).hostname : ''; } catch { host = ''; }
  return (
    <>
      <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_dns_text', { ip: addr })}</p>
      {host && <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_dns_panel', { host })}</p>}
      <ManagedRecords d={d} addr={addr} known={known} />
      <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_dns_play')} <Link to="/settings#streaming" className="font-medium text-primary hover:underline">{t('admin.mv_dns_play_link')}</Link></p>
    </>
  );
}

/** The records the panel manages itself: which still name the old server, and where they are changed. */
function ManagedRecords({ d, addr, known }: { d: MoveAnswer; addr: string; known: boolean }) {
  const { t } = useI18n();
  const records = d.dns_records ?? [];
  // a record holds an address: a host name entered for the new server says nothing about it
  const isIP = known && /^[\d.]+$|:/.test(addr);
  if (records.length === 0) return null;
  const cols: Column<MoveRecordDNS>[] = [
    { key: 'host', header: t('admin.mv_rec_host'), cell: (r) => <span className="font-medium break-all">{r.host}</span> },
    { key: 'now', header: t('admin.mv_rec_now'), width: '11rem', cell: (r) => <span className="tabular break-all text-text-2">{r.target || '–'}</span> },
    { key: 'state', header: t('admin.col_status'), width: '9rem',
      cell: (r) => isIP ? <Badge tone={r.target === addr ? 'success' : 'warning'}>{t(r.target === addr ? 'admin.mv_rec_ok' : 'admin.mv_rec_change')}</Badge> : <span className="text-muted">–</span> },
  ];
  return (
    <div className="space-y-3">
      <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_rec_text', { ip: addr })} <Link to="/settings#domains" className="font-medium text-primary hover:underline">{t('admin.mv_rec_link')}</Link></p>
      {isIP && d.dns_main_ip && d.dns_main_ip !== addr && <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_rec_main_ip', { ip: d.dns_main_ip })}</p>}
      <div className="overflow-hidden rounded-lg border border-border"><DataTable rows={records} columns={cols} rowKey={(r) => r.host} pageSize={10} /></div>
    </div>
  );
}

function RetireText() {
  const { t } = useI18n();
  return (
    <>
      <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_retire_text')}</p>
      <CopyField label={t('admin.mv_retire_cmd')} value="sudo iptvos uninstall" copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
      <Alert tone="info" title={t('admin.mv_rollback_title')}>{t('admin.mv_rollback')}</Alert>
    </>
  );
}

/** The new server, restored from a move's backup: take over with the code. */
function ClaimView({ d }: { d: MoveAnswer }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [code, setCode] = useState('');
  const claim = useMutation({
    mutationFn: () => api<{ told: number; servers: number }>('POST', `${BASE}/claim`, { code }),
    onSuccess: (r) => { setCode(''); toast(t('admin.mv_claimed', { told: r.told, servers: r.servers })); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const m = d.move!;
  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<KeyRound />} accent="blue" title={t('admin.mv_claim_title')} description={t('admin.mv_claim_desc', { from: m.source_url || '–' })} />
        <CardBody>
          {!d.engine ? <Alert tone="warning">{t('error.move_engine_off')}</Alert> : (
            <form className="space-y-4" onSubmit={(e) => { e.preventDefault(); if (code.trim()) claim.mutate(); }}>
              <div className="grid items-start gap-4 sm:grid-cols-[minmax(0,1fr)_auto]">
                <Field label={t('admin.mv_code')} hint={t('admin.mv_claim_hint')}>
                  {(id) => <Input id={id} value={code} onChange={(e) => setCode(e.target.value)} className="font-mono" autoComplete="off" spellCheck={false} placeholder="XXXX-XXXX-XXXX-XXXX-XXXX-XXXX" />}
                </Field>
                <Button type="submit" variant="primary" icon={<Truck />} className="sm:mt-[26px]" loading={claim.isPending} disabled={!code.trim()}>{t('admin.mv_claim_btn')}</Button>
              </div>
              <p className="max-w-3xl text-sm text-text-2">{t('admin.mv_claim_note')}</p>
            </form>
          )}
        </CardBody>
      </Card>
    </div>
  );
}

/** The old Main after the move. */
function MovedView({ d }: { d: MoveAnswer }) {
  const { t } = useI18n();
  const m = d.move!;
  const target = m.new_panel ? movedTarget(m.new_panel, window.location) : null;
  return (
    <div className="space-y-5">
      <Alert tone="warning" title={t('admin.mv_moved_title')}
        action={target ? <a href={target} className={buttonClass({ variant: 'primary', size: 'sm' })}><ExternalLink className="size-4" aria-hidden />{t('admin.mv_open_new')}</a> : undefined}>
        {t('admin.mv_moved_text', { url: m.new_panel ?? '', when: m.moved_at ? dateTime(m.moved_at) : '' })}
        {m.by_hand && <> {t('admin.mv_moved_byhand')}</>}
      </Alert>
      <Step n={5} title={t('admin.mv_s5')} description={t('admin.mv_s5_desc')} icon={<Globe />} state="now">
        <p className="text-sm text-text-2">{t('admin.mv_told', { n: m.told })}</p>
        <DnsText d={d} addr={m.new_address} />
      </Step>
      <Step n={6} title={t('admin.mv_s6')} description={t('admin.mv_s6_desc')} icon={<Trash2 />} state="now">
        <RetireText />
      </Step>
    </div>
  );
}

/** The new Main after the take-over: which load balancers reached it. */
function ArrivedView({ d }: { d: MoveAnswer }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const m = d.move!;
  const here = (d.link_url ?? '').replace(/^https:\/\//, '').replace(/:8444$/, '');
  const { reached, total } = reachedCount(d.servers);
  const close = useMutation({
    mutationFn: () => api('POST', `${BASE}/cancel`),
    onSuccess: () => { toast(t('admin.mv_closed')); qc.invalidateQueries({ queryKey: KEY }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const cols: Column<MoveServer>[] = [
    { key: 'name', header: t('admin.mv_col_server'), cell: (s) => <span className="font-medium">{s.name}</span> },
    {
      key: 'state', header: t('admin.mv_col_state'), width: '12rem',
      cell: (s) => <Badge tone={s.reached ? 'success' : 'warning'} dot>{t(s.reached ? 'admin.mv_reached' : 'admin.mv_not_yet')}</Badge>,
    },
    {
      key: 'report', header: t('admin.mv_col_report'), hideBelow: 'md', width: '12rem',
      cell: (s) => <span className="text-text-2 tabular-nums">{s.last_report_at ? fmtRelative(s.last_report_at, lang) : '–'}</span>,
    },
    {
      key: 'next', header: t('admin.mv_col_next'),
      cell: (s) => s.reached ? <span className="text-muted">–</span> : (
        <span className="text-[13px] text-text-2">{t(s.protocol > 0 && s.protocol < 24 ? 'admin.mv_lb_old' : 'admin.mv_lb_wait')} <code className="font-mono text-xs break-all">sudo iptvos main-address {here}</code></span>
      ),
    },
  ];
  return (
    <div className="space-y-5">
      <Alert tone="success" title={t('admin.mv_arrived_title')}
        action={<Button size="sm" variant="ghost" loading={close.isPending} onClick={() => close.mutate()}>{t('admin.mv_close')}</Button>}>
        {t('admin.mv_arrived_text', { from: m.source_url, when: m.arrived_at ? dateTime(m.arrived_at) : '' })}
      </Alert>
      <Card>
        <CardHeader icon={<Network />} accent="blue" title={t('admin.mv_lbs_title')} description={t('admin.mv_lbs_desc', { reached, total })} />
        {total === 0 ? <CardBody><p className="text-sm text-muted">{t('admin.mv_lbs_none')}</p></CardBody>
          : <DataTable rows={d.servers ?? []} columns={cols} rowKey={(s) => String(s.id)} />}
      </Card>
      <Step n={5} title={t('admin.mv_s5')} description={t('admin.mv_s5_desc')} icon={<Globe />} state="now">
        <DnsText d={d} addr={here || m.new_address} />
      </Step>
      <Step n={6} title={t('admin.mv_s6')} description={t('admin.mv_s6_desc_new')} icon={<Trash2 />} state="now">
        <RetireText />
      </Step>
    </div>
  );
}

/** Every page of a panel that moved away: where it went (AppShell). */
export function MovedStrip() {
  const { t } = useI18n();
  const q = useQuery({ queryKey: ['move-state'], refetchInterval: 60_000, staleTime: 30_000,
    queryFn: () => api<{ moved: boolean; url: string }>('GET', `${BASE}/state`, undefined, { silent401: true }) });
  if (!q.data?.moved) return null;
  const target = movedTarget(q.data.url, window.location);
  return (
    <div role="status" className="mb-5 flex flex-wrap items-center gap-x-3 gap-y-2 rounded-lg border border-warning/40 bg-warning-soft px-4 py-2.5 text-sm text-text">
      <Truck className="size-4 shrink-0 text-warning" aria-hidden />
      <span className="font-medium">{t('admin.mv_strip')}</span>
      <span className="text-text-2">{target ? t('admin.mv_strip_go') : t('admin.mv_strip_dns')}</span>
      {target && <a href={target} className="ml-auto inline-flex items-center gap-1 font-medium text-primary hover:underline">{t('admin.mv_open_new')}<ArrowRight className="size-4" aria-hidden /></a>}
    </div>
  );
}
