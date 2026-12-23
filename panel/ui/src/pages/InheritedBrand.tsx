import { useQuery } from '@tanstack/react-query';
import { Palette } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Card, CardBody, CardHeader } from '../components/ui';

export interface EffectiveBrand {
  name: string; logo: string; color: string; support: string;
  source_id: number | null; source_name: string; own: boolean; allowed: boolean; dns: string;
}

/** The brand and domain an account shows (accountId null = the signed-in one). */
export const useEffectiveBrand = (accountId: number | null) =>
  useQuery({
    queryKey: ['effective-brand', accountId],
    queryFn: () => api<EffectiveBrand>('GET', accountId === null ? '/api/auth/me/brand' : `/api/admin/accounts/${accountId}/brand`),
  });

/** Preview of an inherited white label: what customers see and where it comes from. */
export function InheritedBrand({ accountId, bare }: { accountId: number | null; bare?: boolean }) {
  const { t } = useI18n();
  const b = useEffectiveBrand(accountId).data;
  if (!b) return null;
  const body = (
    <div className="space-y-3 text-[13px]">
      <p className="text-text-2">
        {b.name ? t('admin.brand_inherited_from', { name: b.source_name }) : t('admin.brand_inherited_none')}
        {!b.allowed && ` ${t('admin.brand_ask_parent')}`}
      </p>
      {b.name && (
        <div className="flex items-center gap-3 rounded-md border border-border p-3" style={{ borderLeftColor: b.color || undefined, borderLeftWidth: b.color ? 4 : undefined }}>
          {b.logo ? <img src={b.logo} alt="" className="h-8 max-w-28 object-contain" /> : <span className="grid size-8 place-items-center rounded-md text-sm font-semibold text-white" style={{ background: b.color || 'var(--primary)' }}>{b.name.slice(0, 1).toUpperCase()}</span>}
          <div className="min-w-0">
            <div className="font-medium text-text">{b.name}</div>
            {b.support && <div className="truncate text-xs text-muted">{b.support}</div>}
          </div>
        </div>
      )}
      <div className="text-xs text-muted">{t('admin.brand_domain')}: <span className="font-mono text-text-2">{b.dns || t('admin.brand_domain_panel')}</span></div>
    </div>
  );
  if (bare) return body;
  return (
    <Card>
      <CardHeader icon={<Palette />} accent="pink" title={t('admin.brand_title')} description={t('admin.brand_inherited_sub')} />
      <CardBody>{body}</CardBody>
    </Card>
  );
}
