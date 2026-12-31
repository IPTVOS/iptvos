import { useMemo, useRef, useState } from 'react';
import { Link } from 'react-router';
import { useQuery } from '@tanstack/react-query';
import { Activity, Database, Download, HardDrive, History, MemoryStick, RotateCcw, Search, Server, Upload } from 'lucide-react';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { fmtBytes, fmtRelative, fixed } from '../lib/format';
import type { SettingsValues } from '../lib/types';
import { SETTINGS_INDEX } from './settingsIndex';
import { Alert, Badge, Button, Card, CardBody, CardHeader, EmptyState, Skeleton, cn, useToast } from '../components/ui';

type Vals = Record<string, unknown>;

/** Settings a "reset all" and an import leave alone: the panel's identity and its access codes. */
const KEEP = new Set(['admin_path', 'reseller_path', 'server_name', 'server_logo', 'update_channel', 'timezone', 'default_lang']);
/** Settings an export leaves out: they only make sense on this panel. */
const NO_EXPORT = new Set(['admin_path', 'reseller_path', 'server_logo', 'update_channel']);

const same = (a: unknown, b: unknown) => JSON.stringify(a ?? null) === JSON.stringify(b ?? null);

/** The settings this page shows (a field in a card, or a log's retention): Changed and Export / Import
 *  leave out what other pages manage (Servers, Requests, Tickets …) and what the panel sets itself (panel_url). */
const SHOWN = new Set(SETTINGS_INDEX.flatMap((e) => (e.k ? [e.k] : [])));
export const pageKeys = (keys: string[]) => keys.filter((k) => SHOWN.has(k) || k.startsWith('retain_'));

/** The label of a settings key: from the search index, else the key made readable. */
export function useKeyLabel() {
  const { t } = useI18n();
  const byKey = useMemo(() => {
    const m = new Map<string, { l: string; s: string }>();
    for (const e of SETTINGS_INDEX) if (e.k && !m.has(e.k)) m.set(e.k, { l: e.l, s: e.s });
    return m;
  }, []);
  return (k: string) => {
    const hit = byKey.get(k);
    if (hit) return { label: t(hit.l), section: hit.s };
    if (k.startsWith('retain_')) return { label: `${t(`admin.log_${k.slice(7, -5)}`)} (${t('admin.logs_keep')})`, section: 'data' };
    return { label: k.replace(/_/g, ' '), section: '' };
  };
}

function show(v: unknown, t: (k: string) => string): string {
  if (typeof v === 'boolean') return v ? t('admin.on') : t('admin.off');
  if (Array.isArray(v)) return v.length ? `${v.length} × ${String(v.slice(0, 3).join(', '))}${v.length > 3 ? ' …' : ''}` : '–';
  if (v === '' || v === null || v === undefined) return '–';
  const s = String(v);
  return s.length > 60 ? `${s.slice(0, 60)}…` : s;
}

// ---- search ---------------------------------------------------------------------------

