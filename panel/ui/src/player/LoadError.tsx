import { useI18n } from '../lib/i18n';
import { Alert, Button } from '../components/ui';
import { panelSays } from './Login';

/** What the panel could not give: the reason and another try. Nothing while the lists are there or still on their way. */
export function LoadError({ queries, list, className }: { className?: string; /** a whole list is missing, not a detail of a title */ list?: boolean; queries: { isLoadingError: boolean; isFetching: boolean; error: Error | null; refetch: () => unknown }[] }) {
  const { t } = useI18n();
  const failed = queries.filter((q) => q.isLoadingError);
  if (!failed.length) return null;
  return (
    <Alert tone="danger" className={className} title={list && t('ui.list_error')}
      action={<Button size="sm" loading={failed.some((q) => q.isFetching)} onClick={() => failed.forEach((q) => void q.refetch())}>{t('ui.retry')}</Button>}>
      {panelSays(failed[0].error) || t('error.panel_unreachable')}
    </Alert>
  );
}
