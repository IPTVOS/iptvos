import { Clock, LogOut } from 'lucide-react';
import { useLocation } from 'react-router';
import { useI18n } from '../lib/i18n';
import { fmtLeft, IDLE_FLAG, useIdleTimeout, type IdleInfo } from '../lib/idle';
import { Button, Modal } from './ui';
import { cn } from './ui/cn';

/**
 * Countdown to the sign-out after inactivity (in the header) and the warning
 * in the last minute. Its own component: the second-by-second count does not
 * re-render the page around it.
 */
export function IdleGuard({ info, touchPath, storageKey, signOut }: {
  info: IdleInfo | null | undefined;
  touchPath: string;
  storageKey: string;
  signOut: () => void;
}) {
  const { t } = useI18n();
  const expire = () => {
    try { sessionStorage.setItem(IDLE_FLAG, '1'); } catch { /* ignore */ }
    signOut();
  };
  const { pathname } = useLocation();
  const { left, warn, stay } = useIdleTimeout({ info, path: pathname, touchPath, storageKey, onExpire: expire });
  if (left === null || !info) return null;
  const soon = left <= 120;
  return (
    <>
      <span title={t('ui.idle_chip_title', { min: Math.round(info.timeout / 60) })}
        className={cn('tabular hidden h-8 items-center gap-1.5 rounded-full border px-2.5 text-xs font-medium sm:inline-flex',
          soon ? 'border-warning/40 bg-warning-soft text-warning' : 'border-border text-muted')}>
        <Clock className="size-3.5" />{fmtLeft(left)}
      </span>
      {warn && left > 0 && (
        <Modal open onClose={stay} width={420} title={t('ui.idle_title')}
          footer={<>
            <Button variant="ghost" icon={<LogOut />} onClick={expire}>{t('ui.idle_sign_out')}</Button>
            <Button variant="primary" onClick={stay}>{t('ui.idle_stay')}</Button>
          </>}>
          <p className="text-sm text-text-2">{t('ui.idle_desc', { min: Math.round(info.timeout / 60) })}</p>
          <p className="tabular mt-3 text-center text-3xl font-semibold text-text">{fmtLeft(left)}</p>
        </Modal>
      )}
    </>
  );
}

/** The sign-in page's note after an idle sign-out (read once). */
export function takeIdleNote(): boolean {
  try {
    const v = sessionStorage.getItem(IDLE_FLAG) === '1';
    sessionStorage.removeItem(IDLE_FLAG);
    return v;
  } catch { return false; }
}
