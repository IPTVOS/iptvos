import { useState } from 'react';
import { Check, ListPlus, RefreshCcw, X } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative } from '../lib/format';
import { useProviderAutoAdd, useSaveProvider, useSkipAutoAdd } from '../lib/queries';
import type { RunMode } from '../lib/runMode';
import type { Provider } from '../lib/types';
import { ModeSelect } from './ChannelMode';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Field, NumberInput, Switch, useConfirm, useToast } from '../components/ui';

/** New entries of the imported groups, added once a day; more than the limit wait here for an answer. */
export function AutoAddCard({ provider: p }: { provider: Provider }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const toast = useToast();
  const confirm = useConfirm();
  const save = useSaveProvider();
  const run = useProviderAutoAdd(p.id);
  const skip = useSkipAutoAdd(p.id);
  const [limit, setLimit] = useState<number | null>(null); // typed, not saved yet
  const r = p.auto_add_result;
  const n = (v: number) => v.toLocaleString(lang);
  const added = r ? r.channels + r.movies + r.episodes : 0;
  const busy = save.isPending || run.isPending || skip.isPending;

  const change = async (body: { auto_add?: boolean; auto_add_limit?: number; auto_add_mode?: RunMode }) => {
    try { await save.mutateAsync({ id: p.id, body }); setLimit(null); toast(t('admin.saved'), 'success'); } catch (e) { toast((e as Error).message, 'error'); }
  };
  const check = async (approve: boolean) => {
    try {
      const x = await run.mutateAsync(approve);
      const sum = x.channels + x.movies + x.episodes;
      toast(x.waiting > 0 ? t('admin.pauto_waiting', { n: n(x.waiting) }) : sum > 0 ? lastAdded(x) : t('admin.pauto_last_none', { time: fmtRelative(x.at, lang) }), 'success');
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  const lastAdded = (x: NonNullable<typeof r>) =>
    t('admin.pauto_last_added', { time: fmtRelative(x.at, lang), channels: n(x.channels), movies: n(x.movies), episodes: n(x.episodes) });
  const leaveOut = async () => {
    if (!await confirm({ title: t('admin.pauto_skip'), description: t('admin.pauto_skip_desc'), confirmLabel: t('admin.pauto_skip'), cancelLabel: t('admin.cancel') })) return;
    try { await skip.mutateAsync(); } catch (e) { toast((e as Error).message, 'error'); }
  };
  const names = r && r.names.length > 0 && (
    <span className="text-muted">{r.names.join(', ')}{(r.waiting || added) > r.names.length && ' …'}</span>
  );

  return (
    <Card className="mb-4">
      <CardHeader icon={<ListPlus />} accent="green" title={t('admin.pauto_title')} description={t('admin.pauto_sub')}
        actions={canWrite && p.auto_add && p.enabled && <Button size="sm" variant="ghost" icon={<RefreshCcw />} loading={run.isPending} disabled={busy} onClick={() => check(false)}>{t('admin.pauto_check')}</Button>} />
      <CardBody className="space-y-4">
        <div className="grid gap-4 sm:grid-cols-2">
          <Switch checked={p.auto_add} disabled={!canWrite || busy} onChange={(v) => change({ auto_add: v })} label={t('admin.pauto_on')} description={t('admin.pauto_on_hint')} />
          {p.auto_add && (
            <Field label={t('admin.pauto_limit')} hint={t('admin.pauto_limit_hint')}>
              {(id) => (
                <div className="flex gap-2">
                  <NumberInput id={id} integer min={1} max={10000} fallback={200} value={limit ?? p.auto_add_limit} disabled={!canWrite} onChange={setLimit} />
                  {canWrite && limit !== null && limit !== p.auto_add_limit && <Button loading={save.isPending} onClick={() => change({ auto_add_limit: limit })}>{t('admin.save')}</Button>}
                </div>
              )}
            </Field>
          )}
          {p.auto_add && <ModeSelect value={p.auto_add_mode ?? 'on_demand'} disabled={!canWrite || busy} onChange={(v) => change({ auto_add_mode: v })} />}
        </div>
        {p.auto_add && r && r.waiting > 0 && (
          <Alert tone="warning" title={t('admin.pauto_waiting', { n: n(r.waiting) })}>
            <p className="[overflow-wrap:anywhere]">{names}</p>
            {canWrite && (
              <div className="mt-3 flex flex-wrap gap-2">
                <Button size="sm" variant="primary" icon={<Check />} loading={run.isPending} disabled={busy} onClick={() => check(true)}>{t('admin.pauto_add_all', { n: n(r.waiting) })}</Button>
                <Button size="sm" icon={<X />} loading={skip.isPending} disabled={busy} onClick={leaveOut}>{t('admin.pauto_skip')}</Button>
              </div>
            )}
          </Alert>
        )}
        {p.auto_add && r?.error && <Alert tone="danger">{t('admin.pauto_failed', { time: fmtRelative(r.at, lang), error: r.error })}</Alert>}
        {p.auto_add && !(r && (r.waiting > 0 || r.error)) && (
          <p className="text-[13px] text-text-2 [overflow-wrap:anywhere]">
            {!r ? t('admin.pauto_never') : added === 0 ? t(r.similar ? 'admin.pauto_last_checked' : 'admin.pauto_last_none', { time: fmtRelative(r.at, lang) }) : <>{lastAdded(r)} {names}</>}
          </p>
        )}
        {p.auto_add && r && !!r.similar && (
          <p className="text-[13px] text-text-2">{t('admin.pauto_similar', { n: n(r.similar) })}</p>
        )}
        {p.auto_add && r && r.new_groups.length > 0 && (
          <div>
            <p className="text-[13px] font-medium text-text">{t('admin.pauto_groups')}</p>
            <p className="mt-0.5 mb-2 text-xs text-muted">{t('admin.pauto_groups_hint')}</p>
            <div className="flex flex-wrap gap-1.5">
              {r.new_groups.map((g) => <Badge key={g.type + g.name}>{g.name} ({n(g.count)})</Badge>)}
            </div>
          </div>
        )}
      </CardBody>
    </Card>
  );
}
