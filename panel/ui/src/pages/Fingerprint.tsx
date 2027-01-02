import { useMemo, useRef, useState } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { CircleStop, EyeOff, FileSearch, Fingerprint, Link2, Tv, Upload, Users } from 'lucide-react';
import { api } from '../lib/api';
import { fitsProxy } from '../lib/upload';
import { useI18n } from '../lib/i18n';
import { contains } from '../lib/listState';
import { useConnections, useStreams } from '../lib/queries';
import { flag } from '../lib/countries';
import { dateTime, fmtBytes } from '../lib/format';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, Field, Input, Modal, SearchInput, Segmented, Select, Skeleton, Switch, useToast, cn } from '../components/ui';

interface Viewer { line_id: number; username: string; connections: number; ips: string[]; countries: string[]; marked: boolean }
interface Run { server: number; state: 'running' | 'refused' | 'failed'; viewers: number; error?: string }
interface Overlay {
  line_id: number; stream_id: number; username: string; text: string; size: string; position: string; opacity: number;
  period: number; visible: number; until: string; by?: string; watching: boolean; runs: Run[];
}
interface ChannelState {
  servers: Record<string, string>;
  stream: { id: number; name: string; slug: string }; mark: boolean; viewers: Viewer[]; overlays: Overlay[];
  in_force: number; max: number; old_servers: number;
}

const positions = ['moving', 'top-left', 'top-right', 'bottom-left', 'bottom-right', 'center'] as const;
const durations = [15, 30, 60, 120, 240, 1440];

/** The state of one visible fingerprint as the stream servers report it. */
function OverlayState({ o, servers }: { o: Overlay; servers: Record<string, string> }) {
  const { t } = useI18n();
  const name = (id: number) => servers[String(id)] || `#${id}`;
  const run = o.runs.find((r) => r.state === 'running');
  if (run) return <Badge tone="success" dot pulse>{t('admin.fp_state_running', { server: name(run.server), n: run.viewers })}</Badge>;
  const failed = o.runs.find((r) => r.state === 'failed');
  if (failed) return <span title={failed.error}><Badge tone="danger">{t('admin.fp_state_failed', { server: name(failed.server) })}</Badge></span>;
  if (o.runs.some((r) => r.state === 'refused')) return <Badge tone="warning">{t('admin.fp_state_refused')}</Badge>;
  return <Badge>{o.watching ? t('admin.fp_state_starting') : t('admin.fp_state_waiting')}</Badge>;
}

/**
 * Fingerprint of one channel on the 2.0 stream servers: the invisible mark
 * (every viewer's stream carries its line, the picture is untouched) and the
 * visible text for a suspicious line (one encode on its server while it
 * watches this channel). The lines to mark come from the viewers now, or the
 * caller passes them (a fingerprint started from a suspected line).
 */
