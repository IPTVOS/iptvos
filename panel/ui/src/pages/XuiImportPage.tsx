import { useMemo, useState } from 'react';
import { useQuery } from '@tanstack/react-query';
import { DatabaseBackup, Download, FlaskConical, Import, Trash2, Upload } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { api } from '../lib/api';
import { dateTime, fmtBytes } from '../lib/format';
import { deleteXuiBackup, fetchXuiRun, useXuiAnalyze, useXuiImport, useXuiRuns, type ImportPhase, type XuiReportItem, type XuiAnalysis, type XuiImportInput, type XuiImportResult, type XuiPart, type XuiStartMode, type XuiNote, type XuiSection } from '../lib/queries';
import { Alert, Badge, Button, Card, CardBody, CardHeader, Checkbox, EmptyState, Field, Meter, PageHeader, Select, cn, errorMessage, useConfirm } from '../components/ui';

type Uploaded = { id: string; name: string; size: number };

/** Sends the backup with progress (a backup may be gigabytes; fetch has no upload progress). */
function uploadBackup(file: File, onProgress: (sent: number) => void): Promise<Uploaded> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', '/api/admin/import/xui/upload');
    xhr.withCredentials = true;
    xhr.setRequestHeader('X-Requested-With', 'iptvos');
    xhr.upload.onprogress = (e) => onProgress(e.loaded);
    xhr.onload = () => {
      let data: { id?: string; name?: string; size?: number; error?: { message?: string } } | null = null;
      try { data = JSON.parse(xhr.responseText); } catch { /* not JSON */ }
      if (xhr.status >= 200 && xhr.status < 300 && data?.id) resolve({ id: data.id, name: data.name ?? file.name, size: data.size ?? file.size });
      else reject(new Error(data?.error?.message || xhr.statusText || `HTTP ${xhr.status}`));
    };
    xhr.onerror = () => reject(new Error('network error'));
    const fd = new FormData();
    fd.append('file', file, file.name);
    xhr.send(fd);
  });
}

const levelTone = { info: 'neutral', partial: 'info', skipped: 'warning' } as const;

/** Sections a catalog import writes, and the counts it reports, in the order shown. */
const catalogSections = ['categories', 'providers', 'epg', 'live', 'movies', 'series', 'bouquets', 'packages', 'resellers', 'lines'];
const countKeys = ['created', 'existing', 'merged', 'renamed', 'already', 'updated', 'in_library', 'kept_id', 'new_id', 'backup_sources', 'episodes',
  'library_created', 'extra_categories', 'no_category', 'channels', 'title_categories', 'bouquets_missing',
  'mag', 'restream', 'for_reseller', 'for_operator', 'username_taken', 'mac_taken', 'no_bouquets', 'rules_dropped', 'settings_dropped', 'extra_boxes', 'disabled_no_bouquets',
  'groups_created', 'groups_matched', 'group_all_packages', 'matched', 'credits', 'lines_assigned', 'disabled', 'tier_changed', 'email_placeholder', 'email_taken', 'dns_dropped', 'changed', 'gone', 'credits_taken',
  'restart_scheduled', 'headers', 'channel_settings', 'server_tree_applied', 'server_tree_partial', 'server_tree_not_applied', 'not_carried'];
const countTone: Record<string, 'success' | 'info' | 'warning' | 'neutral'> = { created: 'success', kept_id: 'success', new_id: 'warning', renamed: 'info', no_category: 'warning',
  username_taken: 'warning', mac_taken: 'warning', no_bouquets: 'warning', rules_dropped: 'warning', settings_dropped: 'warning', extra_boxes: 'warning', disabled_no_bouquets: 'warning', for_operator: 'info',
  groups_created: 'success', groups_matched: 'info', group_all_packages: 'warning', matched: 'info', tier_changed: 'info', email_placeholder: 'warning', email_taken: 'warning', dns_dropped: 'warning', changed: 'info', gone: 'warning', credits_taken: 'warning',
  server_tree_applied: 'success', server_tree_partial: 'warning', server_tree_not_applied: 'warning', not_carried: 'warning' };
const parts: XuiPart[] = ['live', 'movies', 'series', 'packages', 'resellers', 'lines'];

type Translate = ReturnType<typeof useI18n>['t'];

