import { useEffect, useState } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { ChevronRight, CornerLeftUp, FlaskConical, Folder, FolderSearch, ListChecks, MoreHorizontal, Pencil, Plus, Power, ScanSearch, Trash2, UserCog } from 'lucide-react';
import { api } from '../../lib/api';
import { useAuth } from '../../lib/auth';
import { useI18n } from '../../lib/i18n';
import { LANGUAGES } from '../../lib/languages';
import { fmtRelative, dateTime } from '../../lib/format';
import {
  Alert, Badge, Button, Card, CardHeader, DataTable, EmptyState, Field, FormModal, Input, KeyValueList, Menu, Modal, MultiSelect, Segmented,
  Select, actionsColumn, useConfirmAction, useToast, useToastError, type Column,
} from '../../components/ui';

// The Watch Folders of the stream servers (panel/internal/streamlink,
// watch.go): directories a server scans for new movies and series. The panel
// keeps the folders and tells the server; the server checks each path itself
// and only reads it. Folders of a server's own config file are listed and
// scanned as before; the panel does not change them.

type Kind = 'movie' | 'series';
interface ScanFile { name: string; reason?: string; title?: string }
interface ScanResult {
  ref?: string; at: string; ms: number; found: number; new: number; known: number; skipped?: Record<string, number>;
  files: ScanFile[]; more?: boolean; error?: string; detail?: string; emptied?: boolean;
}
interface WatchFolder {
  id: number; server_id: number; server_name: string; path: string; kind: Kind; library_id: number | null; category_id: number | null; /** all of them, the main one first */ category_ids: number[];
  bouquet_ids: number[]; language: string; enabled: boolean; updated_at: string; config: boolean; agent: number;
  state: 'watching' | 'off' | 'refused' | 'waiting' | 'offline' | 'no_library' | 'old_agent'; refused?: string; scanning: boolean;
  last: ScanResult | null; dry: ScanResult | null;
}
interface WatchServer { id: number; name: string; state: 'ok' | 'offline' | 'no_library' | 'old_agent'; roots: string[]; every: number }
interface Named { id: number; name: string; kind?: Kind }
interface WatchList { folders: WatchFolder[]; servers: WatchServer[]; libraries: Named[]; categories: Named[]; bouquets: Named[] }

const KEY = ['watch-folders'];
const rowKey = (f: WatchFolder) => `${f.server_id}:${f.config ? f.path : f.id}`;
type T = (k: string, a?: Record<string, string | number>) => string;

/** Why a server refuses a folder or could not scan it (uplink.VODWatchErr*). */
const ERRORS = ['path', 'outside', 'system', 'overlap', 'missing', 'denied', 'not_dir', 'library', 'unreadable', 'stopped'];
const errText = (code: string, t: T) => ERRORS.includes(code) ? t(`admin.wf_err_${code}`) : code;
/** Why a scan left a file out (uplink.VODWatchSkip*). */
const SKIPS = ['writing', 'unreadable', 'unknown', 'deleted', 'duplicate', 'failed', 'link', 'later'];
const skipText = (code: string, t: T) => SKIPS.includes(code) ? t(`admin.wf_skip_${code}`) : code;
const skippedCount = (r: ScanResult) => Object.values(r.skipped ?? {}).reduce((a, b) => a + b, 0);

function StateBadge({ f }: { f: WatchFolder }) {
  const { t } = useI18n();
  switch (f.state) {
    case 'watching': return f.last?.error ? <Badge tone="danger">{t('admin.wf_state_error')}</Badge> : <Badge tone="success" dot>{t('admin.wf_state_watching')}</Badge>;
    case 'off': return <Badge tone="neutral">{t('admin.wf_state_off')}</Badge>;
    case 'refused': return <Badge tone="danger">{t('admin.wf_state_refused')}</Badge>;
    case 'old_agent': return <Badge tone="warning">{t('admin.wf_update_server')}</Badge>;
    case 'waiting': return <Badge tone="info" dot>{t('admin.wf_state_waiting')}</Badge>;
    default: return <Badge tone="neutral">{t(`admin.wf_state_${f.state}`)}</Badge>;
  }
}

