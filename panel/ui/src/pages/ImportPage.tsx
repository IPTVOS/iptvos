import { useMemo, useState } from 'react';
import { Link, useNavigate } from 'react-router';
import { ArrowLeft, Copy, Download, Film, Radio, Search, Upload } from 'lucide-react';
import { fitsProxy } from '../lib/upload';
import { useI18n } from '../lib/i18n';
import { LANGUAGES } from '../lib/languages';
import { useBouquets, useCategories, useImportPreview, useImportRun, useLibraries, useProviders, type ImportPhase, type ImportSource } from '../lib/queries';
import type { Bouquet, Category, ImportResult, ImportSavedMapping } from '../lib/types';
import {
  Alert, Badge, Button, Card, CardBody, Field, Input, Modal, PageHeader, SearchInput, Segmented, Select, Switch, cn,
} from '../components/ui';
import { ServerPicker, usePickableServers } from './ServerPicker';
import { DeliveryFields } from './import/DeliveryFields';
import type { CategoryOption } from './import/EntryModal';
import { GroupPanel } from './import/GroupPanel';
import { GuideOffer } from './import/GuideOffer';
import {
  DEFAULT_DELIVERY, actionOf, applyFallback, bouquetKnown, buildRequest, categoryKnown, initialPlan, keyOf, prefixName, targetType, totals, useDebounced, type Delivery, type Group, type Plan,
} from './import/plan';
import { formatLocale } from '../lib/format';

/** The choices of the last import from this provider, where they still fit (category and bouquets must still exist).
 *  Saved with only the bouquet for unrecognized groups: still unrecognized (it follows that bouquet). */
function restorePlan(p: Plan, m: ImportSavedMapping, cats: Category[] | undefined, bouquets: Bouquet[] | undefined, fallback: string): Plan {
  // as_series missing: saved before series were offered by default – the preview's choice counts
  const out: Plan = { ...p, include: true, adult: m.adult, duplicates: m.duplicates ?? '', asSeries: p.type === 'vod' && (m.as_series ?? p.asSeries), bouquetBy: 'saved' };
  if (m.target_category_id && cats?.some((c) => c.id === m.target_category_id)) {
    out.target = 'existing'; out.categoryId = m.target_category_id;
  } else if (m.target_name) {
    const same = cats?.find((c) => c.category_type === (m.target_type ?? m.type) && c.name.toLowerCase() === m.target_name!.toLowerCase());
    if (same) { out.target = 'existing'; out.categoryId = same.id; } else { out.target = 'new'; out.categoryId = 0; out.name = m.target_name; out.type = m.target_type ?? m.type; }
  }
  // the saved bouquets replace the suggested ones, a suggested new bouquet too (none saved: none wanted)
  out.bouquetIds = m.bouquet_ids.filter((id) => bouquets?.some((b) => b.id === id));
  out.newBouquet = '';
  if (m.new_bouquet) {
    const existing = bouquets?.find((b) => b.name.toLowerCase() === m.new_bouquet!.toLowerCase());
    if (existing) { if (!out.bouquetIds.includes(existing.id)) out.bouquetIds = [...out.bouquetIds, existing.id]; } else out.newBouquet = m.new_bouquet;
  }
  const names = [...out.bouquetIds.map((id) => bouquets?.find((b) => b.id === id)?.name ?? ''), out.newBouquet].filter(Boolean);
  if (fallback.trim() && names.length === 1 && names[0].toLowerCase() === fallback.trim().toLowerCase()) out.bouquetBy = 'fallback';
  return out;
}

