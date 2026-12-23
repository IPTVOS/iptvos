import { Inbox, LifeBuoy, UserRound } from 'lucide-react';
import { BrandMark } from '../components/BrandMark';
import { LogoMark } from '../components/LogoMark';
import { useBrand } from '../lib/brand';
import { useI18n } from '../lib/i18n';

/**
 * Foot of the player's pages: the service (Settings › General › server name
 * and logo, or a reseller's brand under their domain; IPTVOS by default), the
 * account, requests and support; below, the copyright and – under the panel's
 * own address – "Powered by IPTVOS".
 */
export function PlayerFooter({ onRequest }: { onRequest?: () => void }) {
  const { t } = useI18n();
  const brand = useBrand();
  const name = brand?.name ?? 'IPTVOS';
  const support = brand?.support?.trim();
  const supportHref = support && (/^https?:\/\//.test(support) ? support : support.includes('@') ? `mailto:${support}` : undefined);
  // The source tells the sales site's statistics which panel sent the visitor.
  const poweredBy = `https://iptv-os.com/?utm_source=${encodeURIComponent(location.hostname)}&utm_medium=powered_by&utm_campaign=web_player`;
  const link = 'inline-flex items-center gap-2 rounded-md px-2.5 py-1.5 text-text-2 transition-colors hover:bg-surface-2 hover:text-text [&_svg]:size-4';
  return (
    <footer className="mt-auto border-t border-border bg-surface/70 px-4 text-[13px] lg:px-6">
      <div className="flex flex-col gap-4 py-6 sm:flex-row sm:items-center">
        <div className="min-w-0 flex-1">
          <BrandMark />
          <p className="mt-1.5 text-xs text-muted">{t('ui.footer_tagline')}</p>
        </div>
        <nav className="-mx-2.5 flex flex-wrap items-center gap-1">
          <a href="/account" className={link}><UserRound />{t('ui.my_account')}</a>
          {onRequest && <button type="button" onClick={onRequest} className={link}><Inbox />{t('ui.request_title')}</button>}
          {support && (supportHref
            ? <a href={supportHref} target="_blank" rel="noopener noreferrer" className={link}><LifeBuoy />{t('ui.support')}</a>
            : <span className={link} title={support}><LifeBuoy />{support}</span>)}
        </nav>
      </div>
      <div className="flex flex-wrap items-center gap-x-4 gap-y-2 border-t border-border py-4 text-xs text-muted">
        <span className="flex-1">© {new Date().getFullYear()} {name}</span>
        {(!brand || brand.operator) && (
          <a href={poweredBy} target="_blank" rel="noopener" className="inline-flex items-center gap-1.5 opacity-80 transition-opacity hover:opacity-100">
            {t('ui.powered_by')} <LogoMark className="size-4 rounded" /> <span className="logo-word text-[13px] text-text-2">IPTVOS</span>
          </a>
        )}
      </div>
    </footer>
  );
}