export function FingerprintModal({ stream, lines, onClose }: { stream: { id: number; name: string }; lines?: number[]; onClose: () => void }) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const state = useQuery({
    queryKey: ['fingerprint', stream.id],
    queryFn: () => api<ChannelState>('GET', `/api/admin/streams/${stream.id}/fingerprint`),
    refetchInterval: 5000,
  });
  const [picked, setPicked] = useState<Set<number>>(new Set(lines ?? []));
  const [q, setQ] = useState('');
  const [mode, setMode] = useState<'username' | 'id' | 'custom'>('username');
  const [text, setText] = useState('');
  const [size, setSize] = useState('medium');
  const [position, setPosition] = useState<string>('moving');
  const [opacity, setOpacity] = useState(80);
  const [visible, setVisible] = useState(5);
  const [minutes, setMinutes] = useState(30);
  const s = state.data;
  const viewers = useMemo(() => {
    const v = s?.viewers ?? [];
    // a line the caller passed that does not watch now can be marked too: it starts when it watches
    const extra = (lines ?? []).filter((id) => !v.some((x) => x.line_id === id)).map((id) => ({ line_id: id, username: `#${id}`, connections: 0, ips: [], countries: [], marked: false }));
    return [...v, ...extra];
  }, [s, lines]);
  const shown = useMemo(() => viewers.filter((v) => contains(`${v.username} ${v.ips.join(' ')}`, q)), [viewers, q]);
  const chosen = viewers.filter((v) => picked.has(v.line_id));
  const toggle = (id: number) => { const n = new Set(picked); if (n.has(id)) n.delete(id); else n.add(id); setPicked(n); };
  const refresh = () => { qc.invalidateQueries({ queryKey: ['fingerprint', stream.id] }); qc.invalidateQueries({ queryKey: ['connections'] }); };
  const onError = (e: Error) => toast(e.message, 'error');
  const mark = useMutation({
    mutationFn: (on: boolean) => api('PUT', `/api/admin/streams/${stream.id}/fingerprint/mark`, { on }),
    onSuccess: (_, on) => { refresh(); toast(t(on ? 'admin.fp_mark_on_done' : 'admin.fp_mark_off_done')); },
    onError,
  });
  const start = useMutation({
    mutationFn: () => api<{ marked: string[] }>('POST', `/api/admin/streams/${stream.id}/fingerprint`, {
      lines: chosen.map((v) => v.line_id), mode, text, size, position, opacity, visible, minutes,
    }),
    onSuccess: (r) => { refresh(); setPicked(new Set()); toast(t('admin.fp_visible_started', { n: r.marked.length })); },
  });
  const stop = useMutation({
    mutationFn: (line?: number) => api('DELETE', `/api/admin/streams/${stream.id}/fingerprint${line ? `?line=${line}` : ''}`),
    onSuccess: () => { refresh(); toast(t('admin.fp_stopped')); },
    onError,
  });
  const free = s ? Math.max(0, s.max - s.in_force) : 0;
  const one = chosen.length === 1 ? chosen[0] : null;
  const preview = mode === 'custom' ? text : mode === 'id' ? `#${one?.line_id ?? 1234}` : one?.username ?? t('admin.fp_each_username');
  return (
    <Modal open onClose={onClose} onSubmit={() => start.mutate()} width={680} title={t('admin.fp_channel_title', { name: stream.name })} description={t('admin.fp_channel_sub2')}
      footer={<>
        {(s?.overlays.length ?? 0) > 0 && <Button variant="danger-ghost" icon={<CircleStop />} loading={stop.isPending} onClick={() => stop.mutate(undefined)} className="mr-auto">{t('admin.fp_stop_all')}</Button>}
        <Button onClick={onClose}>{t('admin.close')}</Button>
        <Button type="submit" variant="primary" icon={<Fingerprint />} loading={start.isPending}
          disabled={chosen.length === 0 || chosen.length > free || (mode === 'custom' && !text.trim())}>{t('admin.fp_show_text_n', { n: chosen.length })}</Button>
      </>}>
      {start.error && <Alert tone="danger">{(start.error as Error).message}</Alert>}
      {state.isError && <Alert tone="danger">{(state.error as Error).message}</Alert>}
      {!s ? <Skeleton className="h-40" /> : <>
        <section className="space-y-2 rounded-lg border border-border p-3">
          <Switch checked={s.mark} disabled={mark.isPending} onChange={(on) => mark.mutate(on)}
            label={<span className="inline-flex items-center gap-2"><EyeOff className="size-4 text-muted" aria-hidden />{t('admin.fp_mark_label')}</span>}
            description={t('admin.fp_mark_desc')} />
          {s.old_servers > 0 && <Alert tone="warning">{t('admin.fp_old_servers', { n: s.old_servers })}</Alert>}
        </section>

        <section className="space-y-3">
          <h3 className="text-sm font-semibold text-text">{t('admin.fp_visible_title')}</h3>
          <p className="text-[13px] text-muted">{t('admin.fp_visible_desc')}</p>
          {s.overlays.length > 0 && (
            <div className="divide-y divide-border rounded-lg border border-border">
              {s.overlays.map((o) => (
                <div key={o.line_id} className="flex flex-col gap-2 px-3 py-2 text-[13px] sm:flex-row sm:items-center sm:gap-3">
                  <span className="flex min-w-0 flex-1 items-start gap-2">
                    <Fingerprint className="mt-0.5 size-4 shrink-0 text-primary" aria-hidden />
                    <span className="min-w-0">
                      <span className="font-medium text-text">{o.username || `#${o.line_id}`}</span>
                      <span className="block text-xs text-muted">“{o.text}” · {t('admin.fp_until', { at: dateTime(o.until) })}</span>
                    </span>
                  </span>
                  <span className="flex flex-wrap items-center gap-2">
                    <OverlayState o={o} servers={s.servers ?? {}} />
                    <Button size="sm" variant="ghost" icon={<CircleStop />} onClick={() => stop.mutate(o.line_id)}>{t('admin.fp_stop')}</Button>
                  </span>
                </div>
              ))}
            </div>
          )}
          {viewers.length === 0 ? (
            <EmptyState icon={<Tv />} title={t('admin.fp_no_viewers')} description={t('admin.fp_no_viewers_desc2')} />
          ) : (
            <div className="space-y-2 rounded-lg border border-border p-3">
              <div className="flex flex-wrap items-center gap-3">
                <Users className="size-4 text-muted" aria-hidden />
                <div className="min-w-0 flex-1">
                  <div className="text-[13px] font-medium text-text tabular-nums">{t(viewers.length === 1 ? 'admin.fp_all_viewers_one' : 'admin.fp_all_viewers', { n: viewers.length })}</div>
                  <p className={cn('text-xs', chosen.length > free ? 'text-warning' : 'text-muted')}>{t('admin.fp_cost2', { n: chosen.length, used: s.in_force, max: s.max })}</p>
                </div>
                {viewers.length > 8 && <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} />}
              </div>
              <div className="max-h-56 divide-y divide-border overflow-y-auto rounded-lg border border-border">
                {shown.map((v) => (
                  <label key={v.line_id} className={cn('flex cursor-pointer items-center gap-3 px-3 py-2 text-[13px] hover:bg-surface-2', picked.has(v.line_id) && 'bg-primary-soft/40')}>
                    <input type="checkbox" className="size-4 accent-[var(--primary)]" checked={picked.has(v.line_id)} onChange={() => toggle(v.line_id)} />
                    <span className="min-w-0 flex-1">
                      <span className="font-medium text-text">{v.username}</span>
                      <span className="ml-2 text-xs text-muted">{v.countries.map(flag).join(' ')} {v.ips.slice(0, 2).join(', ')}{v.ips.length > 2 ? ` +${v.ips.length - 2}` : ''}</span>
                    </span>
                    {v.connections > 1 && <Badge>{t('admin.fp_conns', { n: v.connections })}</Badge>}
                    {v.marked && <Badge tone="warning"><Fingerprint className="size-3" />{t('admin.fp_badge')}</Badge>}
                  </label>
                ))}
              </div>
            </div>
          )}
          <Field label={t('admin.fp_text')}>
            {() => <Segmented value={mode} onChange={setMode} options={[
              { value: 'username', label: t('admin.fp_mode_username') }, { value: 'id', label: t('admin.fp_mode_id') }, { value: 'custom', label: t('admin.fp_mode_custom') },
            ]} />}
          </Field>
          {mode === 'custom' && <Field label={t('admin.fp_custom')} required hint={t('admin.fp_custom_hint')}>{(id) => <Input id={id} value={text} maxLength={60} onChange={(e) => setText(e.target.value)} />}</Field>}
          <div className="grid grid-cols-2 gap-4 sm:grid-cols-3">
            <Field label={t('admin.fp_size')}>
              {(id) => <Select id={id} value={size} onChange={(e) => setSize(e.target.value)}>
                {['small', 'medium', 'large'].map((x) => <option key={x} value={x}>{t(`admin.fp_size_${x}`)}</option>)}
              </Select>}
            </Field>
            <Field label={t('admin.fp_position')}>
              {(id) => <Select id={id} value={position} onChange={(e) => setPosition(e.target.value)}>
                {positions.map((x) => <option key={x} value={x}>{t(`admin.fp_pos_${x.replace('-', '_')}`)}</option>)}
              </Select>}
            </Field>
            <Field label={t('admin.fp_opacity')}>
              {(id) => <Select id={id} value={opacity} onChange={(e) => setOpacity(Number(e.target.value))}>
                {[40, 60, 80, 100].map((n) => <option key={n} value={n}>{n} %</option>)}
              </Select>}
            </Field>
            <Field label={t('admin.fp_visible')}>
              {(id) => <Select id={id} value={visible} onChange={(e) => setVisible(Number(e.target.value))}>
                {[3, 4, 5, 6, 7].map((n) => <option key={n} value={n}>{t('admin.fp_every_12', { n })}</option>)}
              </Select>}
            </Field>
            <Field label={t('admin.fp_duration')}>
              {(id) => <Select id={id} value={minutes} onChange={(e) => setMinutes(Number(e.target.value))}>
                {durations.map((n) => <option key={n} value={n}>{n < 60 ? t('admin.n_minutes', { n }) : t('admin.n_hours', { n: n / 60 })}</option>)}
              </Select>}
            </Field>
          </div>
          <div className="relative h-28 overflow-hidden rounded-md border border-border bg-gradient-to-br from-slate-700 to-slate-900" aria-hidden>
            <span className={cn('absolute inline-block rounded bg-black/60 px-2 py-1 font-bold text-white',
              size === 'small' ? 'text-xs' : size === 'large' ? 'text-lg' : 'text-sm',
              position === 'top-right' ? 'top-3 right-3' : position === 'bottom-left' ? 'bottom-3 left-3' : position === 'bottom-right' ? 'right-3 bottom-3'
                : position === 'center' ? 'top-1/2 left-1/2 -translate-x-1/2 -translate-y-1/2' : 'top-3 left-3')}
              style={{ opacity: opacity / 100 }}>{preview || '…'}</span>
          </div>
          <p className="text-[13px] text-muted">{t('admin.fp_how2')}</p>
        </section>
      </>}
    </Modal>
  );
}

