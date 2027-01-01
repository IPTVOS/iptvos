import { copyText } from '../lib/clipboard';
import { useI18n } from '../lib/i18n';
import { useToast } from './ui';

/** Copies a text, over plain HTTP too, and says how it went. */
export function useCopy() {
  const { t } = useI18n();
  const toast = useToast();
  return async (text: string) => { if (await copyText(text)) toast(t('admin.copied')); else toast(t('admin.copy_failed'), 'error'); };
}