/** Finds a setting by its name (any section) and jumps to it. */
export function SettingsSearch({ sections, sectionLabel, onPick }: { sections: string[]; sectionLabel: (s: string) => string; onPick: (section: string, label: string) => void }) {
  const { t } = useI18n();
  const [q, setQ] = useState('');
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const hits = useMemo(() => {
    const n = q.trim().toLowerCase();
    if (n.length < 2) return [];
    const seen = new Set<string>();
    const out: { s: string; l: string; label: string }[] = [];
    for (const s of sections) { // a section by its name: open it
      const label = sectionLabel(s);
      if (label.toLowerCase().includes(n)) { out.push({ s, l: '', label }); seen.add(s + label); }
    }
    for (const e of SETTINGS_INDEX) {
      if (!sections.includes(e.s)) continue; // a section this account does not see (Logos without channel rights)
      const label = t(e.l);
      const hay = `${label} ${e.k ?? ''} ${sectionLabel(e.s)}`.toLowerCase();
      if (!hay.includes(n) || seen.has(e.s + label)) continue;
      seen.add(e.s + label);
      out.push({ s: e.s, l: e.l, label });
      if (out.length >= 12) break;
    }
    return out;
  }, [q, t, sectionLabel, sections]);
  const pick = (h: { s: string; l: string; label: string }) => { onPick(h.s, h.l ? h.label : ''); setQ(''); setOpen(false); };
  return (
    <div ref={box} className="relative w-full sm:w-80" onBlur={(e) => { if (!box.current?.contains(e.relatedTarget as Node)) setOpen(false); }}>
      <Search className="pointer-events-none absolute top-1/2 left-3 size-4 -translate-y-1/2 text-muted" />
      <input type="search" value={q} placeholder={t('admin.set_search')} aria-label={t('admin.set_search')}
        onChange={(e) => { setQ(e.target.value); setOpen(true); }} onFocus={() => setOpen(true)}
        onKeyDown={(e) => { if (e.key === 'Enter') { e.preventDefault(); if (hits[0]) pick(hits[0]); } if (e.key === 'Escape') setOpen(false); }}
        className="h-9 w-full rounded-md border border-border bg-surface pr-3 pl-9 text-sm text-text outline-none placeholder:text-muted focus:border-primary focus:ring-2 focus:ring-primary/20" />
      {open && q.trim().length >= 2 && (
        <div className="absolute right-0 left-0 z-30 mt-1 max-h-96 overflow-y-auto rounded-md border border-border bg-surface py-1 shadow-lg">
          {hits.length === 0 && <div className="px-3 py-2 text-[13px] text-muted">{t('admin.set_search_none')}</div>}
          {hits.map((h) => (
            <button key={h.s + h.l} type="button" onMouseDown={(e) => e.preventDefault() /* keeps the focus: Safari does not focus a clicked button, the list would close first */} onClick={() => pick(h)} className="flex w-full items-center gap-2 px-3 py-1.5 text-left text-[13px] hover:bg-surface-2">
              <span className="min-w-0 flex-1 truncate text-text">{h.label}</span>
              <span className="shrink-0 text-xs text-muted">{h.l ? sectionLabel(h.s) : t('admin.set_search_section')}</span>
            </button>
          ))}
        </div>
      )}
    </div>
  );
}

/** After a jump: scrolls to the element showing label and marks it for a moment. */
export function flashLabel(label: string) {
  const root = document.querySelector('[data-settings-body]');
  if (!root) return;
  const walker = document.createTreeWalker(root, NodeFilter.SHOW_TEXT);
  for (let n = walker.nextNode(); n; n = walker.nextNode()) {
    if (n.textContent?.trim() !== label) continue;
    const el = (n.parentElement?.closest('label, [role=switch], .space-y-1\\.5') ?? n.parentElement) as HTMLElement | null;
    if (!el) return;
    el.scrollIntoView({ block: 'center', behavior: 'smooth' });
    el.classList.add('ring-2', 'ring-primary', 'ring-offset-2', 'rounded-md');
    setTimeout(() => el.classList.remove('ring-2', 'ring-primary', 'ring-offset-2', 'rounded-md'), 2200);
    return;
  }
}

// ---- changed --------------------------------------------------------------------------