/** The directories of a server below its allowed roots: names only, picked instead of typed. */
function DirPicker({ server, roots, onPick }: { server: number; roots: string[]; onPick: (path: string) => void }) {
  const { t } = useI18n();
  const [at, setAt] = useState('');
  useEffect(() => setAt(''), [server]);
  const q = useQuery({ queryKey: ['watch-dirs', server, at], retry: false, staleTime: 10_000,
    queryFn: () => api<{ dirs: string[]; more: boolean; error: string }>('GET', `/api/admin/vod/watch-folders/dirs?server_id=${server}&path=${encodeURIComponent(at)}`) });
  const go = (p: string) => { setAt(p); if (p) onPick(p); };
  const up = () => go(roots.includes(at) ? '' : at.slice(0, at.lastIndexOf('/')));
  const dirs = q.data?.dirs ?? [];
  return (
    <div className="rounded-md border border-border" role="group" aria-label={t('admin.wf_pick')}>
      <div className="flex items-center gap-2 border-b border-border px-3 py-2 text-xs text-muted">
        <Folder className="size-3.5 shrink-0" />
        <span className="min-w-0 flex-1 truncate">{at || t('admin.wf_pick_roots')}</span>
        {at && <Button type="button" size="sm" variant="ghost" icon={<CornerLeftUp />} onClick={up}>{t('admin.wf_pick_up')}</Button>}
      </div>
      <ul className="max-h-44 overflow-y-auto py-1 text-sm">
        {q.isLoading && <li className="px-3 py-1.5 text-muted">{t('ui.loading')}</li>}
        {q.error && <li className="px-3 py-1.5 text-danger">{(q.error as Error).message}</li>}
        {q.data?.error && <li className="px-3 py-1.5 text-danger">{errText(q.data.error, t)}</li>}
        {q.data && !q.data.error && dirs.length === 0 && <li className="px-3 py-1.5 text-muted">{t(at ? 'admin.wf_pick_empty' : 'admin.wf_no_roots')}</li>}
        {dirs.map((d) => <li key={d}>
          <button type="button" className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-text hover:bg-surface-2 focus-visible:bg-surface-2 focus-visible:outline-none"
            onClick={() => go(at ? `${at}/${d}` : d)}>
            <span className="min-w-0 flex-1 truncate">{d}</span><ChevronRight className="size-3.5 shrink-0 text-muted" />
          </button></li>)}
        {q.data?.more && <li className="px-3 py-1.5 text-xs text-muted">{t('admin.wf_pick_more')}</li>}
      </ul>
    </div>
  );
}

