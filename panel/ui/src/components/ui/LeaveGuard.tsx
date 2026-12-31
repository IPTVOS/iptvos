import { useCallback, useEffect, useRef } from 'react';
import { useBlocker } from 'react-router';
import { useI18n } from '../../lib/i18n';
import { useConfirm } from './Confirm';

/**
 * Asks before a page with unsaved changes is left: a link, Back, Cancel, closing the tab. One per page.
 * Gives back `leave`: it runs a move without the question (after Save or Delete, while the form still
 * counts as changed).
 */
export function useLeaveGuard(dirty: boolean) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const free = useRef(false);
  const blocker = useBlocker(({ currentLocation, nextLocation }) => dirty && !free.current && currentLocation.pathname !== nextLocation.pathname);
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
  return useCallback((go: () => void) => {
    free.current = true;
    try { go(); } finally { free.current = false; }
  }, []);
}
