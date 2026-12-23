import { Check, Languages } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Button, Menu } from './ui';

/** Language button with a menu (panel, sign-in pages, customer area, player). */
export function LanguageMenu({ onChange, compact, className }: {
  /** Called after switching, e.g. to store the choice on the profile. */
  onChange?: (code: string) => void;
  /** Icon only on small screens ('lg': below the large breakpoint). */
  compact?: boolean | 'lg';
  /** the button's own classes (e.g. a 44 px touch target on the sales site) */
  className?: string;
}) {
  const { t, lang, supported, setLang, languageName } = useI18n();
  if (supported.length < 2) return null;
  return (
    <Menu
      label={t('ui.language')}
      trigger={(p) => (
        <Button variant="ghost" size="sm" className={className} icon={<Languages />} aria-label={`${languageName(lang)} – ${t('ui.language')}`} {...p}>
          <span className={compact === 'lg' ? 'hidden lg:inline' : compact ? 'hidden sm:inline' : undefined}>{languageName(lang)}</span>
        </Button>
      )}
      items={supported.map((c) => ({
        label: languageName(c), icon: c === lang ? <Check /> : <span className="size-4" />,
        onSelect: () => { setLang(c); onChange?.(c); },
      }))}
    />
  );
}
