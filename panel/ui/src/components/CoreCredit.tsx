import { useI18n } from '../lib/i18n';

/** The management UI keeps this credit even when a reseller supplies a brand. */
export function CoreCredit() {
  const { t } = useI18n();
  return (
    <a href="https://iptv-os.com/legal/license" target="_blank" rel="noopener noreferrer"
      className="text-xs text-muted hover:text-text hover:underline">
      {t('ui.powered_by')} <span className="font-semibold whitespace-nowrap">IPTV OS</span>
    </a>
  );
}
