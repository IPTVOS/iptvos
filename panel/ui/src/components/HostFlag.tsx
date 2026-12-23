import { useQuery } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { countryName, flag } from '../lib/countries';

/** The flag of the country an address (IP or name) is in, looked up once per address; nothing when unknown or private. */
export function HostFlag({ host, code }: { host?: string; code?: string }) {
  const { lang } = useI18n();
  const q = useQuery({
    queryKey: ['geo', host],
    queryFn: () => api<{ country: string }>('GET', `/api/admin/geo?host=${encodeURIComponent(host ?? '')}`),
    enabled: !!host && !code,
    staleTime: Infinity,
    retry: false,
  });
  const c = code || q.data?.country;
  return c ? <span title={countryName(c, lang)} className="shrink-0 leading-none">{flag(c)}</span> : null;
}
