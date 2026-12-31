import { useEffect, useState } from 'react';
import { Link } from 'react-router';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { Activity, ExternalLink, LayoutList, Save } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtRelative } from '../lib/format';
import type { SettingsValues } from '../lib/types';
import type { StatusComponentAdmin, StatusPageAdmin } from '../lib/statuspage';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Checkbox, DataTable, Input, Switch, useToast, type Column, type Tone } from '../components/ui';
import { NumberField } from './NumberField';

// Settings › Status page (#187): the page on or off, how often its checks
// run and how long a problem lasts before it is public, the servers as one
// row or one each, and every component's public name and place.

const stateTone: Record<string, Tone> = { ok: 'success', degraded: 'warning', outage: 'danger', maintenance: 'info' };

export function StatusPageSettings({ v, set, ro }: {
  v: SettingsValues; set: <K extends keyof SettingsValues>(k: K) => (val: SettingsValues[K]) => void; ro: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<Activity />} accent="teal" title={t('admin.st_card_title')} description={t('admin.st_card_sub')}
          actions={<a href="/status" target="_blank" rel="noopener" className="inline-flex items-center gap-1 text-sm font-medium text-primary hover:underline">/status<ExternalLink className="size-3.5" /></a>} />
        <CardBody className="space-y-5">
          <Switch checked={v.status_page} onChange={set('status_page')} disabled={ro} label={t('admin.set_status_page')} description={t('admin.set_status_page_desc')} />
          <div className="grid items-start gap-4 sm:grid-cols-2">
            <NumberField label={t('admin.st_check_minutes')} hint={t('admin.st_check_minutes_hint')} value={v.status_check_minutes}
              onChange={set('status_check_minutes')} min={1} max={15} suffix={t('admin.minutes')} disabled={ro} />
            <NumberField label={t('admin.st_outage_minutes')} hint={t('admin.st_outage_minutes_hint')} value={v.status_outage_minutes}
              onChange={set('status_outage_minutes')} min={5} max={60} suffix={t('admin.minutes')} disabled={ro} />
          </div>
          <Switch checked={v.status_group_servers} onChange={set('status_group_servers')} disabled={ro}
            label={t('admin.st_group_servers')} description={t('admin.st_group_servers_desc')} />
          <p className="max-w-3xl text-xs text-muted">{t('admin.st_rules_note')} <Link to="/incidents?tab=maintenance" className="font-medium text-primary hover:underline">{t('admin.mt_tab')}</Link></p>
        </CardBody>
      </Card>
      <StatusComponents ro={ro} />
    </div>
  );
}

function StatusComponents({ ro }: { ro: boolean }) {
  const { t, lang } = useI18n();
  const q = useQuery({ queryKey: ['status-page-admin'], refetchInterval: 60_000, queryFn: () => api<StatusPageAdmin>('GET', '/api/admin/status-page') });
  const cols: Column<StatusComponentAdmin>[] = [
    { key: 'name', header: t('admin.st_col_component'), width: 'w-48', mobile: 'title', cell: (c) => <div className="min-w-0">
      <p className="truncate font-medium text-text" title={c.team_name}>{c.team_name}</p>
      {t(`admin.st_kind_${c.kind}`) !== c.team_name && <p className="truncate text-xs text-muted">{t(`admin.st_kind_${c.kind}`)}</p>}</div> },
    { key: 'public', header: t('admin.st_col_public'), className: 'w-full max-w-0', cell: (c) => <ComponentEdit c={c} ro={ro} /> },
    { key: 'state', header: t('admin.st_col_state'), width: 'w-52', cell: (c) => <div className="min-w-0 space-y-0.5">
      <Badge tone={stateTone[c.state] ?? 'neutral'} dot>{t(`account.st_state_${c.state}`)}</Badge>
      <p className="text-xs text-muted">{c.last_check ? t('admin.st_last_check', { when: fmtRelative(c.last_check, lang), result: t(`admin.st_result_${c.last_result}`) }) : t('admin.st_not_checked')}
        {c.why ? ` · ${t(`admin.st_why_${c.why}`)}` : ''}</p>
      {c.ops_incident_id ? <Link to={`/incidents/${c.ops_incident_id}`} className="text-xs font-medium text-primary hover:underline">{t('admin.st_open_incident')}</Link> : null}
    </div> },
  ];
  return (
    <Card>
      <CardHeader icon={<LayoutList />} accent="blue" title={t('admin.st_components')} description={t('admin.st_components_sub')} />
      {q.isError && q.data && <CardBody><Alert tone="danger">{(q.error as Error).message}</Alert></CardBody>}
      <DataTable rows={q.data?.components} loading={q.isLoading} columns={cols} rowKey={(c) => c.key} fixed
        empty={t('admin.st_components_empty')} />
      {q.data && <CardBody className="border-t border-border text-xs text-muted">
        {t('admin.st_next_check', { when: fmtRelative(q.data.next_check, lang), n: q.data.check_minutes })}
      </CardBody>}
    </Card>
  );
}

/** A component's public name, shown or hidden, and place: saved on its own. */
function ComponentEdit({ c, ro }: { c: StatusComponentAdmin; ro: boolean }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const [name, setName] = useState(c.public_name);
  const [shown, setShown] = useState(!c.hidden);
  const [pos, setPos] = useState(String(c.position));
  const [busy, setBusy] = useState(false);
  useEffect(() => { setName(c.public_name); setShown(!c.hidden); setPos(String(c.position)); }, [c.public_name, c.hidden, c.position]);
  const dirty = name !== c.public_name || shown === c.hidden || Number(pos) !== c.position;
  const save = async () => {
    setBusy(true);
    try {
      await api('PUT', `/api/admin/status-page/components/${encodeURIComponent(c.key)}`, { public_name: name.trim(), hidden: !shown, position: Math.max(0, Number(pos) || 0) });
      qc.invalidateQueries({ queryKey: ['status-page-admin'] });
      toast(t('admin.saved'));
    } catch (e) { toast((e as Error).message, 'error'); } finally { setBusy(false); }
  };
  return (
    <div className="space-y-1">
      <div className="grid grid-cols-[minmax(0,1fr)_5rem_auto_auto] items-center gap-3">
        <Input value={name} maxLength={60} disabled={ro} placeholder={c.default_name} aria-label={t('admin.st_col_public')}
          onChange={(e) => setName(e.target.value)} onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); if (dirty) save(); } }} />
        <Input value={pos} type="number" min={0} max={100000} disabled={ro} aria-label={t('admin.st_position')} title={t('admin.st_position')} className="tabular"
          onChange={(e) => setPos(e.target.value)} />
        <Checkbox checked={shown} disabled={ro} onChange={setShown} label={t('admin.st_shown')} />
        {ro ? <span /> : <Button type="button" size="sm" icon={<Save />} disabled={!dirty} loading={busy} onClick={save}>{t('admin.save')}</Button>}
      </div>
      {!c.shown && !c.hidden && <p className="text-xs text-muted">{t(c.kind === 'server' ? 'admin.st_hidden_grouped' : 'admin.st_hidden_each')}</p>}
    </div>
  );
}
