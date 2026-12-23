import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Circle, CircleSlash, Loader2, X } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { HOST_KEY_FILES, installRequest, readFingerprint, takesFingerprint } from '../lib/hostFingerprint';
import { Alert, Button, CopyField, Field, Input, Modal, Segmented } from '../components/ui';

// Adding a load balancer by IP and root password (panel/internal/streamlink/install.go,
// #65): the panel installs it over SSH and shows each step. The password goes to the
// panel once and is used only for that SSH login. IP and password are enough (the owner's
// decision of 19 Dec 2026): the panel accepts the SSH host key the server shows on first use and
// saves it. Under "Advanced (optional)" the operator may give the fingerprint read in the
// provider's console; the panel then checks the key before the password is sent
// (lib/hostFingerprint.ts). A server with a saved key is checked against that key and gets no
// fingerprint field. The one-line command stays as a second way for servers the panel cannot
// reach over SSH. A proxy server (#191) is added the same way: the role picker on top.

interface Step { key: string; status: 'pending' | 'running' | 'done' | 'skipped' | 'failed'; detail?: string }
export interface InstallJob {
  id: string; server_id: number; kind: 'add' | 'update'; host: string; port: number;
  status: 'running' | 'done' | 'failed' | 'cancelled'; steps: Step[]; error?: string; detail?: string; host_key?: string;
  host_key_first_use?: boolean; // the key was accepted on first use, not checked against a fingerprint
}
interface Enrollment { code: string; command: string; expires_at: string }

const ERRORS = ['wrong_password', 'unreachable', 'host_key_changed', 'host_key_mismatch', 'record_changed', 'unsupported_os', 'panel_here', 'no_internet', 'bad_signature',
  'bad_package', 'not_published', 'enroll_failed', 'not_started', 'not_connected', 'cancelled', 'timeout'];

function StepIcon({ s }: { s: Step['status'] }) {
  switch (s) {
    case 'done': return <Check className="size-4 text-success" aria-hidden />;
    case 'running': return <Loader2 className="size-4 animate-spin text-primary" aria-hidden />;
    case 'failed': return <X className="size-4 text-danger" aria-hidden />;
    case 'skipped': return <CircleSlash className="size-4 text-muted" aria-hidden />;
    default: return <Circle className="size-4 text-muted" aria-hidden />;
  }
}

function Progress({ job }: { job: InstallJob }) {
  const { t } = useI18n();
  const known = job.error && ERRORS.includes(job.error) ? job.error : 'failed';
  // a key that did not match: the job names the kind of key the server offered, nothing more
  const kind = known === 'host_key_mismatch' && job.detail && Object.hasOwn(HOST_KEY_FILES, job.detail) ? job.detail : null;
  return (
    <div className="space-y-4">
      <ol className="space-y-2" aria-live="polite">
        {job.steps.map((s) => (
          <li key={s.key} className="flex items-start gap-2.5 text-sm">
            <span className="mt-0.5"><StepIcon s={s.status} /></span>
            <span className="min-w-0">
              <span className={s.status === 'pending' ? 'text-muted' : 'text-text'}>{t(`admin.srv_step_${s.key}`)}</span>
              <span className="sr-only"> – {t(`admin.srv_step_state_${s.status}`)}</span>
              {s.detail && <span className="ml-2 text-xs text-muted">{s.detail}</span>}
            </span>
          </li>
        ))}
      </ol>
      {job.host_key && job.steps[0]?.status === 'done' && (job.host_key_first_use
        ? <Alert tone="info"><p className="[overflow-wrap:anywhere]">{t('admin.srv_host_key_first_use', { fp: job.host_key })}</p></Alert>
        : <p className="text-xs text-muted [overflow-wrap:anywhere]">{t('admin.srv_host_key', { fp: job.host_key })}</p>)}
      {job.status === 'done' && <Alert tone="success">{t(job.kind === 'add' ? 'admin.srv_done_add' : 'admin.srv_done_update')}</Alert>}
      {(job.status === 'failed' || job.status === 'cancelled') && (
        <Alert tone={job.status === 'cancelled' ? 'warning' : 'danger'}>
          <p>{t(`admin.srv_err_${known}`, { host: job.host, port: String(job.port) })}</p>
          {kind ? <p className="mt-1 break-words text-xs opacity-80">{t('admin.srv_host_key_kind', { kind, file: HOST_KEY_FILES[kind] })}</p>
            : job.detail && known !== 'host_key_mismatch' && <p className="mt-1 break-words text-xs opacity-80">{job.detail}</p>}
        </Alert>
      )}
    </div>
  );
}