/** Every setting that differs from a fresh panel, with its default; reset one or all (then Save). */
export function ChangedSettings({ v, defaults, keys, setValues, ro, go, sectionLabel }: {
  v: SettingsValues; defaults: SettingsValues; keys: string[]; setValues: (patch: Vals) => void; ro: boolean;
  go: (section: string) => void; sectionLabel: (s: string) => string;
}) {
  const { t } = useI18n();
  const keyLabel = useKeyLabel();
  const cur = v as unknown as Vals;
  const def = defaults as unknown as Vals;
  const changed = pageKeys(keys).filter((k) => k in def && !same(cur[k], def[k]));
  const resettable = changed.filter((k) => !KEEP.has(k));
  return (
    <Card>
      <CardHeader icon={<History />} title={t('admin.set_changed_title')} description={t('admin.set_changed_sub')}
        actions={!ro && resettable.length > 0 && (
          <Button size="sm" icon={<RotateCcw />} onClick={() => setValues(Object.fromEntries(resettable.map((k) => [k, def[k]])))}>{t('admin.set_reset_all', { n: resettable.length })}</Button>
        )} />
      {changed.length === 0 ? <EmptyState icon={<History />} title={t('admin.set_changed_none')} /> : (
        <ul className="divide-y divide-border">
          {changed.map((k) => {
            const { label, section } = keyLabel(k);
            return (
              <li key={k} className="flex flex-wrap items-center gap-x-4 gap-y-1 px-5 py-2.5">
                <div className="min-w-0 flex-1">
                  <div className="text-sm font-medium text-text">{label}</div>
                  <div className="text-xs text-muted">
                    {section && <button type="button" onClick={() => go(section)} className="text-primary hover:underline">{sectionLabel(section)}</button>}
                    <span className="ml-2 font-mono">{k}</span>
                  </div>
                </div>
                <div className="text-[13px]"><span className="text-text">{show(cur[k], t)}</span> <span className="text-muted">· {t('admin.set_default_is', { v: show(def[k], t) })}</span></div>
                {!ro && !KEEP.has(k) && <Button size="sm" variant="ghost" icon={<RotateCcw />} onClick={() => setValues({ [k]: def[k] })}>{t('admin.set_reset')}</Button>}
              </li>
            );
          })}
        </ul>
      )}
      <CardBody className="border-t border-border text-xs text-muted">{t('admin.set_changed_hint')}</CardBody>
    </Card>
  );
}

// ---- export / import ------------------------------------------------------------------

