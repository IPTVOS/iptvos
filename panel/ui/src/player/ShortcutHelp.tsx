import { useI18n } from '../lib/i18n';
import { Button, Modal } from '../components/ui';

const LIVE: [string, string][] = [['↑ ↓', 'key_zap'], ['0–9', 'key_number'], ['L', 'key_last'], ['/', 'key_search']];
const FILM: [string, string][] = [['␣', 'key_play'], ['← →', 'key_seek'], ['< >', 'key_speed'], ['N', 'key_next'], ['Esc', 'key_back']];
const BOTH: [string, string][] = [['F', 'key_fullscreen'], ['M', 'key_mute'], ['I', 'key_stats'], ['?', 'key_help']];

/** The player's keys, opened with "?" or from the menu. */
export function ShortcutHelp({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const group = (title: string, keys: [string, string][]) => (
    <section>
      <h3 className="mb-2 text-[13px] font-semibold text-text">{title}</h3>
      <dl className="grid grid-cols-[4.5rem_1fr] items-center gap-x-3 gap-y-1.5 text-[13px]">
        {keys.map(([k, text]) => [
          <dt key={k}><kbd className="inline-flex h-6 min-w-6 items-center justify-center rounded-md border border-border bg-surface-2 px-1.5 font-mono text-xs text-text">{k === '␣' ? t('ui.key_space') : k}</kbd></dt>,
          <dd key={`${k}-text`} className="text-text-2">{t(`ui.${text}`)}</dd>,
        ])}
      </dl>
    </section>
  );
  return (
    <Modal open onClose={onClose} title={t('ui.shortcuts')} footer={<Button onClick={onClose}>{t('ui.close')}</Button>}>
      <div className="grid gap-5 sm:grid-cols-2">
        {group(t('ui.live'), LIVE)}
        {group(t('ui.key_films'), FILM)}
        {group(t('ui.key_everywhere'), BOTH)}
      </div>
    </Modal>
  );
}