/** The command for a server the panel cannot reach over SSH: a server row and its one-time code. */
function CommandView({ onBack, role }: { onBack: () => void; role: 'lb' | 'proxy' }) {
  const { t, lang } = useI18n();
  const qc = useQueryClient();
  const [name, setName] = useState('');
  const [host, setHost] = useState('');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [e, setE] = useState<Enrollment | null>(null);
  if (e) {
    return (
      <div className="space-y-4">
        <p className="text-sm text-muted">{t('admin.es_enroll_desc')}</p>
        <CopyField label={t('admin.es_enroll_command')} value={e.command} copyLabel={t('admin.copy')} copiedLabel={t('admin.copied')} />
        <Alert tone="info">{t('admin.es_enroll_once', { when: fmtRelative(e.expires_at, lang) })}</Alert>
      </div>
    );
  }
  const h = host.trim().replace(/^\[|\]$/g, '');
  const create = async () => {
    setBusy(true); setErr(null);
    try {
      // the panel makes the play address (http without a play domain, as over SSH)
      setE(await api<Enrollment>('POST', '/api/admin/engine/servers', { name: name.trim() || h, host: h, relay_addr: '', capacity: 0, role }));
      await qc.invalidateQueries({ queryKey: ['engine-servers'] });
    } catch (x) { setErr(x instanceof Error ? x.message : String(x)); } finally { setBusy(false); }
  };
  return (
    <div className="space-y-4">
      <p className="text-sm text-muted">{t('admin.srv_cmd_desc')}</p>
      {err && <Alert tone="danger">{err}</Alert>}
      <Field label={t('admin.srv_host')}>{(id) => <Input id={id} value={host} autoComplete="off" placeholder="203.0.113.10" onChange={(x) => setHost(x.target.value)} />}</Field>
      <Field label={t('admin.srv_name')} hint={t('admin.srv_name_hint_cmd')}>{(id) => <Input id={id} value={name} maxLength={100} onChange={(x) => setName(x.target.value)} />}</Field>
      <div className="flex flex-wrap justify-between gap-2">
        <Button type="button" variant="ghost" onClick={onBack}>{t('admin.srv_back_ssh')}</Button>
        <Button type="button" variant="primary" disabled={!h} loading={busy} onClick={() => void create()}>{t('admin.srv_cmd_create')}</Button>
      </div>
    </div>
  );
}