/**
 * Fingerprint from a line: first pick which of the channels it watches now
 * (a visible text is always for one channel), then the channel's fingerprint.
 */
export function LineFingerprint({ lineId, username, onClose }: { lineId: number; username: string; onClose: () => void }) {
  const { t } = useI18n();
  const conns = useConnections();
  const streams = useStreams();
  const [stream, setStream] = useState<{ id: number; name: string } | null>(null);
  const watching = useMemo(() => {
    const bySlug = new Map((streams.data ?? []).map((s) => [s.stream_slug, s]));
    const m = new Map<number, { id: number; name: string; n: number }>();
    for (const c of conns.data ?? []) {
      const s = c.user_id === lineId ? bySlug.get(c.stream) : undefined;
      if (s) m.set(s.id, { id: s.id, name: s.name, n: (m.get(s.id)?.n ?? 0) + 1 });
    }
    return [...m.values()].sort((a, b) => a.name.localeCompare(b.name));
  }, [conns.data, streams.data, lineId]);
  if (stream) return <FingerprintModal stream={stream} lines={[lineId]} onClose={onClose} />;
  return (
    <Modal open onClose={onClose} width={520} title={t('admin.fp_title', { name: username })} description={t('admin.fp_pick_channel')}
      footer={<Button onClick={onClose}>{t('admin.cancel')}</Button>}>
      {!conns.data || !streams.data ? <Skeleton className="h-32" /> : watching.length === 0 ? (
        <EmptyState icon={<Tv />} title={t('admin.fp_line_idle')} description={t('admin.fp_line_idle_desc')} />
      ) : (
        <div className="max-h-80 divide-y divide-border overflow-y-auto rounded-lg border border-border">
          {watching.map((s) => (
            <button key={s.id} type="button" onClick={() => setStream(s)} className="flex w-full items-center gap-3 px-3 py-2.5 text-left text-[13px] hover:bg-surface-2">
              <Tv className="size-4 text-muted" />
              <span className="flex-1 font-medium text-text">{s.name}</span>
              {s.n > 1 && <Badge>{t('admin.fp_conns', { n: s.n })}</Badge>}
              <Fingerprint className="size-4 text-primary" />
            </button>
          ))}
        </div>
      )}
    </Modal>
  );
}