/** Settings to a file, and a file's settings back into the form (applied with Save). */
export function SettingsTransfer({ v, keys, version, setValues, ro }: { v: SettingsValues; keys: string[]; version?: string; setValues: (patch: Vals) => void; ro: boolean }) {
  const { t } = useI18n();
  const toast = useToast();
  const keyLabel = useKeyLabel();
  const cur = v as unknown as Vals;
  const [incoming, setIncoming] = useState<{ name: string; diff: string[]; values: Vals } | null>(null);
  const [skip, setSkip] = useState<Set<string>>(new Set());
  const exportFile = () => {
    const values = Object.fromEntries(pageKeys(keys).filter((k) => !NO_EXPORT.has(k) && k in cur).map((k) => [k, cur[k]]));
    const blob = new Blob([JSON.stringify({ iptvos_settings: 1, version, exported_at: new Date().toISOString(), values }, null, 2)], { type: 'application/json' });
    const a = document.createElement('a');
    a.href = URL.createObjectURL(blob);
    a.download = `iptvos-settings-${new Date().toISOString().slice(0, 10)}.json`;
    document.body.appendChild(a); // some browsers start the download only from an anchor in the page, after the click
    a.click();
    a.remove();
    setTimeout(() => URL.revokeObjectURL(a.href), 10_000);
  };
  const read = async (f: File) => {
    try {
      const doc = JSON.parse(await f.text()) as { iptvos_settings?: number; values?: Vals };
      if (doc.iptvos_settings !== 1 || !doc.values || typeof doc.values !== 'object' || Array.isArray(doc.values)) throw new Error(t('admin.set_import_bad'));
      const mine = pageKeys(keys);
      // a value of another type than here (a text where a number belongs …) is left out
      const diff = Object.keys(doc.values).filter((k) => mine.includes(k) && !NO_EXPORT.has(k) && k in cur
        && (cur[k] == null || (typeof doc.values![k] === typeof cur[k] && Array.isArray(doc.values![k]) === Array.isArray(cur[k]))) && !same(cur[k], doc.values![k]));
      setIncoming({ name: f.name, diff, values: doc.values });
      setSkip(new Set(diff.filter((k) => KEEP.has(k))));
    } catch (e) { toast((e as Error).message, 'error'); }
  };
  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<Download />} title={t('admin.set_export_title')} description={t('admin.set_export_sub')}
          actions={<Button size="sm" icon={<Download />} onClick={exportFile}>{t('admin.set_export')}</Button>} />
      </Card>
      <Card>
        <CardHeader icon={<Upload />} title={t('admin.set_import_title')} description={t('admin.set_import_sub')}
          actions={!ro && (
            <label className="inline-flex h-8 cursor-pointer items-center gap-1.5 rounded-md border border-border bg-surface px-3 text-[13px] font-medium text-text hover:bg-surface-2">
              <Upload className="size-3.5" />{t('admin.set_import_pick')}
              <input type="file" accept="application/json,.json" className="sr-only" onChange={(e) => { const f = e.target.files?.[0]; if (f) read(f); e.target.value = ''; }} />
            </label>
          )} />
        {incoming && (
          <CardBody className="border-t border-border">
            {incoming.diff.length === 0 ? <Alert tone="info">{t('admin.set_import_same', { name: incoming.name })}</Alert> : (
              <>
                <p className="mb-2 text-[13px] text-text-2">{t('admin.set_import_diff', { name: incoming.name, n: incoming.diff.length })}</p>
                <ul className="max-h-[50vh] divide-y divide-border overflow-y-auto rounded-md border border-border">
                  {incoming.diff.map((k) => (
                    <li key={k} className="flex items-center gap-3 px-3 py-1.5 text-[13px]">
                      <input type="checkbox" checked={!skip.has(k)} aria-label={keyLabel(k).label}
                        onChange={(e) => setSkip((s) => { const n = new Set(s); if (e.target.checked) n.delete(k); else n.add(k); return n; })} />
                      <span className="min-w-0 flex-1 truncate text-text">{keyLabel(k).label}</span>
                      <span className="shrink-0 text-xs text-muted">{show(cur[k], t)} → <span className="text-text">{show(incoming.values[k], t)}</span></span>
                    </li>
                  ))}
                </ul>
                <div className="mt-3 flex flex-wrap items-center gap-2">
                  <Button size="sm" variant="primary" disabled={incoming.diff.every((k) => skip.has(k))}
                    onClick={() => { setValues(Object.fromEntries(incoming.diff.filter((k) => !skip.has(k)).map((k) => [k, incoming.values[k]]))); setIncoming(null); toast(t('admin.set_import_applied')); }}>
                    {t('admin.set_import_apply', { n: incoming.diff.filter((k) => !skip.has(k)).length })}
                  </Button>
                  <Button size="sm" onClick={() => setIncoming(null)}>{t('admin.cancel')}</Button>
                  <span className="text-xs text-muted">{t('admin.set_import_then_save')}</span>
                </div>
              </>
            )}
          </CardBody>
        )}
      </Card>
    </div>
  );
}

// ---- system ---------------------------------------------------------------------------

interface SysStatus {
  version?: string; go: string; started_at: string;
  host?: { cores: number; cpu_pct: number; mem_total: number; mem_used: number; load1: number; uptime_sec: number; disk_pct: number; disk_used: number; disk_total: number };
  database: { ok: boolean; error?: string; bytes?: number; version?: string; connections?: number; max_connections?: number; started_at?: string };
  cache: { ok: boolean; error?: string; version?: string; used_memory?: number; keys?: number; uptime_sec?: number };
}

function Row({ k, v }: { k: string; v: React.ReactNode }) {
  return <div className="flex justify-between gap-3 py-1 text-[13px]"><span className="text-muted">{k}</span><span className="tabular text-right text-text">{v}</span></div>;
}

