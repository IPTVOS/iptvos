import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ArrowRightLeft, CircleStop, Clapperboard, Import, MoreHorizontal, Replace, RotateCcw, Settings2, Trash2, Upload } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import type { FileFault } from '../lib/types';
import { faultText } from '../lib/fileFault';
import { fmtBytes, fmtRelative, dateTime } from '../lib/format';
import {
  Alert, Badge, Button, Card, CardHeader, DataTable, EmptyState, Field, FormModal, Input, Menu, Meter, Select,
  actionsColumn, cn, useConfirmAction, useToastError, type Column,
} from '../components/ui';

// Movies and series on the 2.0 stream servers (panel/internal/streamlink,
// vod.go): a file is imported on a server with a VOD library (its home),
// gets a mirror, and becomes a title of a remote library once it is ready.
// A ready file can move to a new home (vod_move.go): by the admin, or by
// itself once its home has been away for the days in the settings.

interface VODFile {
  id: number; kind: 'movie' | 'series'; library_id: number | null; source: 'url' | 'path' | 'upload' | 'watch'; source_ref: string; name: string;
  home: number | null; home_name: string; mirrors: number[]; state: 'queued' | 'importing' | 'ready' | 'failed' | 'duplicate' | 'deleting';
  stage: string; error: string; size: number; title: string; item_id: number | null; created_at: string; ready_at: string | null;
  fault: '' | FileFault; fault_detail?: string;
  move_to: number | null; move_name?: string; home_away?: string;
}
interface VODLibrary { id: number; name: string; kind: 'movie' | 'series' }
interface VODServer {
  id: number; name: string; library: boolean; cache: boolean; capacity: number; free: number;
  state: 'ok' | 'low_space' | 'catchup_first' | 'library_gone' | 'no_library' | 'no_ffmpeg' | 'error'; error?: string; pins_too_big?: number; moves: boolean;
}
interface VODList { files: VODFile[]; libraries: VODLibrary[]; servers: VODServer[]; max_bytes: number; move_days: number }

/** Import errors the panel words itself: the code before the first ":" (vod.go, uplink.VODErr*). */
const ERR_CODES = ['no_library', 'upload_cut', 'too_big', 'no_space', 'library_gone'];
function useErrText() {
  const { t } = useI18n();
  return (e: string) => {
    const code = e.split(':')[0];
    return ERR_CODES.includes(code) ? t(`admin.evod_err_${code}`) : e;
  };
}

/** The stage of an import whose server's library disk is away (vodStageGone). */
const GONE = "waiting for the library's disk";

const KEY = ['engine-vod'];

function StateBadge({ f }: { f: VODFile }) {
  const { t } = useI18n();
  switch (f.state) {
    case 'ready': return f.fault ? <Badge tone="danger">{t('admin.t_state_faulty')}</Badge> : f.move_to ? <Badge tone="info" dot>{t('admin.evod_state_moving')}</Badge> : <Badge tone="success" dot>{t('admin.evod_state_ready')}</Badge>;
    case 'importing': return <Badge tone="info" dot>{t('admin.evod_state_importing')}</Badge>;
    case 'failed': return <Badge tone="danger">{t('admin.evod_state_failed')}</Badge>;
    case 'duplicate': return <Badge tone="neutral">{t('admin.evod_state_duplicate')}</Badge>;
    case 'deleting': return <Badge tone="neutral">{t('admin.evod_state_deleting')}</Badge>;
    default: return <Badge tone="warning">{t('admin.evod_state_queued')}</Badge>;
  }
}

/** Sends a file as the request body with progress (fetch has no upload progress). */
function uploadFile(path: string, file: File, onProgress: (sent: number) => void): Promise<void> {
  return new Promise((resolve, reject) => {
    const xhr = new XMLHttpRequest();
    xhr.open('POST', path);
    xhr.withCredentials = true;
    xhr.setRequestHeader('X-Requested-With', 'iptvos');
    xhr.upload.onprogress = (e) => onProgress(e.loaded);
    xhr.onload = () => {
      if (xhr.status >= 200 && xhr.status < 300) { resolve(); return; }
      let msg = '';
      try { msg = JSON.parse(xhr.responseText)?.error?.message ?? ''; } catch { /* not JSON */ }
      reject(new Error(msg || xhr.statusText || `HTTP ${xhr.status}`));
    };
    xhr.onerror = () => reject(new Error('network error'));
    xhr.send(file);
  });
}