interface Found { line_id: number; username: string; stream_id: number; stream_name: string; server: number; server_name?: string; count: number; first: string; last: string }
interface Detected { source: string; bytes: number; mpegts: boolean; found: Found[]; invalid: number }

/** Sends a recording to the detector (multipart: the file is not read into memory first). */
async function uploadRecording(file: File, lang: string): Promise<Detected> {
  await fitsProxy(file.size);
  const fd = new FormData();
  fd.append('file', file, file.name);
  return fetch(`/api/admin/fingerprint/detect?lang=${encodeURIComponent(lang)}`, {
    method: 'POST', credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos' }, body: fd,
  }).then(async (res) => {
    const data = await res.json().catch(() => null);
    if (!res.ok) throw new Error(data?.error?.message || res.statusText || `HTTP ${res.status}`);
    return data as Detected;
  });
}

/**
 * The detector: a short recording of a suspected restream (or its address)
 * is read for the invisible marks; the line, the channel and the server that
 * sent it are named. Only marks signed by this panel count.
 */
export function FingerprintDetect() {
  const { t, lang } = useI18n();
  const [mode, setMode] = useState<'file' | 'url'>('file');
  const [file, setFile] = useState<File | null>(null);
  const fileInput = useRef<HTMLInputElement>(null);
  const [url, setUrl] = useState('');
  const detect = useMutation({
    mutationFn: () => (mode === 'file' && file ? uploadRecording(file, lang) : api<Detected>('POST', '/api/admin/fingerprint/detect', { url: url.trim() })),
  });
  const r = detect.data;
  return (
    <Card className="h-full">
      <CardHeader icon={<FileSearch />} title={t('admin.fp_detect_title')} description={t('admin.fp_detect_desc')} />
      <CardBody className="space-y-4">
        <form className="space-y-3" onSubmit={(e) => { e.preventDefault(); detect.mutate(); }}>
          <Segmented value={mode} onChange={setMode} options={[{ value: 'file', label: t('admin.fp_detect_file') }, { value: 'url', label: t('admin.fp_detect_url') }]} />
          {mode === 'file' ? (
            <Field label={t('admin.fp_detect_file_label')} hint={t('admin.fp_detect_file_hint')}>
              {(id) => (
                <div className="flex min-w-0 items-center gap-3">
                  <input id={id} ref={fileInput} type="file" className="sr-only" accept=".ts,.m2ts,.mp4,.mkv,.flv,.mov,video/*" onChange={(e) => setFile(e.target.files?.[0] ?? null)} />
                  <Button type="button" icon={<Upload />} onClick={() => fileInput.current?.click()}>{t('admin.fp_detect_choose')}</Button>
                  <span className="min-w-0 truncate text-[13px] text-text-2">{file ? `${file.name} · ${fmtBytes(file.size)}` : t('admin.fp_detect_no_file')}</span>
                </div>
              )}
            </Field>
          ) : (
            <Field label={t('admin.fp_detect_url_label')} hint={t('admin.fp_detect_url_hint')}>
              {(id) => <Input id={id} type="url" leading={<Link2 className="size-4" />} placeholder="https://" value={url} onChange={(e) => setUrl(e.target.value)} />}
            </Field>
          )}
          <Button type="submit" variant="primary" icon={<FileSearch />} loading={detect.isPending} disabled={mode === 'file' ? !file : !/^https?:\/\/./.test(url.trim())}>{t('admin.fp_detect_run')}</Button>
        </form>
        {detect.error && <Alert tone="danger">{(detect.error as Error).message}</Alert>}
        {r && (r.found.length === 0 ? (
          <Alert tone="info" title={t('admin.fp_detect_none')}>{t('admin.fp_detect_none_desc', { size: fmtBytes(r.bytes) })}</Alert>
        ) : (
          <div className="space-y-2">
            <Alert tone="danger" title={t('admin.fp_detect_found', { n: r.found.length })}>{t('admin.fp_detect_found_desc', { size: fmtBytes(r.bytes) })}</Alert>
            <div className="divide-y divide-border rounded-lg border border-border">
              {r.found.map((f) => (
                <div key={`${f.line_id}-${f.stream_id}-${f.server}`} className="flex flex-wrap items-center gap-3 px-3 py-2.5 text-[13px]">
                  <Fingerprint className="size-4 text-danger" aria-hidden />
                  <span className="min-w-0 flex-1">
                    {f.username
                      ? <Link to={`/lines/${f.line_id}/edit`} className="font-medium text-text hover:underline">{f.username}</Link>
                      : <span className="font-medium text-text">{t('admin.fp_detect_line_gone', { id: f.line_id })}</span>}
                    <span className="ml-2 text-xs text-muted">{f.stream_name || `#${f.stream_id}`} · {t('admin.fp_detect_server', { id: f.server_name || `#${f.server}` })}</span>
                    <span className="block text-xs text-muted">{t('admin.fp_detect_when', { first: dateTime(f.first), last: dateTime(f.last), n: f.count })}</span>
                  </span>
                  <Badge tone="success">{t('admin.fp_detect_signed')}</Badge>
                </div>
              ))}
            </div>
          </div>
        ))}
        {r && r.invalid > 0 && <Alert tone="warning">{t('admin.fp_detect_invalid', { n: r.invalid })}</Alert>}
      </CardBody>
    </Card>
  );
}
