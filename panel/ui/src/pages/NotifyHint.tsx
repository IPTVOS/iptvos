import { Link } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { Alert } from '../components/ui';

/** No channel gets the health alerts: say where to add one (Telegram, e-mail, webhook). */
export function NotifyHint() {
  const { t } = useI18n();
  const { admin } = useAuth();
  const q = useQuery({ enabled: admin?.role === 'owner' || admin?.role === 'admin', queryKey: ['notify-channels'], queryFn: () => api<{ channels: { enabled: boolean; events?: string[] | null }[] | null }>('GET', '/api/admin/notify/channels') });
  if (!q.data || (q.data.channels ?? []).some((c) => c.enabled && (c.events ?? []).includes('health'))) return null;
  return (
    <Alert tone="warning" className="mb-5" action={<Link to="/settings#notify" className="font-medium text-primary hover:underline">{t('admin.oi_add_channel')}</Link>}>
      {t('admin.oi_no_channel')}
    </Alert>
  );
}
