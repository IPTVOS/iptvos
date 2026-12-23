import { Link } from 'react-router';
import { CircleAlert, Info, OctagonAlert, TriangleAlert } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useHealth } from '../lib/queries';
import type { HealthIssue, ServerHealth } from '../lib/types';
import { Badge, Skeleton, cn, type Tone } from '../components/ui';

const statusTone: Record<ServerHealth['status'], Tone> = { ok: 'success', warning: 'warning', critical: 'danger', offline: 'danger' };

export function StatusBadge({ status }: { status: ServerHealth['status'] }) {
  const { t } = useI18n();
  return <Badge tone={statusTone[status]} dot pulse={status !== 'ok'}>{t(`admin.health_${status}`)}</Badge>;
}

export function IssueText({ issue }: { issue: HealthIssue }) {
  const { t } = useI18n();
  return <>{t(issue.key, issue.args)}</>;
}

/** Green "all normal" or the list of problems with links to fix them. */
export function HealthBanner() {
  const { t } = useI18n();
  const health = useHealth();
  const h = health.data;
  if (!h) return <Skeleton className="mb-5 h-16" />;
  const issues = [...h.servers.flatMap((s) => s.issues), ...h.issues];
  const problems = issues.filter((i) => i.level !== 'info');
  const critical = problems.some((i) => i.level === 'critical');
  if (problems.length === 0) {
    return (
      <div className="mb-5 flex flex-wrap items-center gap-x-3 gap-y-1 rounded-lg border border-border bg-surface px-4 py-2.5 text-[13px]">
        <span className="relative flex size-2"><span className="absolute inline-flex size-full rounded-full bg-success opacity-60 motion-safe:animate-ping" /><span className="relative inline-flex size-2 rounded-full bg-success" /></span>
        <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-2">
          <span className="font-medium text-text">{t('admin.health_all_ok')}</span>
          <span className="text-muted">{t(h.servers.length === 1 ? 'admin.health_all_ok_sub_one' : 'admin.health_all_ok_sub', { n: h.servers.length })}</span>
        </div>
        {issues.length > 0 && <div className="hidden text-xs text-text-2 sm:block">{issues.map((i, n) => <div key={n} className="flex items-center gap-1"><Info className="size-3" /><IssueText issue={i} /></div>)}</div>}
      </div>
    );
  }
  return (
    <div className={cn('mb-5 rounded-lg border px-5 py-3', critical ? 'border-danger/30 bg-danger-soft' : 'border-warning/30 bg-warning-soft')}>
      <div className="mb-2 flex items-center gap-2 font-medium">
        {critical ? <OctagonAlert className="size-5 text-danger" /> : <TriangleAlert className="size-5 text-warning" />}
        {t(problems.length === 1 ? 'admin.health_problems_one' : 'admin.health_problems', { n: problems.length })}
      </div>
      <ul className="space-y-1 text-[13px]">
        {issues.map((i, n) => (
          <li key={n} className="flex items-center gap-2">
            {i.level === 'critical' ? <CircleAlert className="size-3.5 shrink-0 text-danger" /> : i.level === 'warning' ? <TriangleAlert className="size-3.5 shrink-0 text-warning" /> : <Info className="size-3.5 shrink-0 text-muted" />}
            <span className="flex-1"><IssueText issue={i} /></span>
            {i.link && <Link to={i.link} className="shrink-0 text-xs font-medium text-primary hover:underline">{t('admin.health_open')}</Link>}
          </li>
        ))}
      </ul>
    </div>
  );
}
