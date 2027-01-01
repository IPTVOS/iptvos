import { useI18n } from '../lib/i18n';
import { Button } from './ui';

/** How many rows the filters match, with "Select all" of them – not only the page shown. */
export function MatchBar({ n, selected, onAll, onNone }: { n: number; selected: number; onAll: () => void; onNone: () => void }) {
  const { t, lang } = useI18n();
  return (
    <div className="flex flex-wrap items-center gap-3 border-b border-border bg-surface-2 px-5 py-2 text-[13px]">
      <span className="text-text-2">{t('admin.mass_matches', { n: n.toLocaleString(lang) })}</span>
      <Button size="sm" variant="ghost" onClick={onAll} disabled={n === 0}>{t('admin.mass_select_all', { n: n.toLocaleString(lang) })}</Button>
      {selected > 0 && <Button size="sm" variant="ghost" onClick={onNone}>{t('admin.mass_select_none')}</Button>}
    </div>
  );
}