/** The panel's own state: version, the main server, the database, the cache. */
export function SystemStatus({ go }: { go: (section: string) => void }) {
  const { t, lang } = useI18n();
  const q = useQuery({ queryKey: ['settings-status'], queryFn: () => api<SysStatus>('GET', '/api/admin/settings/status'), refetchInterval: 15_000 });
  const s = q.data;
  const host = s?.host && s.host.cores > 0 && s.host.mem_total > 0 ? s.host : undefined; // no sample yet (or no /proc)
  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!s) return <Skeleton className="h-72" />;
  const since = (secs?: number) => (secs ? fmtRelative(new Date(Date.now() - secs * 1000).toISOString(), lang) : '–');
  const ok = (b: boolean, err?: string) => <Badge tone={b ? 'success' : 'danger'}>{b ? t('admin.sys_ok') : err || t('admin.sys_down')}</Badge>;
  const pct = (n: number) => (
    <span className="inline-flex items-center gap-2"><span className="h-1.5 w-20 overflow-hidden rounded-full bg-surface-3"><span className={cn('block h-full rounded-full', n >= 90 ? 'bg-danger' : n >= 75 ? 'bg-warning' : 'bg-primary')} style={{ width: `${Math.min(100, n)}%` }} /></span>{Math.round(n)} %</span>
  );
  return (
    <div className="grid gap-5 lg:grid-cols-2">
      <Card>
        <CardHeader icon={<Activity />} title={t('admin.sys_panel')} actions={ok(true)} />
        <CardBody>
          <Row k={t('admin.sys_version')} v={s.version || '–'} />
          <Row k={t('admin.sys_running_since')} v={fmtRelative(s.started_at, lang)} />
          <Row k="Go" v={s.go} />
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Server />} title={t('admin.sys_main_server')} actions={host ? ok(true) : undefined} />
        <CardBody>
          {host ? <>
            <Row k={t('admin.sys_cpu', { n: host.cores })} v={pct(host.cpu_pct)} />
            <Row k={t('admin.sys_memory')} v={<>{pct((100 * host.mem_used) / Math.max(1, host.mem_total))} <span className="text-muted">{fmtBytes(host.mem_used)} / {fmtBytes(host.mem_total)}</span></>} />
            <Row k={t('admin.sys_disk')} v={host.disk_total ? <>{pct(host.disk_pct)} <span className="text-muted">{fmtBytes(host.disk_used)} / {fmtBytes(host.disk_total)}</span></> : '–'} />
            <Row k={t('admin.sys_load')} v={fixed(host.load1, 2)} />
            <Row k={t('admin.sys_up_since')} v={since(host.uptime_sec)} />
          </> : <p className="text-[13px] text-muted">{t('admin.sys_no_host')}</p>}
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Database />} title={t('admin.db_title')} actions={ok(s.database.ok, s.database.error)} />
        <CardBody>
          <Row k={t('admin.db_total')} v={s.database.bytes !== undefined ? fmtBytes(s.database.bytes) : '–'} />
          <Row k={t('admin.db_connections')} v={s.database.connections !== undefined ? `${s.database.connections} / ${s.database.max_connections}` : '–'} />
          <Row k="PostgreSQL" v={s.database.version || '–'} />
          <Row k={t('admin.sys_up_since')} v={s.database.started_at ? fmtRelative(s.database.started_at, lang) : '–'} />
          <button type="button" onClick={() => go('data')} className="mt-2 text-xs font-medium text-primary hover:underline">{t('admin.sys_to_data')}</button>
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<MemoryStick />} title={t('admin.sys_cache')} actions={ok(s.cache.ok, s.cache.error)} />
        <CardBody>
          <Row k={t('admin.sys_memory')} v={s.cache.used_memory !== undefined ? fmtBytes(s.cache.used_memory) : '–'} />
          <Row k={t('admin.sys_keys')} v={s.cache.keys !== undefined ? s.cache.keys.toLocaleString(lang) : '–'} />
          <Row k="Redis" v={s.cache.version || '–'} />
          <Row k={t('admin.sys_up_since')} v={since(s.cache.uptime_sec)} />
        </CardBody>
      </Card>
      <p className="text-xs text-muted lg:col-span-2"><HardDrive className="mr-1 inline size-3.5" />{t('admin.sys_hint')} <Link to="/servers" className="text-primary hover:underline">{t('admin.nav_servers')}</Link></p>
    </div>
  );
}
