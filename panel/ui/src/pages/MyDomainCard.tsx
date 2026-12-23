import { useQuery } from '@tanstack/react-query';
import { Globe } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Alert, Card, CardBody, CardHeader, CopyField } from '../components/ui';

// A reseller's own domain is a CNAME to the main server only (owner, 20 Dec 2026): everything its customers use
// (player API, playlists, EPG, set-top box portal, customer area, streams) answers on the main server under that
// name; the main server sends the streams on to the load balancers. The reseller never sees a stream server's
// address. GET /api/admin/my-domain tells where to point the domain and whether it does.

interface Pointing { state: 'ok' | 'wrong' | 'missing' | 'unknown'; cname?: string; ips: string[] }
export interface MyDomain {
  url: string; domain: string; inherited: boolean; port?: string; targets: string[]; ips: string[]; https: boolean;
  check: Pointing | null;
}

export const MY_DOMAIN_KEY = ['my-domain'];

export function MyDomainCard() {
  const { t } = useI18n();
  const q = useQuery({ queryKey: MY_DOMAIN_KEY, queryFn: () => api<MyDomain>('GET', '/api/admin/my-domain'), retry: false, refetchInterval: 30_000 });
  if (q.error instanceof ApiError && q.error.status === 403) return null;
  const v = q.data;
  if (!v) return null;
  const target = v.targets[0];
  const ip = v.ips[0];
  const copy = { copyLabel: t('admin.copy'), copiedLabel: t('admin.copied_short') };
  return (
    <Card className="xl:col-span-2">
      <CardHeader icon={<Globe />} accent="blue" title={t('admin.md_title')} description={t('admin.md_desc')} />
      <CardBody className="space-y-4">
        {target ? (
          <div className="grid items-start gap-4 md:grid-cols-2">
            <CopyField label={t('admin.md_cname_label')} value={target} {...copy} />
            <p className="text-sm text-text-2 md:mt-6">
              {t('admin.md_cname', { target })}
              {v.targets.length > 1 && <> {t('admin.md_cname_others', { names: v.targets.slice(1).join(', ') })}</>}
            </p>
          </div>
        ) : ip ? (
          <div className="grid items-start gap-4 md:grid-cols-2">
            <CopyField label={t('admin.md_a_label')} value={ip} {...copy} />
            <p className="text-sm text-text-2 md:mt-6">{t('admin.md_a', { ip })}</p>
          </div>
        ) : <Alert tone="warning">{t('admin.md_no_target')}</Alert>}
        <DomainState v={v} />
        <p className="max-w-3xl text-sm text-text-2">{t(v.https ? 'admin.md_https' : 'admin.md_http_only')}</p>
      </CardBody>
    </Card>
  );
}

function DomainState({ v }: { v: MyDomain }) {
  const { t } = useI18n();
  if (!v.domain) return <Alert>{t('admin.md_none')}</Alert>;
  const port = v.port ? <Alert tone="warning">{t('admin.md_port', { port: v.port })}</Alert> : null;
  const c = v.check;
  let state = null;
  if (c?.state === 'ok') {
    state = <Alert tone="success" title={v.domain}>
      {c.cname ? t('admin.md_ok_cname', { name: c.cname }) : t('admin.md_ok_a', { ips: c.ips.join(', ') })}
    </Alert>;
  } else if (c?.state === 'wrong') {
    state = <Alert tone="warning" title={v.domain}>
      {c.cname ? t('admin.md_wrong_cname', { name: c.cname }) : t('admin.md_wrong_a', { ips: c.ips.join(', ') })}
    </Alert>;
  } else if (c?.state === 'missing') {
    state = <Alert tone="warning" title={v.domain}>{t('admin.md_missing')}</Alert>;
  }
  return <>{state}{port}</>;
}
