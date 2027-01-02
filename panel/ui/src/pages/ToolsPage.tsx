import { useState } from 'react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Link } from 'react-router';
import { ExternalLink, Library, Play, ShieldCheck, Tv, Users } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Modal, PageHeader, Select, Skeleton, useToast } from '../components/ui';
import { WorksTool } from './WorksTool';

interface Tool { key: string; group: 'channels' | 'lines' | 'library' | 'security'; count: number; days?: boolean; min_days?: number; pending?: boolean; error?: boolean; no_right?: boolean }
interface ToolItem { id: number; name: string; detail?: string; link?: string }

const groups = [
  { key: 'channels', icon: <Tv />, accent: 'blue' },
  { key: 'lines', icon: <Users />, accent: 'violet' },
  { key: 'library', icon: <Library />, accent: 'orange' },
  { key: 'security', icon: <ShieldCheck />, accent: 'teal' },
] as const;

// tools that delete or throw out: asked with a red button
const destructive = new Set(['delete_expired_lines', 'delete_expired_trials', 'delete_empty_categories', 'disable_duplicates', 'kick_inactive_lines',
  'delete_test_lines', 'delete_unused_lines']);
// tools that delete lines: a run names what the preview showed (the lines, or the preview's time)
const deletesLines = new Set(['delete_expired_lines', 'delete_expired_trials', 'delete_test_lines', 'delete_unused_lines']);
const dayChoices = [7, 30, 90, 180, 365];

/** Settings › Tools: maintenance in one click, each with how many things it touches. */
export function ToolsPage() {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  // each tool with days keeps its own: "expired for" is not "created before"
  const [daysBy, setDaysBy] = useState<Record<string, number>>({});
  const daysOf = (key: string) => daysBy[key] ?? 30;
  const [open, setOpen] = useState<Tool | null>(null);
  const days = daysOf('delete_expired_lines'), unusedDays = daysOf('delete_unused_lines');
  const q = useQuery({
    queryKey: ['tools', days, unusedDays], queryFn: () => api<Tool[]>('GET', `/api/admin/tools?days=${days}&unused_days=${unusedDays}`),
    refetchInterval: 30_000, placeholderData: (prev) => prev,
  });
  const run = useMutation({
    mutationFn: ({ key, ids, at }: { key: string; ids?: number[]; at?: string }) => api<{ affected: number }>('POST', `/api/admin/tools/${key}`, { days: daysOf(key), ids, at }),
    onSuccess: (r, { key }) => {
      setOpen(null);
      toast(r.affected < 0 ? t('admin.tool_started') : t('admin.tool_done', { n: r.affected }));
      qc.invalidateQueries({ queryKey: ['tools'] });
      if (key.includes('lines') || key.includes('trials') || key.includes('isp')) qc.invalidateQueries({ queryKey: ['users'] });
      if (key.includes('categor') || key.includes('dup')) { qc.invalidateQueries({ queryKey: ['categories'] }); qc.invalidateQueries({ queryKey: ['streams'] }); }
    },
    onError: (e) => toast((e as Error).message, 'error'),
  });
  return (
    <>
      <PageHeader title={t('admin.nav_tools')} description={t('admin.tools_sub')} />
      {q.isError && <Alert tone="danger" className="mb-4">{(q.error as Error).message}</Alert>}
      {!q.data ? (q.isError ? null : <Skeleton className="h-96" />) : (
        <div className="grid gap-5 lg:grid-cols-2">
          {groups.map((g) => (
            <Card key={g.key}>
              <CardHeader icon={g.icon} accent={g.accent} title={t(`admin.tools_group_${g.key}`)} />
              <ul className="divide-y divide-border">
                {q.data.filter((x) => x.group === g.key).map((tool) => (
                  <li key={tool.key} className="flex items-start gap-3 px-5 py-3">
                    <div className="min-w-0 flex-1">
                      <div className="flex flex-wrap items-center gap-2 text-[14px] font-medium text-text">
                        {t(`admin.tool_${tool.key}`)}
                        {tool.error ? <Badge tone="danger">{t('admin.tool_count_failed')}</Badge>
                          : tool.pending ? <Badge tone="neutral">{t('admin.tool_counting')}</Badge>
                          : tool.count >= 0 && <Badge tone={tool.count > 0 ? (destructive.has(tool.key) ? 'warning' : 'info') : 'neutral'}>{t('admin.tool_count', { n: tool.count })}</Badge>}
                      </div>
                      <p className="mt-0.5 text-xs text-text-2">{t(`admin.tool_${tool.key}_desc`, { days: daysOf(tool.key) })}</p>
                      {tool.no_right && <p className="mt-1 text-xs text-text-2">{t('admin.tool_needs_lines')}</p>}
                      {tool.days && (
                        <Select value={daysOf(tool.key)} onChange={(e) => setDaysBy((m) => ({ ...m, [tool.key]: Number(e.target.value) }))} className="mt-2 w-64! max-w-full"
                          aria-label={t(tool.key === 'delete_unused_lines' ? 'admin.tool_days_created' : 'admin.tool_days')}>
                          {dayChoices.filter((d) => d >= (tool.min_days ?? 1)).map((d) => <option key={d} value={d}>{t(tool.key === 'delete_unused_lines' ? 'admin.tool_days_created_n' : 'admin.tool_days_n', { n: d })}</option>)}
                        </Select>
                      )}
                    </div>
                    <Button size="sm" variant={destructive.has(tool.key) ? 'danger-ghost' : 'secondary'} icon={<Play />}
                      disabled={tool.count === 0 || tool.error || tool.no_right} loading={run.isPending && run.variables?.key === tool.key} onClick={() => setOpen(tool)}>
                      {t('admin.tool_run')}
                    </Button>
                  </li>
                ))}
              </ul>
            </Card>
          ))}
          <WorksTool />
        </div>
      )}
      <CardBody className="px-0 text-xs text-muted">{t('admin.tools_audit')}</CardBody>
      {open && <ToolPreview tool={open} days={daysOf(open.key)} running={run.isPending} onClose={() => setOpen(null)} onRun={(ids, at) => run.mutate({ key: open.key, ids, at })} />}
    </>
  );
}