/** Import a file as a new title, or in the place of a faulty one (replace: that file). */
function ImportModal({ data, replace, onClose, onDone }: { data: VODList; replace?: { id: number; name: string }; onClose: () => void; onDone?: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [library, setLibrary] = useState(String(data.libraries[0]?.id ?? ''));
  const [server, setServer] = useState('0');
  const [source, setSource] = useState<'url' | 'path' | 'upload'>('url');
  const [value, setValue] = useState('');
  const [file, setFile] = useState<File | null>(null);
  const [sent, setSent] = useState<number | null>(null);
  const homes = data.servers.filter((s) => s.library);
  const tooBig = source === 'upload' && !!file && data.max_bytes > 0 && file.size > data.max_bytes;
  const submit = async () => {
    const body = { library_id: Number(library), server_id: Number(server), replace: replace?.id ?? 0 };
    if (source === 'upload' && file) {
      setSent(0);
      try {
        const q = new URLSearchParams({ library_id: library, server_id: server, name: file.name, replace: String(replace?.id ?? 0) });
        await uploadFile(`/api/admin/engine/vod/upload?${q}`, file, setSent);
      } finally { setSent(null); }
    } else {
      await api('POST', '/api/admin/engine/vod', source === 'url' ? { ...body, url: value.trim() } : { ...body, path: value.trim() });
    }
    await qc.invalidateQueries({ queryKey: KEY });
    onDone?.();
    onClose();
  };
  const ready = (!!library || !!replace) && (source === 'upload' ? !!file && !tooBig : !!value.trim());
  return (
    <FormModal onClose={onClose} onSubmit={submit} title={replace ? `${t('admin.vf_replace')}: ${replace.name}` : t('admin.evod_import')}
      description={t(replace ? 'admin.vf_replace_desc' : 'admin.evod_import_desc')} submitLabel={t(replace ? 'admin.vf_replace_submit' : 'admin.evod_import_submit')} submitDisabled={!ready || sent !== null} success={t('admin.evod_import_done')}>
      {!replace && <Field label={t('admin.evod_library')} hint={t('admin.evod_library_hint')}>
        {(id) => <Select id={id} value={library} onChange={(e) => setLibrary(e.target.value)}>
          {data.libraries.map((l) => <option key={l.id} value={l.id}>{l.name} · {t(l.kind === 'series' ? 'admin.evod_kind_series' : 'admin.evod_kind_movie')}</option>)}
        </Select>}
      </Field>}
      <Field label={t('admin.evod_server')} hint={t('admin.evod_server_hint')}>
        {(id) => <Select id={id} value={server} onChange={(e) => setServer(e.target.value)}>
          <option value="0">{t('admin.evod_server_auto')}</option>
          {homes.map((s) => <option key={s.id} value={s.id}>{s.name} · {t('admin.evod_free', { free: fmtBytes(s.free) })}</option>)}
        </Select>}
      </Field>
      <Field label={t('admin.evod_source')}>
        {(id) => <Select id={id} value={source} onChange={(e) => { setSource(e.target.value as typeof source); setValue(''); setFile(null); }}>
          <option value="url">{t('admin.evod_source_url')}</option>
          <option value="path">{t('admin.evod_source_path')}</option>
          <option value="upload">{t('admin.evod_source_upload')}</option>
        </Select>}
      </Field>
      {source === 'url' && <Field label={t('admin.evod_url')} hint={t('admin.evod_url_hint')}>
        {(id) => <Input id={id} value={value} placeholder="https://files.example.com/Film (2020).mkv" onChange={(e) => setValue(e.target.value)} />}
      </Field>}
      {source === 'path' && <Field label={t('admin.evod_path')} hint={t('admin.evod_path_hint')}>
        {(id) => <Input id={id} value={value} placeholder="/srv/vod/in/movies/Film (2020).mkv" onChange={(e) => setValue(e.target.value)} />}
      </Field>}
      {source === 'upload' && <div className="space-y-2">
        <label className={cn('flex h-9 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] hover:bg-surface-2 focus-within:ring-2 focus-within:ring-[var(--primary)]', sent !== null && 'pointer-events-none opacity-60')}>
          <Upload className="size-4 shrink-0 text-muted" />
          <span className={cn('truncate', file ? 'text-text' : 'text-muted')}>{file ? `${file.name} · ${fmtBytes(file.size)}` : t('admin.evod_pick')}</span>
          <input type="file" accept="video/*,.mkv,.ts,.m2ts" className="sr-only" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
        </label>
        <p className="text-xs text-muted">{t('admin.evod_upload_hint')} {t('admin.evod_upload_limit', { limit: fmtBytes(data.max_bytes) })}</p>
        {tooBig && <p className="text-xs text-danger">{t('admin.evod_file_too_big', { limit: fmtBytes(data.max_bytes) })}</p>}
        {sent !== null && file && <Meter tone="progress" value={sent} max={Math.max(file.size, 1)}
          label={t('admin.evod_uploading', { sent: fmtBytes(sent), total: fmtBytes(file.size) })} />}
      </div>}
    </FormModal>
  );
}

/** A new file for a title whose file is faulty: imported first, then the old one is deleted (streamlink/vodfault.go). */
export function ReplaceFileModal({ file, onClose, onDone }: { file: { id: number; name: string }; onClose: () => void; onDone?: () => void }) {
  const toastError = useToastError();
  const q = useQuery({ queryKey: KEY, queryFn: () => api<VODList>('GET', '/api/admin/engine/vod'), retry: false });
  useEffect(() => { if (q.error) { toastError(q.error); onClose(); } }, [q.error]); // eslint-disable-line react-hooks/exhaustive-deps
  return q.data ? <ImportModal data={q.data} replace={file} onClose={onClose} onDone={onDone} /> : null;
}

function SettingsModal({ maxBytes, moveDays, onClose }: { maxBytes: number; moveDays: number; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [gb, setGB] = useState(String(Math.round(maxBytes / 2 ** 30) || 100));
  const [days, setDays] = useState(String(moveDays));
  const n = Number(gb), d = Number(days);
  const valid = Number.isInteger(n) && n >= 1 && n <= 10000 && days.trim() !== '' && Number.isInteger(d) && d >= 0 && d <= 365;
  return (
    <FormModal onClose={onClose} title={t('admin.evod_settings')} description={t('admin.evod_settings_desc')} submitDisabled={!valid}
      success={t('admin.evod_settings_done')} onSubmit={async () => {
        await api('PUT', '/api/admin/engine/vod/settings', { max_gb: n, move_days: d });
        await qc.invalidateQueries({ queryKey: KEY });
        onClose();
      }}>
      <Field label={t('admin.evod_max')} hint={t('admin.evod_max_hint')}>
        {(id) => <Input id={id} type="number" min={1} max={10000} step={1} inputMode="numeric" value={gb} onChange={(e) => setGB(e.target.value)} />}
      </Field>
      <Field label={t('admin.evod_move_days')} hint={t('admin.evod_move_days_hint')}>
        {(id) => <Input id={id} type="number" min={0} max={365} step={1} inputMode="numeric" value={days} onChange={(e) => setDays(e.target.value)} />}
      </Field>
    </FormModal>
  );
}

/** A new home for a ready file: a server picked here, or by the panel. */
function MoveModal({ file, data, onClose }: { file: VODFile; data: VODList; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const [server, setServer] = useState('0');
  const targets = data.servers.filter((s) => s.moves && s.id !== file.home);
  return (
    <FormModal onClose={onClose} title={t('admin.evod_move_title', { name: file.title || file.name })} description={t('admin.evod_move_desc')}
      submitLabel={t('admin.evod_move_submit')} success={t('admin.evod_move_done')} onSubmit={async () => {
        await api('POST', `/api/admin/engine/vod/${file.id}/move`, { server_id: Number(server) });
        await qc.invalidateQueries({ queryKey: KEY });
        onClose();
      }}>
      <Field label={t('admin.evod_move_server')} hint={t('admin.evod_move_server_hint')}>
        {(id) => <Select id={id} value={server} onChange={(e) => setServer(e.target.value)}>
          <option value="0">{t('admin.evod_server_auto')}</option>
          {targets.map((s) => <option key={s.id} value={s.id}>{s.name} · {t('admin.evod_free', { free: fmtBytes(s.free) })}</option>)}
        </Select>}
      </Field>
    </FormModal>
  );
}

/** A move's step in words (the panel's stage, vod_move.go). */
function moveStep(stage: string, t: (k: string) => string): string {
  if (stage.startsWith('copy failed')) return t('admin.evod_move_step_failed');
  if (stage.startsWith('copying')) return t('admin.evod_move_step_copying');
  if (stage.startsWith('importing')) return t('admin.evod_move_step_importing');
  if (stage === GONE) return t('admin.evod_waits_disk');
  if (stage === 'waiting for the server') return t('admin.evod_move_step_waiting_server');
  return t('admin.evod_move_step_waiting_copy');
}

/** What a ready file that does not move says about its home (vod_move.go stages). */
function homeNote(f: VODFile, t: (k: string) => string): string {
  if (f.stage.startsWith('not moved')) return t('admin.evod_move_same_file');
  if (f.stage.startsWith('move failed')) return t('admin.evod_move_given_up');
  if (f.stage.startsWith('home lost') || f.stage === 'no server can take it') return t('admin.evod_home_lost');
  return '';
}

/** A server's VOD part in plain words when something is wrong with it (detail: the agent's own words, on hover). */
function serverProblems(s: VODServer, t: (k: string, a?: Record<string, string | number>) => string): { text: string; detail?: string }[] {
  const out: { text: string; detail?: string }[] = [];
  switch (s.state) {
    case 'no_library': out.push({ text: t('admin.evod_srv_no_library', { server: s.name }) }); break;
    case 'low_space': out.push({ text: t('admin.evod_srv_low_space', { server: s.name, free: fmtBytes(s.free) }) }); break;
    case 'catchup_first': out.push({ text: t('admin.evod_srv_catchup_first', { server: s.name }) }); break;
    case 'library_gone': out.push({ text: t('admin.evod_srv_library_gone', { server: s.name }) }); break;
    case 'no_ffmpeg': out.push({ text: t('admin.evod_srv_no_ffmpeg', { server: s.name }) }); break;
    case 'error': out.push({ text: t('admin.evod_srv_error', { server: s.name }), detail: s.error }); break;
  }
  if (s.pins_too_big) out.push({ text: t('admin.evod_srv_pins', { server: s.name, count: s.pins_too_big }) });
  return out;
}

/** The "Movies and series" card of the Stream servers page. */
export function EngineVODCard() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const confirmAction = useConfirmAction();
  const toastError = useToastError();
  const q = useQuery({ queryKey: KEY, queryFn: () => api<VODList>('GET', '/api/admin/engine/vod'), refetchInterval: 5_000, retry: false });
  const [importing, setImporting] = useState(false);
  const [settings, setSettings] = useState(false);
  const [replacing, setReplacing] = useState<{ id: number; name: string } | null>(null);
  const [moving, setMoving] = useState<VODFile | null>(null);
  const errText = useErrText();
  const reload = () => qc.invalidateQueries({ queryKey: KEY });
  const data = q.data;
  const homes = data?.servers.filter((s) => s.library) ?? [];
  const caches = data?.servers.filter((s) => s.cache) ?? [];
  const problems = (data?.servers ?? []).flatMap((s) => serverProblems(s, t));
  const noHome = !!data && (homes.length === 0 || data.libraries.length === 0);
  const name = (id: number) => data?.servers.find((s) => s.id === id)?.name ?? `#${id}`;

  const movable = (f: VODFile) => (data?.servers ?? []).some((s) => s.moves && s.id !== f.home);
  const stopMove = async (f: VODFile) => {
    try { await api('DELETE', `/api/admin/engine/vod/${f.id}/move`); await reload(); }
    catch (e) { toastError(e); }
  };
  const retry = async (f: VODFile) => {
    try { await api('POST', `/api/admin/engine/vod/${f.id}/retry`); await reload(); }
    catch (e) { toastError(e); }
  };
  const cols: Column<VODFile>[] = [
    { key: 'title', header: t('admin.evod_title'), cell: (f) => <div className="min-w-0">
      <p className="truncate font-medium text-text">{f.title || f.name}</p>
      <p className="truncate text-xs text-muted">{f.title ? f.name + ' · ' : ''}{t(`admin.evod_from_${f.source}`)}</p></div> },
    { key: 'state', header: t('admin.es_state'), cell: (f) => <div className="min-w-0 space-y-0.5">
      <StateBadge f={f} />
      {f.state !== 'ready' && (f.error || f.stage) && <p className={cn('max-w-72 truncate text-xs', f.error ? 'text-danger' : 'text-muted')}
        title={f.error ? (errText(f.error) === f.error ? f.error : `${errText(f.error)} (${f.error})`) : f.stage}>
        {f.error ? errText(f.error) : f.stage === GONE ? t('admin.evod_waits_disk') : t('admin.evod_stage', { stage: f.stage })}</p>}
      {f.state === 'ready' && f.fault && <p className="max-w-72 text-xs whitespace-normal text-danger" title={f.fault_detail}>{faultText(f.fault, f.fault_detail, t)}</p>}
      {f.state === 'ready' && !f.item_id && <p className="text-xs text-muted">{f.library_id ? f.error : t('admin.evod_no_library')}</p>}
      {f.state === 'ready' && f.move_to && <p className="max-w-72 truncate text-xs text-muted" title={f.stage}>
        {t('admin.evod_move_to', { server: f.move_name || name(f.move_to), step: moveStep(f.stage, t) })}</p>}
      {f.state === 'ready' && !f.move_to && homeNote(f, t) && <p className="max-w-72 text-xs text-warning">{homeNote(f, t)}</p>}
    </div> },
    { key: 'server', header: t('admin.evod_home'), hideBelow: 'md', cell: (f) => f.home ? <div className="min-w-0">
      <p className="truncate text-text">{f.home_name || name(f.home)}</p>
      {f.home_away && <p className="truncate text-xs text-warning" title={dateTime(f.home_away)}>
        {t('admin.evod_home_away', { time: fmtRelative(f.home_away, lang) })}</p>}
      {f.mirrors.length > 0 && <p className="truncate text-xs text-muted">{t('admin.evod_mirrors', { names: f.mirrors.map(name).join(', ') })}</p>}
    </div> : '–' },
    { key: 'size', header: t('admin.evod_size'), align: 'right', hideBelow: 'lg', cell: (f) => <span className="tabular-nums">{f.size ? fmtBytes(f.size) : '–'}</span> },
    { key: 'added', header: t('admin.evod_added'), hideBelow: 'lg', cell: (f) => <span title={dateTime(f.created_at)}>{fmtRelative(f.created_at, lang)}</span> },
    actionsColumn<VODFile>(t('admin.evod_actions'), (f) => canWrite && f.state !== 'deleting' ? (
      <Menu label={t('admin.evod_actions')} trigger={(p) => <Button size="icon-sm" variant="ghost" icon={<MoreHorizontal />} aria-label={t('admin.evod_actions')} {...p} />} items={[
        ...(f.state === 'failed' ? [{ label: t('admin.evod_retry'), icon: <RotateCcw />, onSelect: () => void retry(f) }] : []),
        ...(f.state === 'ready' && f.item_id ? [{ label: t('admin.vf_replace'), icon: <Replace />, onSelect: () => setReplacing({ id: f.id, name: f.title || f.name }) }] : []),
        ...(f.state === 'ready' && !f.move_to && movable(f) ? [{ label: t('admin.evod_move_dots'), icon: <ArrowRightLeft />, onSelect: () => setMoving(f) }] : []),
        ...(f.state === 'ready' && f.move_to ? [{ label: t('admin.evod_move_stop'), icon: <CircleStop />, onSelect: () => void stopMove(f) }] : []),
        { label: t('admin.evod_delete_dots'), icon: <Trash2 />, danger: true, onSelect: () => void confirmAction({
          title: t('admin.evod_delete_title', { name: f.title || f.name }), description: t('admin.evod_delete_desc'), danger: true,
          action: async () => { await api('DELETE', `/api/admin/engine/vod/${f.id}`); await reload(); } }) },
      ]} />) : null),
  ];
  return (
    <Card>
      <CardHeader icon={<Clapperboard />} title={t('admin.evod_card')} description={t('admin.evod_card_desc')}
        actions={canWrite && data ? <div className="flex gap-2">
          <Button variant="secondary" icon={<Settings2 />} onClick={() => setSettings(true)}>{t('admin.evod_settings')}</Button>
          <Button icon={<Import />} disabled={homes.length === 0 || data.libraries.length === 0}
            onClick={() => setImporting(true)}>{t('admin.evod_import')}</Button>
        </div> : undefined} />
      {(noHome || data?.servers.length || problems.length > 0 || q.error) && <div className="space-y-3 px-4 py-3 sm:px-5">
        {data && noHome && <Alert tone="info">{homes.length === 0 ? t('admin.evod_no_home') : t('admin.evod_no_libraries')}</Alert>}
        {data && homes.length > 0 && <p className="text-xs text-muted">
          {t('admin.evod_servers', { homes: homes.map((s) => `${s.name} (${t('admin.evod_free', { free: fmtBytes(s.free) })})`).join(', '),
            caches: caches.length ? caches.map((s) => s.name).join(', ') : '–' })}</p>}
        {problems.length > 0 && <Alert tone="warning">
          <ul className="space-y-1">{problems.map((p) => <li key={p.text} title={p.detail}>{p.text}</li>)}</ul>
        </Alert>}
        {q.error && data && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      </div>}
      <DataTable rows={data?.files} loading={q.isLoading} columns={cols} rowKey={(f) => f.id}
        empty={<EmptyState icon={<Clapperboard />} title={t('admin.evod_empty')} description={t('admin.evod_empty_desc')} />} />
      {importing && data && <ImportModal data={data} onClose={() => setImporting(false)} />}
      {replacing && <ReplaceFileModal file={replacing} onClose={() => setReplacing(null)} />}
      {settings && data && <SettingsModal maxBytes={data.max_bytes} moveDays={data.move_days} onClose={() => setSettings(false)} />}
      {moving && data && <MoveModal file={moving} data={data} onClose={() => setMoving(null)} />}
    </Card>
  );
}
