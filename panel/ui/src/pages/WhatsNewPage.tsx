import { useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { Map, ScrollText } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Markdown } from '../lib/markdown';
import { buttonClass, Card, CardBody, EmptyState, PageHeader, Skeleton, Tabs } from '../components/ui';
import { PanelDiscord } from '../components/PanelDiscord';

type Doc = 'changelog' | 'roadmap';

/** Settings › What's new: CHANGELOG and ROADMAP of the installed release. */
export function WhatsNewPage() {
  const { t } = useI18n();
  const [tab, setTabState] = useState<Doc>(() => (location.hash === '#roadmap' ? 'roadmap' : 'changelog'));
  const setTab = (d: Doc) => { setTabState(d); history.replaceState(history.state, '', `#${d}`); };
  const q = useQuery({ queryKey: ['docs', tab], queryFn: () => api<{ version: string; text: string }>('GET', `/api/admin/docs/${tab}`), staleTime: 300_000 });
  // the files start with their own "# Changelog" / "# Roadmap" heading: the page has one already
  const text = (q.data?.text ?? '').replace(/^#\s+.*\n+/, '');
  return (
    <>
      <PageHeader title={t('admin.nav_whats_new')} description={t('admin.whats_new_sub', { v: q.data?.version ?? '' })}
        actions={<PanelDiscord className={buttonClass({ size: 'sm', className: 'gap-2' })} />} />
      <Tabs value={tab} onChange={setTab} className="mb-5" items={[
        { value: 'changelog', label: t('admin.whats_new_changelog') },
        { value: 'roadmap', label: t('admin.whats_new_roadmap') },
      ]} />
      <Card>
        <CardBody>
          {q.isLoading ? <Skeleton className="h-64" />
            : !text ? <EmptyState icon={tab === 'changelog' ? <ScrollText /> : <Map />} title={t('admin.whats_new_empty')} />
            : <Markdown text={text} className="max-w-3xl [&_ul]:mb-1" />}
        </CardBody>
      </Card>
    </>
  );
}