/** What a tool touches, by name, before it runs; Run touches only what is listed (and still a target). */
function ToolPreview({ tool, days, running, onClose, onRun }: { tool: Tool; days: number; running: boolean; onClose: () => void; onRun: (ids?: number[], at?: string) => void }) {
  const { t } = useI18n();
  const q = useQuery({ queryKey: ['tool-preview', tool.key, days], queryFn: () => api<{ items: ToolItem[]; total: number; limit?: number; at?: string }>('GET', `/api/admin/tools/${tool.key}/preview?days=${days}`), gcTime: 0 });
  const items = q.data?.items ?? [];
  const total = q.data?.total ?? tool.count;
  // ids limit the run to the list; a cut list (more than shown) or ban IPs run on every target
  const ids = q.data && items.length === total && tool.key !== 'flush_bans' && tool.key !== 'fetch_metadata' ? items.map((x) => x.id) : undefined;
  // a cut list of lines to delete: the run is held to the moment this list was made
  const at = !ids && deletesLines.has(tool.key) ? q.data?.at : undefined;
  return (
    <Modal open onClose={onClose} title={t(`admin.tool_${tool.key}`)} description={t(`admin.tool_${tool.key}_desc`, { days })} width={640}
      footer={<>
        <Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button variant={destructive.has(tool.key) ? 'danger' : 'primary'} icon={<Play />} loading={running} disabled={!q.data || total === 0} onClick={() => onRun(ids, at)}>
          {total >= 0 ? t('admin.tool_run_n', { n: Math.min(total, q.data?.limit ?? total) }) : t('admin.tool_run')}
        </Button>
      </>}>
      {q.isLoading && <div className="space-y-2">{[0, 1, 2].map((i) => <Skeleton key={i} className="h-7" />)}</div>}
      {q.isError && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      {q.data && total === 0 && <p className="text-sm text-muted">{t('admin.tool_preview_none')}</p>}
      {q.data && total < 0 && <p className="text-sm text-muted">{t('admin.tool_preview_unknown')}</p>}
      {items.length > 0 && (
        <>
          <p className="mb-2 text-[13px] text-text-2">{t('admin.tool_preview_list', { n: total })}</p>
          <ul className="max-h-[50vh] divide-y divide-border overflow-y-auto rounded-md border border-border">
            {items.map((x, i) => (
              <li key={`${x.id}-${i}`} className="flex items-center gap-3 px-3 py-1.5 text-[13px]">
                <span className="min-w-0 flex-1 truncate text-text">{x.name || `#${x.id}`}</span>
                {x.detail && <span className="shrink-0 truncate text-xs text-muted">{x.detail}</span>}
                {x.link && <Link to={x.link} target="_blank" className="shrink-0 text-muted hover:text-primary" aria-label={t('admin.tool_open')}><ExternalLink className="size-3.5" /></Link>}
              </li>
            ))}
          </ul>
          {items.length < total && <p className="mt-2 text-xs text-muted">{t('admin.tool_preview_more', { n: total - items.length })}</p>}
          {deletesLines.has(tool.key) && <p className="mt-2 text-xs text-muted">{t('admin.tool_preview_snapshot')}</p>}
          {q.data?.limit && total > q.data.limit && <p className="mt-2 text-xs text-muted">{t('admin.tool_preview_limit', { n: q.data.limit })}</p>}
        </>
      )}
    </Modal>
  );
}
