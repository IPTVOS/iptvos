import { useQuery } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Badge } from '../components/ui';

export interface LegacyUsage { days: number; uses: Record<string, number> }

/** How often lines asked over the addresses of older panels (Settings › Playlist & API security). */
export const useLegacyUsage = (enabled: boolean) =>
  useQuery({ queryKey: ['legacy-usage'], queryFn: () => api<LegacyUsage>('GET', '/api/admin/settings/legacy-usage'), enabled, refetchInterval: 60_000 });

/** The count of one address: whether anybody still needs it. */
export function LegacyUses({ usage, name }: { usage?: LegacyUsage; name: string }) {
  const { t, lang } = useI18n();
  if (!usage) return null;
  const n = usage.uses[name] ?? 0;
  return (
    <Badge tone={n > 0 ? 'info' : 'neutral'} className="mt-1.5">
      {n > 0 ? t('admin.legacy_uses', { n: n.toLocaleString(lang), days: usage.days }) : t('admin.legacy_uses_none', { days: usage.days })}
    </Badge>
  );
}
