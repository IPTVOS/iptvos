import { useState } from 'react';
import { CalendarClock, CircleAlert, Clock, Link2, Pencil, RefreshCw, Trash2, Upload, Wand2 } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { fmtRelative, formatLocale } from '../lib/format';
import { uploadFile } from '../lib/upload';
import { useDeleteEPGSource, useEPGAutoMap, useEPGSources, useRefreshEPGSource, useSaveEPGSource, type EPGSourceInput } from '../lib/queries';
import type { EPGMapResult, EPGSource } from '../lib/types';
import { OffsetSelect } from './EPGPicker';
import {
  Alert, Badge, Button, Card, DataTable, actionsColumn, Modal, EmptyState, Field, Input, NumberInput, Menu, Meter, PageHeader, StatCard, Switch,
  FormModal, Segmented, cn, useDeleteAction, useToast, type Column,
} from '../components/ui';
import { useNewParam } from '../lib/useNewParam';
import { EPGShowcase, iptvosCode, iptvosLabel } from './EPGShowcase';
import { EPGReview } from './EPGReview';

export function EPGPage() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const sources = useEPGSources();
  const refresh = useRefreshEPGSource();
  const del = useDeleteEPGSource();
  const deleteWith = useDeleteAction();
  const toast = useToast();
  const [drawer, setDrawer] = useState<EPGSource | 'new' | null>(null);
  useNewParam(() => setDrawer('new'));
  const [mapping, setMapping] = useState(false);
  const [refreshing, setRefreshing] = useState<number | null>(null);
  const stats = sources.data?.stats;

  const reload = async (s: EPGSource) => {
    setRefreshing(s.id);
    try {
      const r = await refresh.mutateAsync(s.id);
      toast(t('admin.epg_imported', { channels: r.channels, programmes: r.programmes.toLocaleString(formatLocale()) }));
    } catch (e) { toast((e as Error).message, 'error'); } finally { setRefreshing(null); }
  };
  const remove = (s: EPGSource) => deleteWith({ title: t('admin.delete_epg_title', { name: s.name }), description: t('admin.delete_epg_desc'), action: () => del.mutateAsync(s.id) });

  const importState = (s: EPGSource) => refreshing === s.id ? <span className="flex items-center gap-1.5 text-text-2"><RefreshCw className="size-3.5 animate-spin" />{t('admin.importing')}</span>
      : s.last_error ? (
        <span className="flex max-w-80 items-start gap-1.5 whitespace-normal">
          <CircleAlert className="mt-0.5 size-3.5 shrink-0 text-danger" />
          <span className="min-w-0">
            <span className="block break-words text-danger">{s.last_error}</span>
            {s.channel_count > 0 && <span className="block text-xs text-muted">{s.last_ok_at ? t('admin.epg_keeps_from', { when: fmtRelative(s.last_ok_at, lang) }) : t('admin.epg_keeps')}</span>}
          </span>
        </span>
      )
      : s.last_fetched_at ? <span className="text-text-2">{fmtRelative(s.last_fetched_at, lang)}<span className="block text-xs text-muted">{t('admin.every_n_hours', { n: s.refresh_hours })}</span></span>
      : <span className="text-muted">{t('admin.not_fetched_yet')}</span>;

  const columns: Column<EPGSource>[] = [
    {
      key: 'name', header: t('admin.col_name'), sortValue: (s) => s.name,
      cell: (s) => (
        <div className="min-w-0">
          <div className="flex items-center gap-2"><span className="font-medium">{s.name}</span>{!s.enabled && <Badge>{t('admin.disabled_flag')}</Badge>}</div>
          {iptvosCode(s.url) ? <span className="block text-xs text-muted">{iptvosLabel(t, iptvosCode(s.url), lang)}</span>
            : uploadName(s.url) ? <span className="block max-w-96 truncate text-xs text-muted">{t('admin.epg_from_file')}: {uploadName(s.url)}</span>
            : <code className="block max-w-96 truncate text-xs text-muted">{s.url}</code>}
        </div>
      ),
    },
    { key: 'prio', header: t('admin.priority'), align: 'right', sortValue: (s) => s.priority, hideBelow: 'md', cell: (s) => <span className="tabular">{s.priority}</span> },
    {
      key: 'data', header: t('admin.epg_data'), align: 'right',
      cell: (s) => (
        <div className="text-right">
          <div className="tabular">{t(s.channel_count === 1 ? 'admin.n_channels_one' : 'admin.n_channels', { n: s.channel_count })}</div>
          <div className="tabular text-xs text-muted">{t('admin.n_programmes', { n: s.programme_count.toLocaleString(formatLocale()) })}</div>
        </div>
      ),
    },
    {
      key: 'status', header: t('admin.col_status'),
      cell: (s) => <>{importState(s)}{s.zone_notice && refreshing !== s.id && (
        <span className="mt-1 flex max-w-80 items-start gap-1.5 text-xs whitespace-normal text-text-2">
          <Clock className="mt-0.5 size-3.5 shrink-0 text-warning" /><span>{t(`admin.epg_zone_${s.zone_notice}`, { zone: s.zone })}</span>
        </span>
      )}</>,
    },
    actionsColumn(t('admin.actions'), (s) => canWrite && (
        <Menu label={t('admin.actions')} items={[
          { label: t('admin.epg_refresh_now'), icon: <RefreshCw />, onSelect: () => reload(s) },
          { label: t('admin.edit'), icon: <Pencil />, onSelect: () => setDrawer(s) },
          'separator',
          { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => remove(s) },
        ]} />
      ),
    ),
  ];

  return (
    <>
      <PageHeader title={t('admin.nav_epg')} description={t('admin.epg_sub')}
        actions={canWrite && <>
          <Button icon={<Wand2 />} onClick={() => setMapping(true)} disabled={!sources.data?.sources.length}>{t('admin.epg_automap')}</Button>
          <Button icon={<Link2 />} onClick={() => setDrawer('new')}>{t('admin.epg_add_own')}</Button>
        </>} />

      <div className="mb-5 grid grid-cols-1 gap-5 lg:grid-cols-3">
        <StatCard label={t('admin.epg_with_guide')} loading={!stats}
          value={stats && <>{stats.with_guide.toLocaleString(formatLocale())} <span className="text-sm font-normal text-muted">/ {stats.live_channels.toLocaleString(formatLocale())}</span></>}>
          {stats && <Meter tone="progress" value={stats.with_guide} max={Math.max(1, stats.live_channels)} className="mt-2" />}
        </StatCard>
        <StatCard label={t('admin.epg_with_id')} loading={!stats} value={stats?.with_epg_id.toLocaleString(formatLocale())} sub={t('admin.epg_with_id_hint')} />
        <StatCard label={t('admin.epg_player_url')} value={<code className="block text-[13px] break-all">/xmltv.php?username=…&password=…</code>} sub={t('admin.epg_player_url_hint')} />
      </div>


      <EPGShowcase sources={sources.data?.sources ?? []} canWrite={canWrite} />

      <Card>
        <DataTable rows={sources.data?.sources} columns={columns} rowKey={(s) => s.id} loading={sources.isLoading} pageSize={0}
          onRowClick={canWrite ? (s) => setDrawer(s) : undefined}
          empty={<EmptyState icon={<CalendarClock />} title={t('admin.epg_empty')} description={t('admin.epg_empty_sub')}
            action={canWrite && <Button icon={<Link2 />} onClick={() => setDrawer('new')}>{t('admin.epg_add_own')}</Button>} />} />
      </Card>
      <p className="mt-3 text-xs text-muted">{t('admin.epg_priority_hint')}</p>

      {(sources.data?.sources.length ?? 0) > 0 && <div className="mt-5"><EPGReview /></div>}

      {drawer && <SourceDrawer key={drawer === 'new' ? 'new' : drawer.id} source={drawer === 'new' ? undefined : drawer} onClose={() => setDrawer(null)} />}
      {mapping && <AutoMapDrawer onClose={() => setMapping(false)} />}
    </>
  );
}

