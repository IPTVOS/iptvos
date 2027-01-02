import { useEffect } from 'react';
import { useI18n } from '../lib/i18n';
import { fmtBytes } from '../lib/format';
import { setUploadAsker, setUploadCancelledText } from '../lib/upload';
import { useConfirm } from './ui';

/**
 * Asks before a file is sent that Cloudflare in front of the panel is likely to refuse: the
 * limit, whether it is the zone's own or the smallest of Cloudflare's plans, and "Send anyway".
 */
export function UploadGuard() {
  const confirm = useConfirm();
  const { t } = useI18n();
  useEffect(() => {
    setUploadCancelledText(t('admin.cf_upload_cancelled'));
    setUploadAsker((limit, size) => confirm({
      title: t('admin.cf_upload_title'),
      description: t(limit.known ? 'admin.cf_upload_known' : 'admin.cf_upload_unknown', { size: fmtBytes(size), limit: `${limit.limit_mb} MB` }),
      confirmLabel: t('admin.cf_upload_send'), cancelLabel: t('admin.cancel'),
    }));
    return () => setUploadAsker(null);
  }, [confirm, t]);
  return null;
}
