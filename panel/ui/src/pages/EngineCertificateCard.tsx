import { useEffect, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { ShieldCheck } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import { Alert, Badge, Button, Card, CardActions, CardBody, CardHeader, Field, Input, Select, useConfirmAction } from '../components/ui';

// The play domain's certificate (panel/internal/streamlink/playcert.go): the
// panel obtains it with ACME through the stream servers and sends it to them.

export interface EngineCertificate {
  domains: string[]; ca: 'letsencrypt' | 'letsencrypt_staging'; custom_ca: boolean;
  state: 'off' | 'waiting' | 'ok' | 'failed'; not_after?: string | null; last_attempt?: string | null; last_error: string;
}

function StateBadge({ c }: { c: EngineCertificate }) {
  const { t } = useI18n();
  switch (c.state) {
    case 'ok': return <Badge tone="success" dot>{t('admin.es_cert_state_ok')}</Badge>;
    case 'failed': return <Badge tone="danger" dot>{t('admin.es_cert_state_failed')}</Badge>;
    case 'waiting': return <Badge tone="warning" dot>{t('admin.es_cert_state_waiting')}</Badge>;
    default: return <Badge tone="neutral">{t('admin.es_cert_state_off')}</Badge>;
  }
}

export function EngineCertificateCard({ c, queryKey }: { c: EngineCertificate; queryKey: readonly unknown[] }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const confirmAction = useConfirmAction();
  const joined = c.domains.join(' ');
  const [domains, setDomains] = useState(joined);
  const [ca, setCA] = useState(c.ca);
  const [busy, setBusy] = useState(false);
  useEffect(() => { setDomains(joined); setCA(c.ca); }, [joined, c.ca]);
  const names = domains.split(/[\s,]+/).filter(Boolean);
  const changed = names.join(' ') !== joined || ca !== c.ca;
  const save = () => confirmAction({
    title: t('admin.es_cert_save'), description: t('admin.es_cert_save_desc'),
    action: async () => {
      setBusy(true);
      try { await api('PUT', '/api/admin/engine/certificate', { domains: names, ca }); await qc.invalidateQueries({ queryKey }); }
      finally { setBusy(false); }
    },
  });
  return (
    <Card>
      <CardHeader icon={<ShieldCheck />} title={t('admin.es_cert')} actions={<StateBadge c={c} />} />
      <CardBody className="space-y-4">
        <div className="grid gap-4 md:grid-cols-[2fr_1fr] md:items-start">
          <Field label={t('admin.es_cert_domains')} hint={t('admin.es_cert_domains_hint')}>
            {(id) => <Input id={id} value={domains} disabled={!canWrite} placeholder="play.example.com" onChange={(e) => setDomains(e.target.value)} />}
          </Field>
          <Field label={t('admin.es_cert_ca')} hint={c.custom_ca ? t('admin.es_cert_ca_custom') : undefined}>
            {(id) => <Select id={id} value={ca} disabled={!canWrite || c.custom_ca} onChange={(e) => setCA(e.target.value as EngineCertificate['ca'])}>
              <option value="letsencrypt">{t('admin.es_cert_ca_le')}</option>
              <option value="letsencrypt_staging">{t('admin.es_cert_ca_staging')}</option>
            </Select>}
          </Field>
        </div>
        {c.domains.length > 0 && <p className="text-sm text-muted">
          {c.not_after
            ? <span title={new Date(c.not_after).toLocaleString()}>{t('admin.es_cert_expires', { when: fmtRelative(c.not_after, lang) })}</span>
            : t('admin.es_cert_none')}
        </p>}
        {c.last_error && c.last_attempt && <Alert tone="danger">
          {t('admin.es_cert_error', { when: fmtRelative(c.last_attempt, lang), error: c.last_error })}
        </Alert>}
      </CardBody>
      {canWrite && <CardActions><Button variant="primary" disabled={!changed} loading={busy} onClick={save}>{t('admin.save')}</Button></CardActions>}
    </Card>
  );
}