/** Add a load balancer (no server) or update the agent of one installed over SSH. */
export function LbInstallModal({ server, onClose }: { server?: { id: number; name: string; ssh_host: string; ssh_port: number; ssh_pinned?: boolean }; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [view, setView] = useState<'form' | 'command'>('form');
  const [name, setName] = useState('');
  const [host, setHost] = useState(server?.ssh_host ?? '');
  const [port, setPort] = useState(String(server?.ssh_port ?? 22));
  const [password, setPassword] = useState('');
  // the SHA256 fingerprint of the server's SSH host key, from the provider's console: optional,
  // offered for every new server and for one without a saved key; not a secret, so "Try again" keeps it
  const [fingerprint, setFingerprint] = useState('');
  const [fpTouched, setFpTouched] = useState(false);
  const askFp = takesFingerprint(server);
  const [advanced, setAdvanced] = useState(false);
  const fp = readFingerprint(fingerprint);
  const [role, setRole] = useState<'lb' | 'proxy'>('lb');
  const [busy, setBusy] = useState(false);
  const [err, setErr] = useState<string | null>(null);
  const [jobID, setJobID] = useState<string | null>(null);
  const job = useQuery({
    queryKey: ['engine-install', jobID], enabled: !!jobID, retry: false,
    queryFn: () => api<InstallJob>('GET', `/api/admin/engine/install/${jobID}`),
    refetchInterval: (q) => (q.state.data && q.state.data.status !== 'running' ? false : 1000),
  });
  const j = job.data;
  const running = !!jobID && (!j || j.status === 'running');
  const finished = !!j && j.status !== 'running';
  useEffect(() => { if (finished) void qc.invalidateQueries({ queryKey: ['engine-servers'] }); }, [finished, qc]);

  const req = installRequest(server, { name, host, port, password, fingerprint, role });
  const start = async () => {
    if (!req) return;
    setBusy(true); setErr(null);
    try {
      const r = await api<{ job: InstallJob }>('POST', req.path, req.body);
      setPassword(''); // not kept in the page either
      setJobID(r.job.id);
      await qc.invalidateQueries({ queryKey: ['engine-servers'] });
    } catch (x) {
      setErr(x instanceof ApiError || x instanceof Error ? x.message : String(x));
    } finally { setBusy(false); }
  };
  const cancel = async () => { if (jobID) await api('DELETE', `/api/admin/engine/install/${jobID}`).catch(() => undefined); };
  const retry = () => { setJobID(null); setPassword(''); };
  const close = () => { setPassword(''); onClose(); };

  const title = server ? t('admin.srv_update_title', { name: server.name }) : view === 'command' ? t('admin.srv_cmd_title')
    : role === 'proxy' ? t('admin.srv_add_proxy_title') : t('admin.srv_add_title');
  const ready = !!req;
  const fpError = askFp && fp.problem && fp.problem !== 'empty' && (fpTouched || fp.problem !== 'incomplete')
    ? t(`admin.srv_fingerprint_err_${fp.problem}`) : null;
  let footer;
  if (jobID) {
    footer = running
      ? <Button variant="secondary" onClick={() => void cancel()}>{t('admin.srv_cancel_install')}</Button>
      : <>
        {j && j.status !== 'done' && <Button variant="secondary" onClick={retry}>{t('admin.srv_try_again')}</Button>}
        <Button variant="primary" onClick={close}>{t('admin.close')}</Button>
      </>;
  } else if (view === 'form') {
    footer = <>
      <Button type="button" variant="secondary" onClick={close}>{t('admin.cancel')}</Button>
      <Button type="submit" variant="primary" disabled={!ready} loading={busy}>{server ? t('admin.srv_update_go') : t('admin.srv_install_go')}</Button>
    </>;
  }
  return (
    <Modal open onClose={running ? () => undefined : close} title={title} footer={footer}
      description={jobID ? t('admin.srv_progress_desc', { host: j?.host ?? host }) : view === 'form' ? (server ? t('admin.srv_update_desc') : t('admin.srv_add_desc')) : undefined}
      onSubmit={!jobID && view === 'form' ? (e) => { e.preventDefault(); if (ready && !busy) void start(); } : undefined}>
      {jobID ? (j ? <Progress job={j} /> : <p className="text-sm text-muted">{t('admin.srv_starting')}</p>)
        : view === 'command' ? <CommandView onBack={() => setView('form')} role={role} />
        : <div className="space-y-4">
          {err && <Alert tone="danger">{err}</Alert>}
          {!server && <Field label={t('admin.srv_role')} hint={t(role === 'proxy' ? 'admin.srv_role_proxy_hint' : 'admin.srv_role_lb_hint')}>
            {() => <Segmented<'lb' | 'proxy'> value={role} onChange={setRole} options={[
              { value: 'lb', label: t('admin.srv_role_lb') }, { value: 'proxy', label: t('admin.srv_role_proxy') }]} />}
          </Field>}
          {!server && <div className="grid gap-4 sm:grid-cols-[1fr_7rem]">
            <Field label={t('admin.srv_host')}>{(id) => <Input id={id} value={host} autoComplete="off" placeholder="203.0.113.10" onChange={(e) => setHost(e.target.value)} />}</Field>
            <Field label={t('admin.srv_ssh_port')}>{(id) => <Input id={id} type="number" min={1} max={65535} value={port} onChange={(e) => setPort(e.target.value)} />}</Field>
          </div>}
          {server && <p className="text-sm text-muted">{t('admin.srv_update_host', { host: `${server.ssh_host}:${server.ssh_port}` })}</p>}
          <Field label={t('admin.srv_password')} hint={t('admin.srv_password_hint')}>
            {(id) => <Input id={id} type="password" value={password} autoComplete="new-password" onChange={(e) => setPassword(e.target.value)} />}
          </Field>
          {!server && <Field label={t('admin.srv_name')} hint={t('admin.srv_name_hint')}>
            {(id) => <Input id={id} value={name} maxLength={100} onChange={(e) => setName(e.target.value)} />}
          </Field>}
          {askFp && <details className="rounded-lg border border-border p-4 text-sm" open={advanced || !!fpError}
            onToggle={(e) => setAdvanced(e.currentTarget.open)}>
            <summary className="cursor-pointer font-medium text-text">{t('admin.srv_advanced')}</summary>
            <div className="mt-4 space-y-4">
              <p className="text-xs text-muted">{t(server ? 'admin.srv_fingerprint_optional_update' : 'admin.srv_fingerprint_optional')}</p>
              <Field label={t('admin.srv_fingerprint')} hint={t('admin.srv_fingerprint_hint')} error={fpError}>
                {(id) => <Input id={id} value={fingerprint} className="font-mono text-[13px]" placeholder="SHA256:…" autoComplete="off" autoCapitalize="off"
                  autoCorrect="off" spellCheck={false} aria-invalid={!!fpError} onBlur={() => setFpTouched(true)}
                  onChange={(e) => { setFingerprint(e.target.value); setFpTouched(false); }} />}
              </Field>
              <div className="text-xs text-muted">
                <p className="font-medium text-text">{t('admin.srv_fingerprint_how')}</p>
                <ol className="mt-2 list-decimal space-y-1.5 pl-5">
                  <li>{t('admin.srv_fingerprint_how_1')}</li>
                  <li>{t('admin.srv_fingerprint_how_2')}
                    <code className="mt-1 block rounded-md bg-surface-2 px-2 py-1.5 font-mono break-all text-text select-all">ssh-keygen -lf /etc/ssh/ssh_host_ed25519_key.pub</code>
                  </li>
                  <li>{t('admin.srv_fingerprint_how_3')}</li>
                </ol>
                <p className="mt-2">{t('admin.srv_fingerprint_how_why')}</p>
              </div>
            </div>
          </details>}
          {!server && <p className="text-sm">
            <button type="button" className="text-primary hover:underline" onClick={() => setView('command')}>{t('admin.srv_use_command')}</button>
          </p>}
        </div>}
    </Modal>
  );
}
