import { useState } from 'react';
import { CalendarClock, Check } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { useSaveEPGSource } from '../../lib/queries';
import { Alert, Button } from '../../components/ui';

const hostOf = (u: string) => { try { return new URL(u).host; } catch { return u; } };

/** The playlist names guides (x-tvg-url) that are not an EPG source yet: offer to add them. */
export function GuideOffer({ urls, className }: { urls: string[]; className?: string }) {
  const { t } = useI18n();
  const save = useSaveEPGSource();
  const [added, setAdded] = useState<string[]>([]);
  const add = (url: string) => save.mutate({ body: { name: t('admin.import_guide_name', { host: hostOf(url) }).slice(0, 100), url, enabled: true } }, {
    onSuccess: () => setAdded((a) => [...a, url]),
  });
  return (
    <Alert tone="info" title={t('admin.import_guide_title')} className={className}>
      <p>{t('admin.import_guide_desc')}</p>
      <ul className="mt-2 space-y-1.5">
        {urls.map((u) => (
          <li key={u} className="flex flex-wrap items-center gap-2">
            <CalendarClock className="size-4 shrink-0 text-muted" />
            <span className="min-w-0 flex-1 truncate font-mono text-xs" title={u}>{hostOf(u)}</span>
            {added.includes(u)
              ? <span className="flex items-center gap-1 text-xs text-success"><Check className="size-3.5" />{t('admin.import_guide_added')}</span>
              : <Button size="sm" loading={save.isPending && save.variables?.body.url === u} onClick={() => add(u)}>{t('admin.import_guide_add')}</Button>}
          </li>
        ))}
      </ul>
      {save.error && <p className="mt-2 text-danger">{(save.error as Error).message}</p>}
    </Alert>
  );
}