/** The file name of a source made of an uploaded guide ("upload:<id>/<name>"). */
const uploadName = (url: string) => (url.startsWith('upload:') ? url.slice(url.indexOf('/') + 1) : '');

function SourceDrawer({ source, onClose }: { source?: EPGSource; onClose: () => void }) {
  const { t } = useI18n();
  const save = useSaveEPGSource();
  const [name, setName] = useState(source?.name ?? '');
  const stored = uploadName(source?.url ?? '');
  const [from, setFrom] = useState<'url' | 'file'>(stored ? 'file' : 'url');
  const [url, setUrl] = useState(stored ? '' : source?.url ?? '');
  const [file, setFile] = useState<File | null>(null);
  const [priority, setPriority] = useState(source?.priority ?? 100);
  const [hours, setHours] = useState(source?.refresh_hours ?? 12);
  const [offset, setOffset] = useState(source?.time_offset ?? 0);
  const [enabled, setEnabled] = useState(source?.enabled ?? true);

  const submit = async () => {
    if (!name.trim() || (from === 'url' ? !url.trim() : !file && !stored)) throw new Error(t('admin.required'));
    const address = from === 'url' ? url.trim() : file ? (await uploadFile<{ url: string }>(`/api/admin/epg/upload?${new URLSearchParams({ name: file.name })}`, file)).url : source!.url;
    const body: EPGSourceInput = { name: name.trim(), url: address, priority, refresh_hours: hours, time_offset: offset, enabled };
    await save.mutateAsync({ id: source?.id, body });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} saving={save.isPending} success={source ? undefined : t('admin.epg_source_added')} width={540} title={source ? source.name : t('admin.epg_add_source')} description={t('admin.epg_source_sub')}>
      <Field label={t('admin.col_name')} required>{(id) => <Input id={id} value={name} onChange={(e) => setName(e.target.value)} maxLength={100} />}</Field>
      <Segmented<'url' | 'file'> value={from} onChange={setFrom} options={[{ value: 'url', label: t('admin.epg_from_url') }, { value: 'file', label: t('admin.epg_from_file') }]} />
      {from === 'url' ? (
        <Field label={t('admin.epg_url')} required hint={t('admin.epg_url_hint')}>
          {(id) => <Input id={id} type="url" value={url} onChange={(e) => setUrl(e.target.value)} className="font-mono text-[13px]" placeholder="https://…/guide.xml.gz" />}
        </Field>
      ) : (
        <div className="space-y-2">
          <label className="flex h-9 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] hover:bg-surface-2 focus-within:ring-2 focus-within:ring-[var(--primary)]">
            <Upload className="size-4 shrink-0 text-muted" />
            <span className={cn('truncate', file || stored ? 'text-text' : 'text-muted')}>{file?.name ?? (stored || t('admin.epg_file_pick'))}</span>
            <input type="file" accept=".xml,.xmltv,.gz,application/xml,text/xml,application/gzip" className="sr-only" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
          </label>
          <p className="text-xs text-muted">{t('admin.epg_file_hint')}</p>
        </div>
      )}
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.priority')} hint={t('admin.priority_hint')}>
          {(id) => <NumberInput id={id} min={0} max={1000} value={priority} onChange={(v) => setPriority(v)} className="tabular" />}
        </Field>
        <Field label={t('admin.refresh_every')} hint={t('admin.hours')}>
          {(id) => <NumberInput id={id} min={1} max={168} value={hours} onChange={(v) => setHours(v)} className="tabular" />}
        </Field>
      </div>
      {source?.zone_notice && <Alert tone="warning">{t(`admin.epg_zone_${source.zone_notice}`, { zone: source.zone })}</Alert>}
      <Field label={t('admin.epg_offset')} hint={t('admin.epg_source_offset_hint')}>
        {(id) => <OffsetSelect id={id} value={offset} onChange={setOffset} className="max-w-xs" />}
      </Field>
      <Switch checked={enabled} onChange={setEnabled} label={t('admin.f_enabled')} description={t('admin.epg_enabled_desc')} />
    </FormModal>
  );
}