/** M3U import with review: source → choose groups, categories, bouquets, delivery and channels → import. */
export function ImportPage() {
  const { t } = useI18n();
  const nav = useNavigate();
  const providers = useProviders();
  const cats = useCategories();
  const bouquets = useBouquets();
  const seriesLibs = (useLibraries().data ?? []).filter((l) => l.kind === 'series' && l.source === 'remote' && l.enabled);
  const [seriesLib, setSeriesLib] = useState(0);
  const [source, setSource] = useState<'provider' | 'url' | 'file'>('provider');
  const [providerId, setProviderId] = useState(0);
  const [url, setUrl] = useState('');
  const [groups, setGroups] = useState<Group[] | null>(null);
  const [plans, setPlans] = useState<Record<string, Plan>>({});
  const [active, setActive] = useState<string | null>(null);
  const [q, setQ] = useState('');
  const query = useDebounced(q.trim().toLowerCase());
  const [onlySelected, setOnlySelected] = useState(false);
  const [show, setShow] = useState<'' | 'bq_known' | 'bq_unknown' | 'cat_known' | 'cat_unknown'>(''); // groups by what was recognized
  const [fallback, setFallback] = useState(() => t('admin.import_bouquet_fallback_default')); // bouquet for groups whose name gives none ('' none)
  const [defaults, setDefaults] = useState<Delivery>(DEFAULT_DELIVERY);
  // what the existing channels take over besides their source (off: they keep their own)
  const [sets, setSets] = useState({ servers: false, archive: false, epg: false });
  // the stream servers of the live channels (#188: no channel without one) and of the movies and episodes (none: Main)
  const [serverIds, setServerIds] = useState<number[]>([]);
  const pickable = usePickableServers();
  const [confirmRun, setConfirmRun] = useState(false);
  const [nameSync, setNameSync] = useState(false); // title sync for the new channels (provider source only)
  const [contentLang, setContentLang] = useState(''); // new movie / series categories ('' = each group's name tag)
  const [result, setResult] = useState<ImportResult | null>(null);
  const [restored, setRestored] = useState(0); // groups preset from the last import of this provider
  const [leftOut, setLeftOut] = useState({ lines: 0, rejected: 0 }); // what the playlist has but the import leaves out
  const [guides, setGuides] = useState<string[]>([]); // the playlist's guides (x-tvg-url) that are not an EPG source yet

  const useProvider = source === 'provider' && (providers.data?.length ?? 0) > 0;
  const pid = providerId || providers.data?.[0]?.id || 0;
  const src = useProvider ? { provider_id: pid } : { url: url.trim() };

  const [phase, setPhase] = useState<ImportPhase>(''); // what the running preview or import does
  const preview = useImportPreview(setPhase);
  const loadFrom = (s: ImportSource) => preview.mutate(s, {
    onSuccess: (r) => {
      const gs = r.groups.map((g) => ({ ...g, entries: g.entries ?? [] }));
      setGroups(gs);
      const saved = new Map((r.mapping ?? []).map((m) => [keyOf(m), m]));
      let n = 0;
      setPlans(applyFallback(Object.fromEntries(gs.map((g) => {
        const plan = initialPlan(g, cats.data);
        const m = saved.get(keyOf(g));
        if (m) n++;
        return [keyOf(g), m ? restorePlan(plan, m, cats.data, bouquets.data, fallback) : plan];
      })), fallback, bouquets.data));
      setRestored(n);
      setLeftOut({ lines: r.skipped_lines ?? 0, rejected: r.rejected ?? 0 });
      setGuides(r.epg_urls ?? []);
      setActive(gs[0] ? keyOf(gs[0]) : null);
    },
  });
  const load = () => loadFrom(src);
  const phaseText = (p: ImportPhase) => {
    switch (p) {
      case 'download': return t('admin.import_phase_download');
      case 'review': return t('admin.import_phase_review');
      case 'store': return t('admin.import_phase_store');
      case 'series': return t('admin.import_phase_series');
      default: return '';
    }
  };
  // a playlist file from this computer: uploaded once, then used like a URL ("upload:<id>")
  const [file, setFile] = useState<{ name: string; entries: number } | null>(null);
  const [uploadError, setUploadError] = useState('');
  const [uploading, setUploading] = useState(false);
  const pickFile = async (f: File | undefined) => {
    if (!f) return;
    setUploading(true); setUploadError(''); setGroups(null);
    try {
      await fitsProxy(f.size);
      const fd = new FormData();
      fd.append('file', f, f.name);
      const res = await fetch('/api/admin/import/upload', { method: 'POST', credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos' }, body: fd });
      const data = await res.json().catch(() => null);
      if (!res.ok) throw new Error(data?.error?.message || res.statusText);
      setFile({ name: data.name, entries: data.entries });
      setUrl(data.url);
      loadFrom({ url: data.url });
    } catch (e) { setFile(null); setUploadError((e as Error).message); }
    finally { setUploading(false); }
  };
  const run = useImportRun(setPhase);

  const setPlan = (k: string, patch: Partial<Plan>) => setPlans((ps) => ({ ...ps, [k]: { ...ps[k], ...patch } }));
  const shows = (p: Plan, s: typeof show) => {
    switch (s) {
      case 'bq_known': return bouquetKnown(p);
      case 'bq_unknown': return !bouquetKnown(p);
      case 'cat_known': return categoryKnown(p);
      case 'cat_unknown': return !categoryKnown(p);
      default: return true;
    }
  };
  const list = useMemo(() => (groups ?? []).filter((g) => {
    const p = plans[keyOf(g)];
    return p && (!onlySelected || p.include) && shows(p, show) && (!query || g.name.toLowerCase().includes(query));
  }), [groups, plans, query, onlySelected, show]); // eslint-disable-line react-hooks/exhaustive-deps
  // groups per filter (of the selected ones with "only selected")
  const showCount = (s: typeof show) => (groups ?? []).filter((g) => { const p = plans[keyOf(g)]; return p && (!onlySelected || p.include) && shows(p, s); }).length;
  const changeFallback = (v: string) => { setFallback(v); setPlans((ps) => applyFallback(ps, v, bouquets.data)); };
  const bouquetNames = (p: Plan) => [...p.bouquetIds.map((id) => bouquets.data?.find((b) => b.id === id)?.name ?? ''), p.newBouquet.trim()].filter(Boolean).join(', ');
  const included = useMemo(() => (groups ?? []).filter((g) => plans[keyOf(g)]?.include), [groups, plans]);
  const sum = useMemo(() => totals(groups ?? [], plans, cats.data), [groups, plans, cats.data]);
  // channels per group that will be created or updated (group list)
  const counts = useMemo(() => Object.fromEntries((groups ?? []).map((g) => {
    const p = plans[keyOf(g)];
    return [keyOf(g), p ? g.entries.filter((e) => actionOf(e, p) !== 'skip').length : 0];
  })), [groups, plans]);

  // Category choices per channel: new categories of this import and the existing ones.
  const categoryOptions = useMemo((): CategoryOption[] => {
    const existing = (cats.data ?? []).filter((c) => c.category_type !== 'series').map((c): CategoryOption => ({
      value: `id:${c.id}`, label: c.name, type: c.category_type as 'live' | 'vod', group: 'existing',
    }));
    const taken = new Set((cats.data ?? []).map((c) => `${c.category_type}|${c.name}`));
    const fresh = new Map<string, CategoryOption>();
    for (const g of included) {
      const p = plans[keyOf(g)];
      const name = p.name.trim() || g.name;
      if (p.target !== 'new' || taken.has(`${p.type}|${name}`)) continue;
      fresh.set(`${p.type}|${name}`, { value: `name:${name}`, label: name, type: p.type, group: 'new' });
    }
    return [...fresh.values(), ...existing];
  }, [cats.data, included, plans]);

  const newCats = categoryOptions.filter((c) => c.group === 'new').length;
  const bouquetCount = new Set(included.flatMap((g) => { const p = plans[keyOf(g)]; return [...p.bouquetIds.map(String), ...(p.newBouquet.trim() ? ['n:' + p.newBouquet.trim()] : [])]; })).size;
  const ownDelivery = included.filter((g) => plans[keyOf(g)].delivery).length;
  const anyLive = included.some((g) => targetType(plans[keyOf(g)], cats.data) === 'live' && !plans[keyOf(g)].delivery);
  const setServers = sets.servers && sum.liveUpdate > 0;
  const needServers = sum.liveAdd > 0 || setServers;
  const needArchive = sum.liveAdd > 0 || (sets.archive && sum.liveUpdate > 0);
  const serversMissing = needServers && !!pickable && pickable.length > 0 && serverIds.length === 0;
  const anyCatchup = included.some((g) => (g.catchup ?? 0) > 0 && !plans[keyOf(g)].delivery);
  const work = sum.add + sum.update + sum.backup + sum.episodes;
  const anyTitles = included.some((g) => targetType(plans[keyOf(g)], cats.data) === 'vod'); // movies or series: their categories get a content language
  const anySeries = included.some((g) => plans[keyOf(g)].asSeries && targetType(plans[keyOf(g)], cats.data) === 'vod');
  const seriesLibId = seriesLib || seriesLibs[0]?.id || 0;

  // Quick tools for many groups at once.
  const setAll = (include: boolean) => setPlans((ps) => Object.fromEntries(Object.entries(ps).map(([k, p]) => [k, list.some((g) => keyOf(g) === k) ? { ...p, include } : p])));
  const bouquetPerPrefix = () => setPlans((ps) => {
    const next = { ...ps };
    for (const g of groups ?? []) {
      const p = next[keyOf(g)];
      if (p.include && g.prefix) next[keyOf(g)] = { ...p, newBouquet: prefixName(g.prefix), bouquetBy: 'manual', bouquetIds: p.bouquetBy === 'fallback' ? [] : p.bouquetIds };
    }
    return next;
  });
  // no series library yet: the import creates one under this name
  const newSeriesLib = t('admin.import_series_library_new_name');
  const start = () => run.mutate({ ...src, ...buildRequest(groups ?? [], plans, defaults, cats.data, categoryOptions), server_ids: serverIds,
    ...(sum.liveUpdate > 0 ? { update_servers: sets.servers, update_archive: sets.archive, update_epg: sets.epg } : {}),
    ...(anySeries ? (seriesLibId ? { series_library_id: seriesLibId } : { series_library_name: newSeriesLib }) : {}),
    ...(useProvider && nameSync ? { name_sync: true } : {}),
    ...(anyTitles && contentLang ? { content_language: contentLang } : {}) }, {
    onSuccess: (r) => { setConfirmRun(false); setResult(r); },
  });

  if (result) {
    return (
      <>
        <PageHeader title={t('admin.import_m3u')} />
        <Card><CardBody className="space-y-4">
          <Alert tone="success" title={t('admin.import_done_title')}>
            {t('admin.import_done', { created: result.created.toLocaleString(formatLocale()), skipped: result.skipped.toLocaleString(formatLocale()), cats: result.categories_created })}
            {(result.backups ?? 0) > 0 && <div className="mt-1">{t('admin.import_done_backups', { n: result.backups!.toLocaleString(formatLocale()) })}</div>}
            {result.updated > 0 && <div className="mt-1">{t('admin.import_done_updated', { n: result.updated.toLocaleString(formatLocale()) })}</div>}
            {(result.series ?? 0) > 0 && <div className="mt-1">{t('admin.import_done_series', { series: result.series!.toLocaleString(formatLocale()), episodes: (result.episodes ?? 0).toLocaleString(formatLocale()) })}</div>}
            {(result.moved ?? 0) > 0 && <div className="mt-1">{t('admin.import_done_moved', { n: result.moved!.toLocaleString(formatLocale()) })}</div>}
            {(result.movies ?? 0) > 0 && <div className="mt-1">{t('admin.import_done_movies', { n: result.movies!.toLocaleString(formatLocale()) })}</div>}
            {result.bouquets.length > 0 && <div className="mt-1">{t('admin.nav_bouquets')}: {result.bouquets.join(', ')}</div>}
          </Alert>
          {result.series_failed && <Alert tone="warning">{t('admin.import_done_series_failed')}</Alert>}
          {result.movies_failed && <Alert tone="warning">{t('admin.import_done_movies_failed')}</Alert>}
          <div className="flex gap-2">
            <Button variant="primary" onClick={() => nav('/channels')}>{t('admin.nav_streams')}</Button>
            <Button onClick={() => nav('/vod-streams')}>{t('admin.nav_vod_streams')}</Button>
            <Button onClick={() => { setResult(null); setGroups(null); }}>{t('admin.import_again')}</Button>
          </div>
        </CardBody></Card>
      </>
    );
  }

  const g = (groups ?? []).find((x) => keyOf(x) === active);
  const p = g ? plans[keyOf(g)] : undefined;
  return (
    <div className="pb-20">
      <Link to="/channels" className="mb-3 inline-flex items-center gap-1 text-sm text-muted hover:text-text"><ArrowLeft className="size-3.5" />{t('admin.nav_streams')}</Link>
      <PageHeader title={t('admin.import_m3u')} description={t('admin.import_review_sub')} />

      <Card className="mb-4">
        <CardBody className="flex flex-wrap items-end gap-3">
          <Segmented<'provider' | 'url' | 'file'> value={useProvider ? 'provider' : source === 'file' ? 'file' : 'url'} onChange={(v) => { setSource(v); setGroups(null); setFile(null); setUrl(''); }} options={[
            ...((providers.data?.length ?? 0) > 0 ? [{ value: 'provider' as const, label: t('admin.import_from_provider') }] : []),
            { value: 'url', label: t('admin.import_from_url') }, { value: 'file', label: t('admin.import_from_file') },
          ]} />
          <div className="min-w-64 flex-1">
            {useProvider ? (
              <Select value={pid} onChange={(e) => { setProviderId(Number(e.target.value)); setGroups(null); }} aria-label={t('admin.provider')}>
                {providers.data!.map((pr) => <option key={pr.id} value={pr.id}>{pr.name} · {pr.host}</option>)}
              </Select>
            ) : source === 'file' ? (
              <label className="flex h-9 cursor-pointer items-center gap-2 rounded-md border border-border bg-surface px-3 text-[13px] hover:bg-surface-2">
                <Upload className="size-4 shrink-0 text-muted" />
                <span className={cn('truncate', file ? 'text-text' : 'text-muted')}>{file ? t('admin.import_file_loaded', { name: file.name, n: file.entries }) : t('admin.import_file_pick')}</span>
                <input type="file" accept=".m3u,.m3u8,audio/x-mpegurl,application/vnd.apple.mpegurl,text/plain" className="sr-only" disabled={uploading}
                  onChange={(e) => { pickFile(e.target.files?.[0]); e.target.value = ''; }} />
              </label>
            ) : (
              <Input type="url" value={url} onChange={(e) => { setUrl(e.target.value); setGroups(null); }} placeholder="https://…/playlist/USER/PASS/m3u_plus · https://…/get.php?username=…&type=m3u_plus" className="font-mono text-[13px]" aria-label={t('admin.import_url')} />
            )}
          </div>
          <Button variant={groups ? 'secondary' : 'primary'} icon={<Search />} loading={preview.isPending || uploading} disabled={useProvider ? !pid : !url.trim()} onClick={load}>
            {groups ? t('admin.import_reload') : t('admin.import_preview')}
          </Button>
          {preview.isPending && phase && <p className="w-full text-xs text-muted">{phaseText(phase)}</p>}
          {source === 'file' && !useProvider && <p className="w-full text-xs text-muted">{t('admin.import_file_hint')}</p>}
          {source === 'url' && !useProvider && <p className="w-full text-xs text-muted">{t('admin.import_url_hint')}</p>}
          {uploadError && <Alert tone="danger" className="w-full">{uploadError}</Alert>}
        </CardBody>
      </Card>
      {preview.error && <Alert tone="danger" className="mb-4">{(preview.error as Error).message}</Alert>}
      {groups && leftOut.lines + leftOut.rejected > 0 && <Alert tone="warning" className="mb-4">{t('admin.import_left_out', { lines: leftOut.lines, rejected: leftOut.rejected })}</Alert>}
      {groups && restored > 0 && <Alert tone="info" className="mb-4">{t('admin.import_mapping_restored', { n: restored })}</Alert>}
      {groups && guides.length > 0 && <GuideOffer urls={guides} className="mb-4" />}

      {groups && (
        <div className="grid gap-4 lg:grid-cols-[minmax(0,340px)_minmax(0,1fr)]">
          {/* groups */}
          <Card className="flex max-h-[70vh] flex-col lg:sticky lg:top-4 lg:self-start">
            <div className="space-y-2 border-b border-border p-3">
              <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="sm:w-full" />
              <div className="flex flex-wrap items-center gap-2 text-[13px]">
                <Button size="sm" variant="ghost" onClick={() => setAll(true)}>{t('admin.select_all')}</Button>
                <Button size="sm" variant="ghost" onClick={() => setAll(false)}>{t('admin.mass_select_none')}</Button>
                <label className="ml-auto flex items-center gap-1.5 text-text-2"><input type="checkbox" checked={onlySelected} onChange={(e) => setOnlySelected(e.target.checked)} className="accent-[var(--primary)]" />{t('admin.import_only_selected')}</label>
              </div>
              <Select value={show} onChange={(e) => setShow(e.target.value as typeof show)} aria-label={t('admin.import_gshow')}>
                <option value="">{t('admin.import_gshow_all', { n: showCount('') })}</option>
                <option value="bq_unknown">{t('admin.import_gshow_bq_unknown', { n: showCount('bq_unknown') })}</option>
                <option value="bq_known">{t('admin.import_gshow_bq_known', { n: showCount('bq_known') })}</option>
                <option value="cat_unknown">{t('admin.import_gshow_cat_unknown', { n: showCount('cat_unknown') })}</option>
                <option value="cat_known">{t('admin.import_gshow_cat_known', { n: showCount('cat_known') })}</option>
              </Select>
              <Field label={t('admin.import_bouquet_fallback')} hint={t('admin.import_bouquet_fallback_hint')}>
                {(id) => <Input id={id} value={fallback} maxLength={100} onChange={(e) => changeFallback(e.target.value)} placeholder={t('admin.import_no_bouquet')} />}
              </Field>
            </div>
            <ul className="min-h-0 flex-1 divide-y divide-border overflow-y-auto">
              {list.map((x) => {
                const k = keyOf(x);
                const px = plans[k];
                const bq = bouquetNames(px);
                const cat = px.target === 'existing' ? cats.data?.find((c) => c.id === px.categoryId)?.name ?? '' : px.name.trim() || x.name;
                return (
                  <li key={k} className={cn('flex items-center gap-2 px-3 py-2 text-[13px] hover:bg-surface-3', active === k && 'bg-primary-soft')}>
                    <input type="checkbox" checked={px.include} onChange={(e) => setPlan(k, { include: e.target.checked })} className="size-4 accent-[var(--primary)]" aria-label={x.name} />
                    <button type="button" onClick={() => setActive(k)} className="flex min-w-0 flex-1 items-center gap-2 text-left" aria-current={active === k || undefined}>
                      {x.type === 'vod' ? <Film className="size-3.5 shrink-0 text-muted" /> : <Radio className="size-3.5 shrink-0 text-muted" />}
                      <span className="min-w-0 flex-1">
                        <span className="block truncate">{x.name}</span>
                        {/* green: found (existing category, bouquet by the name or the last import); amber: new category, bouquet for unrecognized groups */}
                        <span className="block truncate text-xs">
                          <span className={categoryKnown(px) ? 'text-success' : 'text-warning'} title={t(categoryKnown(px) ? 'admin.import_cat_known' : 'admin.import_new_category')}>{cat}</span>
                          <span className="text-muted"> · </span>
                          <span className={bouquetKnown(px) ? 'text-success' : 'text-warning'} title={t(bouquetKnown(px) ? 'admin.import_bq_known' : 'admin.import_bq_unknown')}>{bq || t('admin.import_no_bouquet')}</span>
                        </span>
                      </span>
                      {px.adult && <Badge tone="danger">18+</Badge>}
                      {px.asSeries && x.type === 'vod' && <Badge tone="info">{t('admin.nav_series')}</Badge>}
                      {(px.target === 'existing' || px.name !== x.name || px.type !== x.type) && <Badge tone="info">→</Badge>}
                      <span className="flex items-center gap-1 tabular text-xs text-muted" title={t('admin.import_group_counts', { n: counts[k], existing: x.existing, matched: x.matched })}>
                        {counts[k]}
                        {x.existing + x.matched > 0 && <><Copy className="ml-1 size-3" />{x.existing + x.matched}</>}
                      </span>
                    </button>
                  </li>
                );
              })}
            </ul>
          </Card>

          {/* active group */}
          {g && p && (
            <GroupPanel group={g} plan={p} onPlan={(patch) => setPlan(keyOf(g), patch)} cats={cats.data} bouquets={bouquets.data}
              defaults={defaults} categories={categoryOptions} />
          )}
        </div>
      )}

      {groups && (
        <div className="fixed right-0 bottom-[var(--bb-h,0px)] left-[var(--sb-w,0px)] z-20 border-t border-border bg-surface/95 backdrop-blur">
          <div className="flex flex-wrap items-center gap-x-5 gap-y-2 px-6 py-3 text-[13px]">
            <span className="min-w-0 flex-1 basis-80">{t('admin.import_summary_v3', {
              groups: included.length, add: sum.add.toLocaleString(formatLocale()), update: sum.update.toLocaleString(formatLocale()), skip: sum.skip.toLocaleString(formatLocale()), cats: newCats, bouquets: bouquetCount,
            })}{sum.backup > 0 && <> · {t('admin.import_summary_backups', { n: sum.backup.toLocaleString(formatLocale()) })}</>}{sum.otherCountry > 0 && <> · {t('admin.import_summary_other_country', { n: sum.otherCountry.toLocaleString(formatLocale()) })}</>}{sum.episodes > 0 && <> · {t('admin.import_summary_episodes', { n: sum.episodes.toLocaleString(formatLocale()) })}</>}</span>
            <Button size="sm" onClick={bouquetPerPrefix}>{t('admin.import_bouquet_per_prefix')}</Button>
            {run.error && <span className="text-danger">{(run.error as Error).message}</span>}
            <Button variant="primary" icon={<Download />} loading={run.isPending} disabled={included.length === 0 || work === 0} onClick={() => setConfirmRun(true)}>
              {t('admin.import_run_n', { n: work.toLocaleString(formatLocale()) })}
            </Button>
          </div>
        </div>
      )}
      {confirmRun && (
        <Modal open onClose={() => setConfirmRun(false)} width={620} title={t('admin.import_run_n', { n: work.toLocaleString(formatLocale()) })} description={t('admin.import_confirm_sub')}
          footer={<><Button onClick={() => setConfirmRun(false)}>{t('admin.cancel')}</Button><Button variant="primary" icon={<Download />} loading={run.isPending} disabled={serversMissing} onClick={start}>{t('admin.import_start')}</Button></>}>
          <div className="space-y-4">
            {ownDelivery > 0 && <Alert tone="info">{t('admin.import_defaults_hint', { n: ownDelivery })}</Alert>}
            {sum.liveUpdate > 0 && (
              <div className="space-y-4 rounded-lg border border-border p-4">
                <p className="text-[13px] text-text-2">{t('admin.import_confirm_updates', { n: sum.liveUpdate.toLocaleString(formatLocale()) })}</p>
                <Switch checked={sets.servers} onChange={(servers) => setSets({ ...sets, servers })} label={t('admin.import_set_servers')} />
                <Switch checked={sets.archive} onChange={(archive) => setSets({ ...sets, archive })} label={t('admin.import_set_archive')} />
                <Switch checked={sets.epg} onChange={(epg) => setSets({ ...sets, epg })} label={t('admin.import_set_epg')} />
              </div>
            )}
            {anySeries && (seriesLibs.length > 0 ? (
              <Field label={t('admin.import_series_library')} hint={t('admin.import_series_library_hint')}>
                {(id) => <Select id={id} value={seriesLibId} onChange={(e) => setSeriesLib(Number(e.target.value))}>
                  {seriesLibs.map((l) => <option key={l.id} value={l.id}>{l.name}</option>)}
                </Select>}
              </Field>
            ) : <Alert tone="info">{t('admin.import_series_library_auto', { name: newSeriesLib })}</Alert>)}
            {(needServers || anyTitles) && <Field label={t('admin.sp_label')}>{() => <ServerPicker value={serverIds} onChange={setServerIds} error={serversMissing} titles={!anyTitles ? undefined : needServers ? 'also' : 'only'} />}</Field>}
            <DeliveryFields value={defaults} onChange={setDefaults} live={anyLive && needArchive} adds={sum.liveAdd > 0} catchup={anyCatchup} />
            {anyTitles && (
              <Field label={t('admin.import_content_language')} hint={t('admin.import_content_language_hint')}>
                {(id) => <Select id={id} value={contentLang} onChange={(e) => setContentLang(e.target.value)}>
                  <option value="">{t('admin.cat_lang_auto')}</option>
                  {LANGUAGES.map(([code, label]) => <option key={code} value={code}>{label}</option>)}
                </Select>}
              </Field>
            )}
            {useProvider && <Switch checked={nameSync} onChange={setNameSync} label={t('admin.import_name_sync')} description={t('admin.import_name_sync_desc')} />}
            {run.isPending && phase && <Alert tone="info">{phaseText(phase)}</Alert>}
            {run.error && <Alert tone="danger">{(run.error as Error).message}</Alert>}
          </div>
        </Modal>
      )}
    </div>
  );
}
