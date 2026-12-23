import { CircleAlert, Download, ShieldCheck, TriangleAlert } from 'lucide-react';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { dateTime, fmtRelative } from '../lib/format';
import { certDaysLeft, issueFixKey, serverIssues, type CertView, type ServerIssue } from '../lib/serverPage';
import type { EngineServer } from './EngineSettings';
import { Badge, Button, Card, CardBody, CardHeader, KeyValue, KeyValueList, cn, type Tone } from '../components/ui';

// A server's errors (#183) and its certificate (#182) on its page: what is wrong, since when, what the server
// or the CA said and the step to take; the certificate it should serve and the one it reports.

const UPDATE_KINDS = new Set(['update_needed', 'update_failed']);

function IssueItem({ i, s, onUpdate }: { i: ServerIssue; s: EngineServer; onUpdate?: () => void }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const crit = i.level === 'critical';
  const canUpdate = UPDATE_KINDS.has(i.kind) && s.role !== 'main' && !!s.ssh_host && canWrite && !!onUpdate;
  return (
    <li className="flex gap-3 py-3 first:pt-0 last:pb-0">
      {crit ? <CircleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-danger" /> : <TriangleAlert aria-hidden className="mt-0.5 size-4 shrink-0 text-warning" />}
      <div className="min-w-0 flex-1 space-y-1">
        <p className="flex flex-wrap items-baseline gap-x-2 text-sm">
          <span className="font-medium text-text">{t(`admin.srv_iss_${i.kind}`, i.args)}</span>
          {i.since && <span className="text-xs text-muted" title={dateTime(i.since)}>{t('admin.srv_iss_since', { when: fmtRelative(i.since, lang) })}</span>}
        </p>
        {i.reason && UPDATE_KINDS.has(i.kind) && <p className="text-[13px] text-text-2">{t(`admin.srv_upd_reason_${i.reason}`)}</p>}
        {i.detail && <p className="break-words font-mono text-xs text-muted">{i.detail}</p>}
        <p className="text-[13px] text-text-2"><span className="font-medium text-text">{t('admin.srv_iss_next')}</span> {t(issueFixKey(i, s.role), i.args)}</p>
      </div>
      {canUpdate && <Button size="sm" icon={<Download />} onClick={onUpdate} className="shrink-0 self-start">{t('admin.srv_update_dots')}</Button>}
    </li>
  );
}

/** The server's errors, critical first; nothing when it has none. */
export function ServerIssueList({ s, onUpdate }: { s: EngineServer; onUpdate?: () => void }) {
  const { t } = useI18n();
  const list = serverIssues(s);
  if (list.length === 0) return null;
  const crit = list.some((i) => i.level === 'critical');
  return (
    <section aria-label={t('admin.srv_iss_title')} className={cn('rounded-lg border px-4 py-3', crit ? 'border-danger/30 bg-danger-soft' : 'border-warning/30 bg-warning-soft')}>
      <p className="mb-3 text-sm font-semibold text-text">{t(list.length === 1 ? 'admin.health_problems_one' : 'admin.health_problems', { n: list.length })}</p>
      <ul className="divide-y divide-border">{list.map((i, n) => <IssueItem key={`${i.kind}-${n}`} i={i} s={s} onUpdate={onUpdate} />)}</ul>
    </section>
  );
}

const certTone: Record<NonNullable<CertView['state']>, Tone> = { off: 'neutral', waiting: 'info', ok: 'success', failed: 'danger' };

/** The certificate the server serves on its TLS port: which one, who issued it, until when, its renewal. */
export function CertificateCard({ c }: { c?: CertView }) {
  const { t, lang } = useI18n();
  const kind = c?.kind ?? 'none';
  const days = certDaysLeft(c);
  const served = c?.served;
  const servedDays = certDaysLeft(served ?? undefined);
  return (
    <Card>
      <CardHeader icon={<ShieldCheck />} accent="green" title={t('admin.srv_cert_title')} />
      <CardBody className="space-y-3">
        <p className="text-[13px] text-text-2">{t(`admin.srv_cert_kind_${kind}`)}</p>
        {kind !== 'none' && <KeyValueList>
          <KeyValue label={t('admin.srv_cert_names')} mono><span className="break-all" title={c!.names.join(', ')}>{c!.names.join(', ') || '–'}</span></KeyValue>
          <KeyValue label={t('admin.col_status')}>{c!.state ? <Badge tone={certTone[c!.state]}>{t(`admin.srv_cert_state_${c!.state}`)}</Badge> : '–'}</KeyValue>
          <KeyValue label={t('admin.srv_cert_issuer')}>{c!.issuer || '–'}</KeyValue>
          <KeyValue label={t('admin.srv_cert_issued')}>{c!.issued_at ? dateTime(c!.issued_at) : '–'}</KeyValue>
          <KeyValue label={t('admin.srv_cert_expires')}>{c!.not_after
            ? <span className="tabular-nums">{dateTime(c!.not_after)} · {t('admin.dash_days', { n: days ?? 0 })}</span> : '–'}</KeyValue>
          <KeyValue label={t('admin.srv_cert_attempt')}>{c!.last_attempt ? fmtRelative(c!.last_attempt, lang) : '–'}</KeyValue>
        </KeyValueList>}
        {c?.last_error && <p className="break-words font-mono text-xs text-danger">{c.last_error}</p>}
        <div className="border-t border-border pt-3 text-[13px]">
          <p className="font-medium text-text">{t('admin.srv_cert_served')}</p>
          <p className="text-text-2">{served
            ? t('admin.srv_cert_served_is', { names: (served.names ?? []).join(', ') || '–', until: dateTime(served.not_after), n: servedDays ?? 0 })
            : t('admin.srv_cert_served_none')}</p>
        </div>
      </CardBody>
    </Card>
  );
}