/** Add a folder, change what a folder gives its titles, or take a folder of a server's config over (takeOver). */
function FolderModal({ data, folder, takeOver, onClose }: { data: WatchList; folder?: WatchFolder; takeOver?: WatchFolder; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const fixed = folder ?? takeOver; // server, path and kind stay as they are
  const usable = data.servers.filter((s) => s.state === 'ok');
  const [server, setServer] = useState(String(fixed?.server_id ?? usable[0]?.id ?? ''));
  const [path, setPath] = useState(fixed?.path ?? '');
  const [kind, setKind] = useState<Kind>(fixed?.kind ?? 'movie');
  const libs = data.libraries.filter((l) => l.kind === kind);
  const [library, setLibrary] = useState(String(folder?.library_id ?? ''));
  const [categories, setCategories] = useState<number[]>(folder?.category_ids ?? []); // the main one first
  const [bouquets, setBouquets] = useState<number[]>(folder?.bouquet_ids ?? []);
  const [language, setLanguage] = useState(folder?.language ?? '');
  const lib = libs.some((l) => String(l.id) === library) ? library : String(libs[0]?.id ?? '');
  const cats = data.categories.filter((c) => c.kind === kind);
  const chosen = categories.filter((id) => cats.some((c) => c.id === id));
  const cat = chosen.length > 0;
  const srv = data.servers.find((s) => String(s.id) === server);
  const submit = async () => {
    const defaults = { library_id: Number(lib), category_id: chosen[0] ?? null, category_ids: chosen, bouquet_ids: cat ? bouquets : [], language };
    if (folder) {
      // updated_at: the folder as this dialog shows it; the panel refuses the change when it is another one by now
      try { await api('PUT', `/api/admin/vod/watch-folders/${folder.id}`, { ...defaults, updated_at: folder.updated_at }); }
      finally { await qc.invalidateQueries({ queryKey: KEY }); }
      return;
    }
    await api('POST', '/api/admin/vod/watch-folders', { server_id: Number(server), path: path.trim(), kind, ...defaults });
    await qc.invalidateQueries({ queryKey: KEY });
  };
  return (
    <FormModal onClose={onClose} onSubmit={submit} submitDisabled={!lib || !server || !path.trim()}
      title={folder ? folder.path : t(takeOver ? 'admin.wf_take_over' : 'admin.wf_add')}
      description={t(folder ? 'admin.wf_edit_desc' : takeOver ? 'admin.wf_take_over_desc' : 'admin.wf_add_desc')}
      submitLabel={folder ? undefined : t(takeOver ? 'admin.wf_take_over_submit' : 'admin.wf_add')}>
      {fixed ? <KeyValueList items={[
        { label: t('admin.wf_server'), value: fixed.server_name },
        { label: t('admin.wf_path'), value: fixed.path, mono: true },
        { label: t('admin.wf_kind'), value: t(fixed.kind === 'series' ? 'admin.kind_series' : 'admin.kind_movie') },
      ]} /> : <>
        <Field label={t('admin.wf_server')} hint={t('admin.wf_server_hint')}>
          {(id) => <Select id={id} value={server} onChange={(e) => { setServer(e.target.value); setPath(''); }}>
            {usable.map((s) => <option key={s.id} value={s.id}>{s.name}</option>)}
            {data.servers.filter((s) => s.state === 'old_agent').map((s) => <option key={s.id} value={s.id} disabled>{s.name} · {t('admin.wf_update_server')}</option>)}
          </Select>}
        </Field>
        <Field label={t('admin.wf_path')} hint={t('admin.wf_path_hint')}>
          {(id) => <Input id={id} value={path} placeholder="/srv/media/movies" onChange={(e) => setPath(e.target.value)} />}
        </Field>
        {srv && <DirPicker server={srv.id} roots={srv.roots} onPick={setPath} />}
        <Field label={t('admin.wf_kind')}>
          {() => <Segmented<Kind> value={kind} onChange={setKind} options={[
            { value: 'movie', label: t('admin.kind_movie') }, { value: 'series', label: t('admin.kind_series') }]} />}
        </Field>
      </>}
      <Field label={t('admin.evod_library')} hint={t(libs.length ? 'admin.wf_library_hint' : 'admin.wf_no_library')}>
        {(id) => <Select id={id} value={lib} onChange={(e) => setLibrary(e.target.value)}>
          {libs.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
        </Select>}
      </Field>
      <Field label={t('admin.wf_category')} hint={t('admin.wf_category_hint')}>
        {() => <MultiSelect primary options={cats.map((c) => ({ id: c.id, label: c.name }))} value={chosen} onChange={setCategories}
          placeholder={t('admin.wf_category_none')} emptyLabel={t('admin.no_results')} removeLabel={t('admin.remove')}
          primaryLabel={t('admin.primary_category')} makePrimaryLabel={t('admin.make_primary')} />}
      </Field>
      <Field label={t('admin.nav_bouquets')} hint={t(cat ? 'admin.wf_bouquets_hint' : 'admin.wf_bouquets_need')}>
        {() => <MultiSelect options={data.bouquets.map((b) => ({ id: b.id, label: b.name }))} value={cat ? bouquets : []} onChange={setBouquets} disabled={!cat} />}
      </Field>
      <Field label={t('admin.cat_language')} hint={t('admin.wf_language_hint')}>
        {(id) => <Select id={id} value={language} onChange={(e) => setLanguage(e.target.value)}>
          <option value="">{t('admin.cat_lang_library')}</option>
          {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
        </Select>}
      </Field>
    </FormModal>
  );
}

/** The last scan of a folder, or a dry run (wait: the scan asked for, shown once the server reports it). */
function ResultModal({ folder, dry, wait, onClose }: { folder: WatchFolder; dry: boolean; wait?: string; onClose: () => void }) {
  const { t, lang } = useI18n();
  const shown = dry ? folder.dry : folder.last;
  const r = wait && shown?.ref !== wait ? null : shown;
  const skipped = r ? Object.entries(r.skipped ?? {}).sort((a, b) => b[1] - a[1]) : [];
  return (
    <Modal open onClose={onClose} width={640} title={`${t(dry ? 'admin.wf_dry_title' : 'admin.wf_last_title')}: ${folder.path}`}
      description={t(dry ? 'admin.wf_dry_desc' : 'admin.wf_last_desc')} footer={<Button variant="primary" onClick={onClose}>{t('admin.done')}</Button>}>
      {!r && <p className="text-sm text-muted" role="status">{t(wait ? 'admin.wf_scanning' : 'admin.wf_no_result')}</p>}
      {r?.error && <Alert tone="danger" title={errText(r.error, t)}><span title={r.detail}>{t('admin.wf_nothing_removed')}</span></Alert>}
      {r?.emptied && <Alert tone="warning" title={t('admin.wf_emptied')}>{t('admin.wf_nothing_removed')}</Alert>}
      {r && <KeyValueList items={[
        { label: t('admin.wf_when'), value: <span title={dateTime(r.at)}>{fmtRelative(r.at, lang)}</span> },
        { label: t('admin.wf_took'), value: t('admin.wf_seconds', { n: (r.ms / 1000).toFixed(1) }) },
        { label: t('admin.wf_found'), value: <span className="tabular-nums">{r.found}</span> },
        { label: t(dry ? 'admin.wf_would' : 'admin.wf_new'), value: <span className="tabular-nums">{r.new}</span> },
        { label: t('admin.wf_known'), value: <span className="tabular-nums">{r.known}</span> },
        ...skipped.map(([code, n]) => ({ label: skipText(code, t), value: <span className="tabular-nums">{n}</span> })),
      ]} />}
      {r && r.files.length > 0 && <div className="max-h-72 overflow-y-auto rounded-md border border-border" tabIndex={0} role="region" aria-label={t('admin.wf_files')}>
        <table className="w-full table-fixed text-sm">
          <thead className="sticky top-0 bg-surface-2 text-left text-xs text-muted">
            <tr><th className="px-3 py-2 font-medium">{t('admin.wf_file')}</th><th className="px-3 py-2 font-medium">{t(dry ? 'admin.wf_becomes' : 'admin.wf_result')}</th></tr>
          </thead>
          <tbody>
            {r.files.map((f) => <tr key={f.name + (f.reason ?? '')} className="border-t border-border align-top">
              <td className="break-words px-3 py-2 text-text">{f.name}</td>
              <td className="break-words px-3 py-2">{f.reason ? <span className="text-muted">{skipText(f.reason, t)}</span>
                : f.title ? <span className="font-medium text-text">{f.title}</span> : <span className="text-warning">{t('admin.wf_no_title')}</span>}</td>
            </tr>)}
          </tbody>
        </table>
      </div>}
      {r?.more && <p className="text-xs text-muted">{t('admin.wf_files_more')}</p>}
    </Modal>
  );
}

/** The "Watch Folders" card of the Libraries page. */
export function WatchFoldersCard() {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const confirmAction = useConfirmAction();
  const [fast, setFast] = useState(false); // a scan was asked for: its result comes within seconds
  const q = useQuery({ queryKey: KEY, queryFn: () => api<WatchList>('GET', '/api/admin/vod/watch-folders'), refetchInterval: fast ? 1_000 : 10_000, retry: false });
  const [adding, setAdding] = useState(false);
  const [editing, setEditing] = useState<WatchFolder | null>(null);
  const [taking, setTaking] = useState<WatchFolder | null>(null);
  const [result, setResult] = useState<{ key: string; dry: boolean; wait?: string } | null>(null);
  const data = q.data;
  const reload = () => qc.invalidateQueries({ queryKey: KEY });
  const scanning = !!data?.folders.some((f) => f.scanning);
  const shown = result && data?.folders.find((f) => rowKey(f) === result.key);
  const waiting = !!result?.wait && !!shown && (result.dry ? shown.dry : shown.last)?.ref !== result.wait;
  useEffect(() => { if (fast && !scanning && !waiting) { const id = setTimeout(() => setFast(false), 3_000); return () => clearTimeout(id); } }, [fast, scanning, waiting]);

  const scan = async (f: WatchFolder, dry: boolean) => {
    try {
      const out = await api<{ ref: string }>('POST', '/api/admin/vod/watch-folders/scan', { server_id: f.server_id, folder: f.agent, dry });
      setFast(true);
      if (dry) setResult({ key: rowKey(f), dry: true, wait: out.ref });
      else toast(t('admin.wf_scan_started'));
      await reload();
    } catch (e) { toastError(e); }
  };
  const toggle = async (f: WatchFolder) => {
    try { await api('PUT', `/api/admin/vod/watch-folders/${f.id}`, { enabled: !f.enabled, updated_at: f.updated_at }); await reload(); }
    catch (e) { toastError(e); void reload(); }
  };
  const libName = (id: number | null) => data?.libraries.find((l) => l.id === id)?.name;
  const cols: Column<WatchFolder>[] = [
    { key: 'folder', header: t('admin.wf_folder'), cell: (f) => <div className="min-w-0">
      <p className="truncate font-medium text-text" title={f.path}>{f.path}</p>
      <p className="truncate text-xs text-muted">{f.server_name} · {t(f.kind === 'series' ? 'admin.evod_kind_series' : 'admin.evod_kind_movie')}
        {f.config ? ` · ${t('admin.wf_from_config')}` : libName(f.library_id) ? ` · ${libName(f.library_id)}` : ''}</p></div> },
    { key: 'state', header: t('admin.es_state'), cell: (f) => <div className="min-w-0 space-y-0.5">
      <StateBadge f={f} />
      {f.state === 'refused' && f.refused && <p className="max-w-72 text-xs whitespace-normal text-danger">{errText(f.refused, t)}</p>}
      {f.state === 'watching' && f.last?.error && <p className="max-w-72 text-xs whitespace-normal text-danger">{errText(f.last.error, t)}</p>}
      {f.state === 'watching' && f.last?.emptied && <p className="max-w-72 text-xs whitespace-normal text-warning">{t('admin.wf_emptied')}</p>}
      {!f.config && !f.library_id && <p className="max-w-72 text-xs whitespace-normal text-warning">{t('admin.wf_library_gone')}</p>}
    </div> },
    { key: 'last', header: t('admin.wf_last'), cell: (f) => f.scanning ? <span className="text-muted">{t('admin.wf_scanning')}</span> : f.last ? <div className="min-w-0">
      <p className="truncate text-text" title={dateTime(f.last.at)}>{fmtRelative(f.last.at, lang)}</p>
      <p className="truncate text-xs text-muted tabular-nums">{t('admin.wf_counts', { found: f.last.found, new: f.last.new, skipped: skippedCount(f.last) })}</p>
    </div> : '–' },
    actionsColumn<WatchFolder>(t('admin.wf_actions'), (f) => {
      const live = f.agent !== 0 && f.state === 'watching';
      const items = [
        ...(canWrite && live ? [{ label: t('admin.wf_scan_now'), icon: <ScanSearch />, onSelect: () => void scan(f, false) },
          { label: t('admin.wf_dry_run'), icon: <FlaskConical />, onSelect: () => void scan(f, true) }] : []),
        ...(f.last ? [{ label: t('admin.wf_last_result'), icon: <ListChecks />, onSelect: () => setResult({ key: rowKey(f), dry: false }) }] : []),
        ...(canWrite && f.config ? [{ label: t('admin.wf_take_over_dots'), icon: <UserCog />, onSelect: () => setTaking(f) }] : []),
        ...(canWrite && !f.config ? [{ label: t('admin.wf_edit_dots'), icon: <Pencil />, onSelect: () => setEditing(f) },
          { label: t(f.enabled ? 'admin.wf_switch_off' : 'admin.wf_switch_on'), icon: <Power />, onSelect: () => void toggle(f) },
          { label: t('admin.wf_remove_dots'), icon: <Trash2 />, danger: true, onSelect: () => void confirmAction({
            title: t('admin.wf_remove_title', { path: f.path }), description: t('admin.wf_remove_desc'), danger: true, confirmLabel: t('admin.wf_remove'),
            action: async () => { await api('DELETE', `/api/admin/vod/watch-folders/${f.id}`); await reload(); } }) }] : []),
      ];
      return items.length ? <Menu label={t('admin.wf_actions')} items={items}
        trigger={(p) => <Button size="icon-sm" variant="ghost" icon={<MoreHorizontal />} aria-label={t('admin.wf_actions')} {...p} />} /> : null;
    }),
  ];
  const old = data?.servers.filter((s) => s.state === 'old_agent') ?? [];
  const usable = data?.servers.filter((s) => s.state === 'ok') ?? [];
  return (
    <Card>
      <CardHeader icon={<FolderSearch />} title={t('admin.wf_card')} description={t('admin.wf_card_desc')}
        actions={canWrite && data ? <Button icon={<Plus />} disabled={usable.length === 0 || data.libraries.length === 0} onClick={() => setAdding(true)}>{t('admin.wf_add')}</Button> : undefined} />
      {(old.length > 0 || q.error) && <div className="space-y-3 px-4 py-3 sm:px-5">
        {old.length > 0 && <Alert tone="warning" title={t('admin.wf_update_server')}>{t('admin.wf_update_server_desc', { servers: old.map((s) => s.name).join(', ') })}</Alert>}
        {q.error && <Alert tone="danger">{(q.error as Error).message}</Alert>}
      </div>}
      <DataTable rows={data?.folders} loading={q.isLoading} columns={cols} rowKey={rowKey}
        empty={<EmptyState icon={<FolderSearch />} title={t('admin.wf_empty')} description={t('admin.wf_empty_desc')} />} />
      {adding && data && <FolderModal data={data} onClose={() => setAdding(false)} />}
      {editing && data && <FolderModal data={data} folder={editing} onClose={() => setEditing(null)} />}
      {taking && data && <FolderModal data={data} takeOver={taking} onClose={() => setTaking(null)} />}
      {result && shown && <ResultModal folder={shown} dry={result.dry} wait={result.wait} onClose={() => setResult(null)} />}
    </Card>
  );
}
