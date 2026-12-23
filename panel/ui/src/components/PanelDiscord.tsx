import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { DiscordIcon } from './DiscordIcon';

/**
 * "Community on Discord" inside the panel: the IPTVOS community server, by
 * iptv-os.com's short address (/discord sends on to the invite). Only the
 * panel's owner and admins see it – resellers, the team's other roles and the
 * provider's customers never do.
 */
export function PanelDiscord({ className }: { className?: string }) {
  const { t } = useI18n();
  const { admin } = useAuth();
  if (!admin || (admin.role !== 'owner' && admin.role !== 'admin')) return null;
  return (
    <a href="https://iptv-os.com/discord" target="_blank" rel="noreferrer" className={className}>
      <DiscordIcon className="size-3.5" />{t('admin.discord_link')}
    </a>
  );
}