/** A count of the report: the credit counts come in tenths of a credit (panel/internal/credit). */
const countValue = (key: string, n: number) => (key === 'credits' || key === 'credits_taken' ? n / 10 : n);

/** A CSV cell: quoted when needed; text a spreadsheet would run as a formula is kept as text. */
const csvCell = (v: string | number) => {
  let s = String(v);
  if (typeof v === 'string' && /^[=+\-@\t\r]/.test(s)) s = `'${s}`;
  return /[",;\r\n]/.test(s) ? `"${s.replace(/"/g, '""')}"` : s;
};

/** The report of an import (or a dry run) as CSV: the counts, then the records behind them. */
function reportCsv(t: Translate, counts: Record<string, Record<string, number>>, items: XuiReportItem[], cut?: boolean): string {
  const rows: (string | number)[][] = [[t('admin.xui_csv_section'), t('admin.xui_csv_result'), t('admin.xui_csv_count'), t('admin.xui_csv_xui_id'), t('admin.xui_csv_name'), t('admin.xui_csv_detail')]];
  for (const k of catalogSections) {
    const c = counts[k] ?? {};
    for (const n of countKeys) if ((c[n] ?? 0) > 0) rows.push([t(`admin.xui_sec_${k}`), t(`admin.xui_done_${n}`, { n: countValue(n, c[n]).toLocaleString() }), countValue(n, c[n]), '', '', '']);
  }
  for (const it of items) rows.push([t(`admin.xui_sec_${it.section}`), it.what, '', it.xui_id, it.name, it.detail ?? '']);
  if (cut) rows.push(['', t('admin.xui_report_cut', { n: items.length.toLocaleString() }), '', '', '', '']);
  // a byte order mark: spreadsheets then read the file as UTF-8
  return '\uFEFF' + rows.map((r) => r.map(csvCell).join(',')).join('\r\n') + '\r\n';
}

function saveReport(name: string, csv: string) {
  const a = document.createElement('a');
  a.href = URL.createObjectURL(new Blob([csv], { type: 'text/csv;charset=utf-8' }));
  a.download = name;
  a.click();
  setTimeout(() => URL.revokeObjectURL(a.href), 1000);
}

const reportName = (what: string) => `xui-import-${what}-${new Date().toISOString().slice(0, 10)}.csv`;
/** Result sections that belong to one part (shown when it is chosen). */
const partOf: Record<string, XuiPart> = { providers: 'live', epg: 'live', live: 'live', movies: 'movies', series: 'series', packages: 'packages', resellers: 'resellers', lines: 'lines' };

/** Catalog import (beta): map the XUI servers, try it (dry run), import it. */
function CatalogImport({ backup, analysis, onImported }: { backup: Uploaded; analysis: XuiAnalysis; onImported: () => void }) {
  const { t } = useI18n();
  const confirm = useConfirm();
  const [only, setOnly] = useState<XuiStartMode>('');
  const [ids, setIds] = useState<XuiImportInput['ids']>('keep_free');
  const [chosen, setChosen] = useState<XuiPart[]>(parts);
  const [vodMode, setVodMode] = useState<XuiImportInput['vod_mode']>('direct');
  const moving = (key: string) => { const s = analysis.sections.find((x) => x.key === key); return s ? s.ready + s.partial : 0; };
  const withLive = chosen.includes('live');
  const withCatalog = withLive || chosen.includes('movies') || chosen.includes('series');
  const withTitles = chosen.includes('movies') || chosen.includes('series');
  const [phase, setPhase] = useState<ImportPhase>('');
  const run = useXuiImport(setPhase);
  const [result, setResult] = useState<XuiImportResult | null>(null);
  // the 2.0 stream servers (none: the engine is off or has no server)
  const engine = useQuery({ queryKey: ['engine-servers'], retry: false,
    queryFn: () => api<{ servers: { id: number; name: string; status: string }[] }>('GET', '/api/admin/engine') });
  const engineServers = useMemo(() => (engine.data?.servers ?? []).filter((s) => s.status !== 'cancelled'), [engine.data]);
  const [engineChoice, setEngineChoice] = useState<Record<string, number>>({});
  const engineMap = useMemo(() => {
    const byName = new Map(engineServers.map((o) => [o.name.trim().toLowerCase(), o.id]));
    const out: Record<string, number> = {};
    for (const x of analysis.servers) out[x.id] = engineChoice[x.id] ?? byName.get(x.name.trim().toLowerCase()) ?? 0;
    return out;
  }, [engineServers, analysis.servers, engineChoice]);

  const go = async (dry: boolean) => {
    if (!dry && !(await confirm({ title: t('admin.xui_import_confirm_title'), description: t('admin.xui_import_confirm'), confirmLabel: t('admin.xui_import_run'), cancelLabel: t('admin.cancel') }))) return;
    setResult(null);
    run.mutate({ id: backup.id, name: backup.name, dry_run: dry, engine_servers: engineServers.length ? engineMap : {}, only, ids, parts: chosen, vod_mode: vodMode }, { onSuccess: (r) => { setResult(r); if (!r.dry_run) onImported(); } });
  };

  return (
    <Card>
      <CardHeader title={t('admin.xui_import_title')} />
      <CardBody className="space-y-5">
        <p className="max-w-3xl text-[13px] text-muted">{t('admin.xui_import_sub')}</p>
        <fieldset className="space-y-2">
          <legend className="text-[13px] font-medium text-text">{t('admin.xui_import_parts')}</legend>
          <div className="flex flex-wrap gap-x-6 gap-y-2">
            {parts.map((x) => (
              <Checkbox key={x} checked={chosen.includes(x)} disabled={run.isPending || (chosen.length === 1 && chosen.includes(x))}
                label={t(`admin.xui_part_${x}`, { n: moving(x).toLocaleString() })}
                onChange={(v) => { setChosen(parts.filter((p) => (p === x ? v : chosen.includes(p)))); setResult(null); }} />
            ))}
          </div>
          <p className="max-w-3xl text-xs text-muted">{t('admin.xui_import_parts_hint')}</p>
        </fieldset>
        {chosen.includes('resellers') && <Alert tone="info">{t('admin.xui_resellers_note')}</Alert>}
        {chosen.includes('lines') && <Alert tone="info">{t('admin.xui_lines_note')}</Alert>}
        {withLive && analysis.servers.length > 0 && (
          <div className="space-y-2">
            <h3 className="text-[13px] font-medium text-text">{t('admin.xui_import_servers')}</h3>
            <p className="max-w-3xl text-xs text-muted">{t('admin.xui_import_servers_hint')}</p>
            {engineServers.length > 0 && <p className="max-w-3xl text-xs text-muted">{t('admin.xui_import_engine_hint')}</p>}
            <ul className="divide-y divide-border rounded-lg border border-border">
              {analysis.servers.map((x) => (
                <li key={x.id} className="flex flex-wrap items-center gap-3 px-3 py-2 text-[13px]">
                  <span className="min-w-0 flex-1 truncate font-medium text-text">{x.name}</span>
                  {x.main && <Badge>{t('admin.xui_server_main')}</Badge>}
                  <span className="tabular-nums text-muted">{t('admin.xui_server_channels', { n: x.channels.toLocaleString() })}{x.always_on > 0 && ` · ${t('admin.xui_server_always_on', { n: x.always_on.toLocaleString() })}`}</span>
                  {engineServers.length > 0 && (
                    <Select className="w-56!" aria-label={t('admin.xui_import_engine_server_for', { name: x.name })} disabled={run.isPending}
                      value={engineMap[x.id] ?? 0} onChange={(e) => { setEngineChoice({ ...engineChoice, [x.id]: Number(e.target.value) }); setResult(null); }}>
                      <option value={0}>{t('admin.xui_engine_server_none')}</option>
                      {engineServers.map((o) => <option key={o.id} value={o.id}>{o.name}</option>)}
                    </Select>
                  )}
                </li>
              ))}
            </ul>
          </div>
        )}
        {withLive && <div className="grid gap-4 md:grid-cols-2">
          <Field label={t('admin.xui_opt_only')} hint={t('admin.xui_opt_only_hint')}>
            {(fid) => (
              <Select id={fid} value={only} disabled={run.isPending} onChange={(e) => { setOnly(e.target.value as XuiStartMode); setResult(null); }}>
                <option value="">{t('admin.xui_opt_only_all', { n: (analysis.live_always_on + analysis.live_on_demand).toLocaleString() })}</option>
                <option value="always_on">{t('admin.xui_opt_only_always_on', { n: analysis.live_always_on.toLocaleString() })}</option>
                <option value="on_demand">{t('admin.xui_opt_only_on_demand', { n: analysis.live_on_demand.toLocaleString() })}</option>
              </Select>
            )}
          </Field>
          <Field label={t('admin.xui_opt_ids')} hint={t(`admin.xui_opt_ids_${ids}_hint`)}>
            {(fid) => (
              <Select id={fid} value={ids} disabled={run.isPending} onChange={(e) => { setIds(e.target.value as XuiImportInput['ids']); setResult(null); }}>
                <option value="keep_free">{t('admin.xui_opt_ids_keep_free')}</option>
                <option value="keep_all">{t('admin.xui_opt_ids_keep_all')}</option>
                <option value="new">{t('admin.xui_opt_ids_new')}</option>
              </Select>
            )}
          </Field>
        </div>}
        {withTitles && (
          <div className="grid gap-4 md:grid-cols-3">
            <Field label={t('admin.xui_opt_vod_mode')} hint={t(`admin.xui_opt_vod_mode_${vodMode}_hint`)}>
              {(fid) => (
                <Select id={fid} value={vodMode} disabled={run.isPending} onChange={(e) => { setVodMode(e.target.value as XuiImportInput['vod_mode']); setResult(null); }}>
                  <option value="direct">{t('admin.xui_opt_vod_mode_direct')}</option>
                  <option value="relay">{t('admin.xui_opt_vod_mode_relay')}</option>
                </Select>
              )}
            </Field>
          </div>
        )}
        <div className="flex flex-wrap items-center gap-3">
          <Button icon={<FlaskConical />} onClick={() => void go(true)} disabled={run.isPending}>{t('admin.xui_dry_run')}</Button>
          <Button variant="primary" icon={<Import />} onClick={() => void go(false)} disabled={run.isPending}>{t('admin.xui_import_run')}</Button>
          {run.isPending && <span className="text-xs text-muted">{phase === 'read' ? t('admin.xui_reading') : phase === 'store' ? t('admin.xui_writing') : t('admin.xui_waiting')}</span>}
        </div>
        {run.error && <Alert tone="danger">{errorMessage(run.error)}</Alert>}
        {result && (
          <div className="space-y-3">
            <Alert tone={result.dry_run ? 'info' : 'success'} action={
              <Button size="sm" icon={<Download />} onClick={() => saveReport(reportName(result.import_id ? `report-${result.import_id}` : 'dry-run'), reportCsv(t, result.counts, result.items ?? [], result.items_cut))}>
                {t('admin.xui_report_download')}
              </Button>
            }>{t(result.dry_run ? 'admin.xui_result_dry' : 'admin.xui_result_done')}</Alert>
            <ul className="divide-y divide-border rounded-lg border border-border text-[13px]">
              {catalogSections.filter((k) => (partOf[k] ? chosen.includes(partOf[k]) : k !== 'categories' || withCatalog)).map((k) => {
                const c = result.counts[k] ?? {};
                const shown = countKeys.filter((n) => (c[n] ?? 0) > 0);
                return (
                  <li key={k} className="flex flex-wrap items-center gap-3 px-3 py-2">
                    <span className="w-40 shrink-0 font-medium text-text">{t(`admin.xui_sec_${k}`)}</span>
                    {shown.length === 0 ? <span className="text-muted">{t('admin.xui_done_nothing')}</span> : (
                      <span className="flex flex-wrap gap-2">
                        {shown.map((n) => <Badge key={n} tone={countTone[n] ?? 'neutral'} className="whitespace-normal! tabular-nums">{t(`admin.xui_done_${n}`, { n: countValue(n, c[n]).toLocaleString() })}</Badge>)}
                      </span>
                    )}
                  </li>
                );
              })}
            </ul>
          </div>
        )}
      </CardBody>
    </Card>
  );
}

/** The import runs kept on this panel, each with its report to download. */
function XuiRuns() {
  const { t } = useI18n();
  const runs = useXuiRuns();
  const [busy, setBusy] = useState(0);
  const [error, setError] = useState('');
  if (!runs.data?.length) return null;
  const download = async (id: number) => {
    setBusy(id); setError('');
    try {
      const r = await fetchXuiRun(id);
      saveReport(reportName(`report-${id}`), reportCsv(t, r.counts, r.items ?? [], r.items_cut));
    } catch (e) { setError(errorMessage(e)); }
    finally { setBusy(0); }
  };
  return (
    <Card>
      <CardHeader title={t('admin.xui_runs_title')} />
      <CardBody className="space-y-3">
        <p className="max-w-3xl text-[13px] text-muted">{t('admin.xui_runs_sub')}</p>
        {error && <Alert tone="danger">{error}</Alert>}
        <ul className="divide-y divide-border rounded-lg border border-border text-[13px]">
          {runs.data.map((r) => (
            <li key={r.id} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-3 py-2">
              <span className="shrink-0 tabular-nums text-text-2">{dateTime(r.created_at)}</span>
              <span className="min-w-0 flex-1 truncate font-medium text-text">{r.file_name || '—'}</span>
              <span className="text-muted">{r.sections.filter((x) => (parts as string[]).includes(x)).map((x) => t(`admin.xui_sec_${x}`)).join(', ')}</span>
              {r.created_by && <span className="text-muted">{t('admin.xui_runs_by', { name: r.created_by })}</span>}
              <Button size="sm" variant="ghost" icon={<Download />} loading={busy === r.id} disabled={busy !== 0} onClick={() => void download(r.id)}>
                {t('admin.xui_report_download')}
              </Button>
            </li>
          ))}
        </ul>
      </CardBody>
    </Card>
  );
}

/** XUI importer (beta): upload an XUI.one database backup and see what would move. */
export function XuiImportPage() {
  const { t } = useI18n();
  const [uploaded, setUploaded] = useState<Uploaded | null>(null);
  const [sending, setSending] = useState<{ sent: number; total: number } | null>(null);
  const [uploadError, setUploadError] = useState('');
  const [phase, setPhase] = useState<ImportPhase>('');
  const analyze = useXuiAnalyze(setPhase);
  const [imported, setImported] = useState(false);
  const a = analyze.data;

  const pick = async (f: File | undefined) => {
    if (!f) return;
    if (uploaded) void deleteXuiBackup(uploaded.id).catch(() => undefined);
    setUploaded(null); setUploadError(''); setImported(false); analyze.reset();
    setSending({ sent: 0, total: f.size });
    try {
      const up = await uploadBackup(f, (sent) => setSending({ sent, total: f.size }));
      setUploaded(up);
      analyze.mutate(up.id);
    } catch (e) { setUploadError((e as Error).message); }
    finally { setSending(null); }
  };
  const remove = async () => {
    if (!uploaded) return;
    try { await deleteXuiBackup(uploaded.id); setUploaded(null); analyze.reset(); }
    catch (e) { setUploadError(errorMessage(e)); }
  };

  const sectionName = (s: XuiSection) => t(`admin.xui_sec_${s.key}`);
  const noteText = (n: XuiNote) => t(`admin.xui_note_${n.code.replace('.', '_')}`, { amount: (n.amount ?? 0).toLocaleString() });
  const busy = !!sending || analyze.isPending;

  return (
    <div className="space-y-5">
      <PageHeader title={t('admin.xui_title')} description={t('admin.xui_sub')} beta />

      <Card>
        <CardHeader title={t('admin.xui_backup')} />
        <CardBody className="space-y-3">
          <div className="flex flex-wrap items-center gap-3">
            <label className={cn('flex h-9 min-w-64 flex-1 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] hover:bg-surface-2 focus-within:ring-2 focus-within:ring-[var(--primary)]', busy && 'pointer-events-none opacity-60')}>
              <Upload className="size-4 shrink-0 text-muted" />
              <span className={cn('truncate', uploaded ? 'text-text' : 'text-muted')}>
                {uploaded ? `${uploaded.name} · ${fmtBytes(uploaded.size)}` : t('admin.xui_pick')}
              </span>
              <input type="file" accept=".sql,.gz,application/sql,application/gzip" className="sr-only" disabled={busy}
                onChange={(e) => { void pick(e.target.files?.[0]); e.target.value = ''; }} />
            </label>
            {uploaded && !busy && <Button variant="ghost" icon={<Trash2 />} onClick={() => void remove()}>{t('admin.xui_remove')}</Button>}
          </div>
          <p className="max-w-3xl text-xs text-muted">{t('admin.xui_pick_hint')}</p>
          {sending && (
            <Meter tone="progress" value={sending.sent} max={Math.max(sending.total, 1)}
              label={t('admin.xui_uploading', { sent: fmtBytes(sending.sent), total: fmtBytes(sending.total) })} />
          )}
          {analyze.isPending && <p className="text-xs text-muted">{phase === 'read' ? t('admin.xui_reading') : t('admin.xui_waiting')}</p>}
          {uploadError && <Alert tone="danger">{uploadError}</Alert>}
          {analyze.error && <Alert tone="danger">{errorMessage(analyze.error)}</Alert>}
        </CardBody>
      </Card>

      {!a && !busy && !uploadError && !analyze.error && (
        <Card><EmptyState icon={<DatabaseBackup />} title={t('admin.xui_empty')} description={t('admin.xui_empty_sub')} /></Card>
      )}

      {a && (
        <>
          <Alert tone="info">
            {t('admin.xui_found', { version: a.version || '?' })} {!imported && t('admin.xui_analysis_only')}
          </Alert>
          <div className="grid gap-4 lg:grid-cols-2">
            {a.sections.map((s) => (
              <Card key={s.key}>
                <CardHeader title={sectionName(s)} actions={<span className="text-sm text-muted tabular-nums">{t('admin.xui_total', { n: s.total.toLocaleString() })}</span>} />
                <CardBody className="space-y-3">
                  {s.total === 0 ? <p className="text-[13px] text-muted">{t('admin.xui_none')}</p> : (
                    <div className="flex flex-wrap gap-2">
                      {s.ready > 0 && <Badge tone="success" className="tabular-nums">{t('admin.xui_ready', { n: s.ready.toLocaleString() })}</Badge>}
                      {s.partial > 0 && <Badge tone="info" className="tabular-nums">{t('admin.xui_partial', { n: s.partial.toLocaleString() })}</Badge>}
                      {s.skipped > 0 && <Badge tone="warning" className="tabular-nums">{t('admin.xui_skipped', { n: s.skipped.toLocaleString() })}</Badge>}
                    </div>
                  )}
                  {s.notes.length > 0 && (
                    <ul className="divide-y divide-border rounded-lg border border-border text-[13px]">
                      {s.notes.map((n) => (
                        <li key={n.code} className="flex items-start gap-3 px-3 py-2">
                          <Badge tone={levelTone[n.level]} className="mt-0.5 shrink-0">{t(`admin.xui_level_${n.level}`)}</Badge>
                          <div className="min-w-0 flex-1 text-text-2">
                            {noteText(n)}
                            {n.names && n.names.length > 0 && (
                              <details className="mt-1">
                                <summary className="cursor-pointer text-muted">{t('admin.xui_names', { n: n.count.toLocaleString() })}</summary>
                                <p className="mt-1 break-words font-mono text-xs">
                                  {n.names.join(', ')}{n.count > n.names.length && ` ${t('admin.xui_names_more', { n: (n.count - n.names.length).toLocaleString() })}`}
                                </p>
                              </details>
                            )}
                          </div>
                          {n.count > 0 && <span className="shrink-0 tabular-nums text-muted">{n.count.toLocaleString()}</span>}
                        </li>
                      ))}
                    </ul>
                  )}
                </CardBody>
              </Card>
            ))}
          </div>
          {uploaded && <CatalogImport key={uploaded.id} backup={uploaded} analysis={a} onImported={() => setImported(true)} />}
          {a.other.length > 0 && (
            <Card>
              <CardHeader title={t('admin.xui_other')} />
              <CardBody>
                <p className="mb-3 max-w-3xl text-[13px] text-muted">{t('admin.xui_other_sub')}</p>
                <ul className="flex flex-wrap gap-2">
                  {a.other.map((o) => (
                    <li key={o.name}><Badge><span className="font-mono">{o.name}</span><span className="tabular-nums text-muted">{o.rows.toLocaleString()}</span></Badge></li>
                  ))}
                </ul>
              </CardBody>
            </Card>
          )}
        </>
      )}
      <XuiRuns />
    </div>
  );
}
