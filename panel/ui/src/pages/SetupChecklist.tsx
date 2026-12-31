import { useState } from 'react';
import { Link } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { Check, X } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { Button, buttonClass, cn } from '../components/ui';

// The setup checklist on the dashboard: the steps from a new panel to the
// first stream – categories, bouquets, provider, streams, package, line,
// test play – and what it needs before customers come: domain, e-mail,
// two-factor, backups. Ticked off from what the panel has (GET /api/admin/setup).
// The owner and the admins see it until every step is done or they hide it
// (kept in the browser).

interface Setup { categories: number; bouquets: number; providers: number; channels: number; packages: number; lines: number; played: boolean; domain: boolean; mail: boolean; two_factor: boolean; backup: boolean }

const HIDE_KEY = 'iptvos.setup.hidden';

export function SetupChecklist({ className }: { className?: string }) {
  const { t } = useI18n();
  const { admin } = useAuth();
  const [hidden, setHidden] = useState(() => { try { return localStorage.getItem(HIDE_KEY) === '1'; } catch { return false; } });
  const may = !!admin && (admin.role === 'owner' || admin.role === 'admin');
  const owner = admin?.role === 'owner'; // domains, e-mail and backups are the owner's pages
  const q = useQuery({ queryKey: ['setup'], enabled: may && !hidden, refetchInterval: 60_000, queryFn: () => api<Setup>('GET', '/api/admin/setup') });
  const d = q.data;
  if (!may || hidden || !d) return null;
  const steps: { k: string; done: boolean; to: string }[] = [
    // before the streams: where they go, what is sold, where they come from (the provider's connection limit)
    { k: 'categories', done: d.categories > 0, to: '/categories' },
    { k: 'bouquets', done: d.bouquets > 0, to: '/bouquets' },
    { k: 'provider', done: d.providers > 0, to: '/providers' },
    { k: 'source', done: d.channels > 0, to: '/import' },
    { k: 'package', done: d.packages > 0, to: '/packages' },
    { k: 'line', done: d.lines > 0, to: '/lines/new' },
    { k: 'play', done: d.played, to: '/lines' },
    ...(owner ? [
      { k: 'domain', done: d.domain, to: '/settings#domains' },
      { k: 'mail', done: d.mail, to: '/settings#mail' },
    ] : []),
    { k: 'two_factor', done: d.two_factor, to: '/account' },
    ...(owner ? [{ k: 'backup', done: d.backup, to: '/backups' }] : []),
  ];
  const done = steps.filter((s) => s.done).length;
  if (done === steps.length) return null;
  const next = steps.findIndex((s) => !s.done);
  const hide = () => { try { localStorage.setItem(HIDE_KEY, '1'); } catch { /* private mode: hidden until the page is loaded again */ } setHidden(true); };
  return (
    <section className={cn('rounded-lg border border-border bg-surface p-5 shadow-[var(--card-shadow,0_0_#0000)]', className)} aria-labelledby="setup-title">
      <div className="flex items-start gap-3">
        <div className="min-w-0 flex-1">
          <h2 id="setup-title" className="text-sm font-semibold text-text">{t('admin.checklist_title')}</h2>
          <p className="mt-0.5 text-[13px] text-muted">{t('admin.checklist_text')}</p>
        </div>
        <span className="tabular shrink-0 text-sm text-text-2">{done}/{steps.length}</span>
        <Button variant="ghost" size="icon-sm" icon={<X />} aria-label={t('admin.checklist_hide')} title={t('admin.checklist_hide')} onClick={hide} />
      </div>
      <div className="mt-3 h-1.5 overflow-hidden rounded-full bg-surface-3" role="progressbar" aria-valuemin={0} aria-valuemax={steps.length} aria-valuenow={done}>
        <div className="h-full rounded-full bg-primary motion-safe:transition-all" style={{ width: `${Math.round((done / steps.length) * 100)}%` }} />
      </div>
      <ol className="mt-4 divide-y divide-border rounded-lg border border-border">
        {steps.map((s, i) => (
          <li key={s.k} className="flex items-center gap-3 px-3 py-2.5">
            <span className={cn('grid size-6 shrink-0 place-items-center rounded-full text-xs font-semibold', s.done ? 'bg-success text-white' : i === next ? 'bg-primary text-primary-fg' : 'border border-border text-text-2')}>
              {s.done ? <Check className="size-3.5" aria-hidden /> : i + 1}
            </span>
            <div className="min-w-0 flex-1">
              <p className={cn('text-sm', s.done ? 'text-text-2' : 'font-medium text-text')}>{t(`admin.checklist_${s.k}`)}{s.done && <span className="sr-only"> – {t('admin.checklist_done')}</span>}</p>
              {!s.done && <p className="text-xs text-text-2">{t(`admin.checklist_${s.k}_text`)}</p>}
            </div>
            {!s.done && <Link to={s.to} className={buttonClass({ size: 'sm', variant: i === next ? 'primary' : 'secondary' })}>{t('admin.checklist_open')}</Link>}
          </li>
        ))}
      </ol>
    </section>
  );
}