function AutoMapDrawer({ onClose }: { onClose: () => void }) {
  const { t } = useI18n();
  const map = useEPGAutoMap();
  const toast = useToast();
  const [preview, setPreview] = useState<EPGMapResult | null>(null);
  const [error, setError] = useState<string | null>(null);
  const run = async (apply: boolean) => {
    setError(null);
    try {
      const r = await map.mutateAsync(apply);
      if (apply) { toast(t(r.mapped === 1 ? 'admin.epg_mapped_one' : 'admin.epg_mapped', { n: r.mapped })); onClose(); } else setPreview(r);
    } catch (e) { setError((e as Error).message); }
  };
  return (
    <Modal open onClose={onClose} width={640} title={t('admin.epg_automap')} description={t('admin.epg_automap_sub')}
      footer={<>
        <Button onClick={onClose}>{t('admin.cancel')}</Button>
        {preview ? <Button variant="primary" icon={<Wand2 />} loading={map.isPending} disabled={preview.mapped === 0} onClick={() => run(true)}>{t(preview.mapped === 1 ? 'admin.epg_apply_n_one' : 'admin.epg_apply_n', { n: preview.mapped })}</Button>
          : <Button variant="primary" loading={map.isPending} onClick={() => run(false)}>{t('admin.preview')}</Button>}
      </>}>
      {error && <Alert tone="danger">{error}</Alert>}
      {!preview && <p className="text-sm text-text-2">{t('admin.epg_automap_explain')}</p>}
      {preview && (
        <>
          <div className="grid grid-cols-2 gap-3 sm:grid-cols-4">
            {([['epg_new', preview.mapped - preview.corrected, 'success'], ['epg_corrected', preview.corrected, 'warning'], ['epg_unchanged', preview.already, 'neutral'], ['epg_nomatch', preview.no_match, 'neutral']] as const).map(([k, n, tone]) => (
              <div key={k} className="rounded-lg border border-border p-3">
                <div className="text-xs text-muted">{t(`admin.${k}`)}</div>
                <div className={`text-xl font-semibold tabular ${tone === 'success' ? 'text-success' : tone === 'warning' ? 'text-warning' : ''}`}>{n.toLocaleString(formatLocale())}</div>
              </div>
            ))}
          </div>
          {preview.unsure > 0 && <Alert tone="info">{t(preview.unsure === 1 ? 'admin.epg_unsure_note_one' : 'admin.epg_unsure_note', { n: preview.unsure })}</Alert>}
          {preview.samples.length > 0 && (
            <div className="max-h-96 overflow-y-auto rounded-md border border-border">
              <table className="w-full text-[13px]">
                <thead><tr className="border-b border-border text-left text-xs text-muted">
                  <th className="px-3 py-1.5 font-medium">{t('admin.col_channel')}</th>
                  <th className="px-3 py-1.5 font-medium">{t('admin.col_epg_id')}</th>
                  <th className="hidden px-3 py-1.5 font-medium sm:table-cell">{t('admin.section_source')}</th>
                </tr></thead>
                <tbody>
                  {preview.samples.map((s, i) => (
                    <tr key={i} className="border-b border-border last:border-0">
                      <td className="px-3 py-1.5">{s.stream}</td>
                      <td className="px-3 py-1.5">
                        {s.old_id && <code className="mr-1 text-xs text-muted line-through">{s.old_id}</code>}
                        <code className="text-xs text-primary">{s.channel_id}</code>
                      </td>
                      <td className="hidden px-3 py-1.5 text-xs text-muted sm:table-cell">{s.source}</td>
                    </tr>
                  ))}
                </tbody>
              </table>
            </div>
          )}
        </>
      )}
    </Modal>
  );
}
