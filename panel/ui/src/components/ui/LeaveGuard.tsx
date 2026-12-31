import { useEffect } from 'react';
import { useBlocker } from 'react-router';
import { useI18n } from '../../lib/i18n';
import { useConfirm } from './Confirm';

/** Asks before a page with unsaved changes is left: a link, Back, closing the tab. One per page. */
export function useLeaveGuard(dirty: boolean) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const blocker = useBlocker(({ currentLocation, nextLocation }) => dirty && currentLocation.pathname !== nextLocation.pathname);
  useEffect(() => {
    if (blocker.state !== 'blocked') return;
    let gone = false;
    confirm({ title: t('admin.leave_title'), description: t('admin.leave_text'), confirmLabel: t('admin.leave_go'), cancelLabel: t('admin.leave_stay'), danger: true })
      .then((ok) => { if (gone) return; if (ok) blocker.proceed(); else blocker.reset(); });
    return () => { gone = true; };
  }, [blocker.state]); // eslint-disable-line react-hooks/exhaustive-deps -- once per blocked move
  useEffect(() => {
    if (!dirty) return;
    const warn = (e: BeforeUnloadEvent) => e.preventDefault();
    window.addEventListener('beforeunload', warn);
    return () => window.removeEventListener('beforeunload', warn);
  }, [dirty]);
}
