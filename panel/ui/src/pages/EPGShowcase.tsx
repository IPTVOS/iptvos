import { useMemo, useState } from 'react';
import { Link } from 'react-router';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { Check, Link2, Plus, RefreshCw, ShoppingBag, Sparkles, Tv } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { countryName } from '../lib/countries';
import { fmtDate, formatLocale } from '../lib/format';
import { storeError, useSaveEPGSource, useStartTrial, useStore } from '../lib/queries';
import { actionState, daysLeft, type StoreModule } from '../lib/store';
import type { EPGSource } from '../lib/types';
import { Alert, Badge, Button, Card, CardBody, CardHeader, SearchInput, Segmented, StatusDot, buttonClass, cn, errorMessage, useConfirm, useToast } from '../components/ui';
import { stateLine } from './StorePage';

// IPTV OS EPG (K-229 / plan 22 WP5, K-232): ready-made guide files from IPTV OS. The client is the
// panel's own; the files come only while the panel's IPTV OS account runs the EPG module on it (the
// free trial or a paid subscription; one price, every country). A source is stored as
// "iptvos-epg:<file>" – de, tr, uk – or as a pack of several countries in one source: "iptvos-epg:all"
// (every country) or a region ("iptvos-epg:europe"; internal/epg/packs.go). Without the module the box
// says how to get it; a panel whose module ended says its IPTV OS EPG sources stopped updating.
// Design language: docs/design.md (one control height, text-ui, rounded-md tiles in a card, state as StatusDot with its word).
export const IPTVOS = 'iptvos-epg:';
export const ALL = 'all';
const REGIONS = ['europe', 'north-america', 'latin-america', 'asia-pacific', 'middle-east-africa'] as const;
const isRegion = (code: string) => (REGIONS as readonly string[]).includes(code);
export const iptvosCode = (url: string) => (url.startsWith(IPTVOS) ? url.slice(IPTVOS.length) : '');
// the file's name to the ISO code countryName knows (the files say uk for GB)
const isoOf = (code: string) => (code === 'uk' ? 'GB' : code.toUpperCase());
type T = (k: string, a?: Record<string, string | number>) => string;
const packName = (t: T, code: string) => t(`admin.epg_iptvos_pack_${code}`);
export const iptvosLabel = (t: T, code: string, lang: string) =>
  code === ALL ? t('admin.epg_iptvos_all_source')
    : isRegion(code) ? t('admin.epg_iptvos_pack_source', { pack: packName(t, code) })
    : t('admin.epg_iptvos_source', { country: countryName(isoOf(code), lang) });
/** A country's flag from its ISO code (regional indicator letters). */
const flag = (code: string) => isoOf(code).replace(/./g, (c) => String.fromCodePoint(0x1f1a5 + c.charCodeAt(0)));

type Country = { code: string; channels: number; programmes: number; updated: string };
type Pack = { code: string; countries: string[]; channels: number; programmes: number };
export interface EPGIPTVOS {
  state: 'included' | 'not_linked' | 'not_entitled' | 'off' | 'unavailable';
  hq?: string; trial?: boolean; ends?: string; countries: Country[]; packs?: Pack[];
}
export const useEPGIPTVOS = () =>
  useQuery({ queryKey: ['epg-iptvos'], queryFn: () => api<EPGIPTVOS>('GET', '/api/admin/epg/iptvos'), staleTime: 5 * 60_000 });

type Sort = 'channels' | 'name' | 'region';

/** IPTV OS EPG on the EPG page: with the module, the packs (the whole world, a region) and every country,
 *  each one click away; without it, what to do to get it; after it ended, that the sources stopped. */
export function EPGShowcase({ sources, canWrite }: { sources: EPGSource[]; canWrite: boolean }) {
  const { t, lang } = useI18n();
  const { isOwner } = useAuth();
  const toast = useToast();
  const qc = useQueryClient();
  const iptvos = useEPGIPTVOS();
  const save = useSaveEPGSource();
  const confirm = useConfirm();
  // what the panel can do about a missing module (the free trial, a refresh, …): asked only then, and only by the owner
  const store = useStore(isOwner && iptvos.data?.state === 'not_entitled');
  const trial = useStartTrial();
  const [q, setQ] = useState('');
  const [sort, setSort] = useState<Sort>('channels');
  const [busy, setBusy] = useState<string | null>(null);
  // the owner's "Check again": the panel asks IPTV OS for its modules now (Settings › IPTV OS account's Report now)
  const check = useMutation({
    mutationFn: () => api('POST', '/api/admin/hq-link/report'),
    onSettled: () => { void qc.invalidateQueries({ queryKey: ['epg-iptvos'] }); void qc.invalidateQueries({ queryKey: ['hq-link'] }); void qc.invalidateQueries({ queryKey: ['epg-sources'] }); },
    onError: (e) => toast(errorMessage(e), 'error'),
  });
  const d = iptvos.data;
  const countries = useMemo(() => d?.countries ?? [], [d]);
  const packs = useMemo(() => d?.packs ?? [], [d]);
  const added = useMemo(() => new Set(sources.map((s) => iptvosCode(s.url)).filter(Boolean)), [sources]);
  const regionOf = useMemo(() => new Map(packs.flatMap((p) => p.countries.map((c) => [c, p.code] as const))), [packs]);
  if (!d || d.state === 'off') return null;

  const name = (code: string) => countryName(isoOf(code), lang);
  const ours = sources.some((s) => iptvosCode(s.url));
  const checkBtn = isOwner && <Button icon={<RefreshCw />} loading={check.isPending} onClick={() => check.mutate()}>{t('admin.epg_iptvos_check')}</Button>;

  // ---- without the module: how to get it (and, if the panel has IPTV OS EPG sources, that they stopped)
  if (d.state === 'not_linked' || d.state === 'not_entitled') {
    const linked = d.state === 'not_entitled';
    const m = store.data?.catalogue?.modules.find((x) => x.key === 'epg');
    const s = m && actionState(m, store.data!);
    const offer = s?.kind === 'available' && s.trial ? m : undefined;
    const start = async (x: StoreModule) => {
      if (!(await confirm({ title: t('admin.store_trial_title', { name: t('admin.epg_iptvos_title'), n: x.trial_days }), description: t('admin.store_trial_desc', { n: x.trial_days }), confirmLabel: t('admin.store_trial_start'), cancelLabel: t('admin.cancel') }))) return;
      trial.mutate(x, { onSuccess: () => toast(t('admin.store_trial_started')) });
    };
    const text = !linked ? t('admin.epg_iptvos_link_desc')
      : !isOwner ? t('admin.epg_iptvos_off_owner')
      : store.isLoading ? t('admin.epg_iptvos_asking')
      : store.isError || (store.data && !store.data.catalogue) ? '' // the alert says why
      : offer ? t('admin.epg_iptvos_try_desc', { n: offer.trial_days })
      : !m || !s ? t('admin.epg_iptvos_not_offered')
      : s.kind !== 'available' ? stateLine(t, lang, s)
      : t('admin.epg_iptvos_no_trial');
    const failed = trial.isError ? storeError(t, trial.error)
      : store.isError ? errorMessage(store.error)
      : linked && store.data && !store.data.catalogue ? t(store.data.error === 'hq_unreachable' ? 'admin.store_err_hq_unreachable' : 'admin.store_err_failed') : '';
    return (
      <div className="mb-5 space-y-5">
        {ours && <Alert tone="warning" title={t('admin.epg_iptvos_ended_title')}>{t('admin.epg_iptvos_ended')}</Alert>}
        <Card>
          <CardHeader icon={<Tv />} title={t('admin.epg_iptvos_title')} description={t('admin.epg_iptvos_pitch')}
            actions={isOwner && (linked
              ? <>
                  {checkBtn}
                  <Link className={buttonClass({ variant: 'secondary' })} to="/store"><ShoppingBag className="size-4" aria-hidden />{t('admin.epg_iptvos_store')}</Link>
                  {offer && <Button variant="primary" icon={<Sparkles />} loading={trial.isPending} onClick={() => start(offer)}>{t('admin.store_try', { n: offer.trial_days })}</Button>}
                </>
              : <Link className={buttonClass({ variant: 'primary' })} to="/settings#account"><Link2 className="size-4" aria-hidden />{t('admin.epg_iptvos_link')}</Link>)} />
          <CardBody className="space-y-4 text-ui text-text-2">
            {failed && <Alert tone="danger">{failed}</Alert>}
            {text && <p className="max-w-3xl">{text}</p>}
          </CardBody>
        </Card>
      </div>
    );
  }

  const add = async (code: string) => {
    setBusy(code);
    try {
      await save.mutateAsync({ body: { name: iptvosLabel(t, code, lang), url: IPTVOS + code, refresh_hours: 12, time_offset: 0, enabled: true } });
      toast(t('admin.epg_iptvos_added', { name: iptvosLabel(t, code, lang) }), 'success');
    } catch (e) { toast(errorMessage(e), 'error'); } finally { setBusy(null); }
  };
  const channels = countries.reduce((a, c) => a + c.channels, 0);
  const shown = countries.filter((c) => !q || name(c.code).toLowerCase().includes(q.toLowerCase()) || c.code.includes(q.toLowerCase()));
  const byName = (a: { code: string }, b: { code: string }) => name(a.code).localeCompare(name(b.code), lang);
  const sorted = [...shown].sort(sort === 'channels' ? (a, b) => b.channels - a.channels || byName(a, b) : byName);
  // by region: the packs' order, then the countries in none
  const groups = sort !== 'region' ? [{ code: '', list: sorted }]
    : [...packs.map((p) => p.code), ''].map((code) => ({ code, list: sorted.filter((c) => (regionOf.get(c.code) ?? '') === code) })).filter((g) => g.list.length > 0);
  // the packs: the whole world first, then the regions with a country now
  const cards = [{ code: ALL, countries: countries.length, channels }, ...packs.map((p) => ({ code: p.code, countries: p.countries.length, channels: p.channels }))];
  const covered = (code: string) => added.has(code) || added.has(ALL) || added.has(regionOf.get(code) ?? '-');
  const nCountries = (n: number) => t(n === 1 ? 'admin.epg_iptvos_n_countries_one' : 'admin.epg_iptvos_n_countries', { n });
  const nChannels = (n: number) => t(n === 1 ? 'admin.n_channels_one' : 'admin.n_channels', { n: n.toLocaleString(formatLocale()) });

  const left = d.trial && d.ends ? daysLeft(d.ends) : 0;

  return (
    <Card className="mb-5">
      <CardHeader icon={<Tv />} title={t('admin.epg_iptvos_title')} description={t('admin.epg_iptvos_pitch')}
        actions={<>
          {d.trial && d.ends ? <StatusDot tone={left > 3 ? 'info' : 'warn'} label={t(left === 1 ? 'admin.epg_iptvos_trial_one' : 'admin.epg_iptvos_trial', { n: left, date: fmtDate(d.ends, lang) })} /> : <StatusDot tone="ok" label={t('admin.epg_iptvos_active')} />}
          {countries.length > 0 && <Badge>{nCountries(countries.length)}</Badge>}
        </>} />
      <CardBody className="space-y-5">
        {d.state === 'unavailable' && <Alert tone="warning" action={checkBtn}>{t('admin.epg_iptvos_unavailable')}</Alert>}
        <p className="max-w-3xl text-ui text-text-2">{t('admin.epg_iptvos_priority')}</p>
        {countries.length > 0 && (
          <section>
            <h4 className="text-ui font-semibold text-text">{t('admin.epg_iptvos_packs')}</h4>
            <p className="mb-3 text-ui text-muted">{t('admin.epg_iptvos_packs_desc')}</p>
            <div className="grid items-stretch gap-4 sm:grid-cols-2 xl:grid-cols-3">
              {cards.map((p) => {
                const on = added.has(p.code) || added.has(ALL);
                return (
                  <div key={p.code} className={cn('flex h-full items-center gap-3 rounded-md border p-4', on ? 'border-success/40 bg-success-soft' : 'border-border')}>
                    <div className="min-w-0 flex-1">
                      <div className="truncate text-ui font-semibold text-text">{packName(t, p.code)}</div>
                      <div className="text-xs text-muted tabular-nums">{nCountries(p.countries)} · {nChannels(p.channels)}</div>
                    </div>
                    {on
                      ? <span className="inline-flex shrink-0 items-center gap-1.5 text-ui font-medium text-success"><Check className="size-4" aria-hidden />{t('admin.epg_iptvos_in_use')}</span>
                      : canWrite && <Button icon={<Plus />} loading={busy === p.code} disabled={busy !== null}
                          title={t('admin.epg_iptvos_add_pack')} aria-label={`${t('admin.add')}: ${packName(t, p.code)}`} onClick={() => add(p.code)}>{t('admin.add')}</Button>}
                  </div>
                );
              })}
            </div>
          </section>
        )}
        {countries.length > 0 && (
          <section className="border-t border-border pt-5">
            <div className="mb-3 flex flex-wrap items-center justify-between gap-4">
              <h4 className="text-ui font-semibold text-text">{t('admin.epg_iptvos_countries')}</h4>
              <div className="flex flex-wrap items-center gap-2">
                {countries.length > 8 && <SearchInput value={q} onChange={setQ} placeholder={t('admin.search')} className="sm:w-56" />}
                {countries.length > 1 && <Segmented value={sort} onChange={setSort} options={[
                  { value: 'channels', label: t('admin.epg_iptvos_sort_channels') }, { value: 'name', label: t('admin.epg_iptvos_sort_name') },
                  ...(packs.length > 1 ? [{ value: 'region' as Sort, label: t('admin.epg_iptvos_sort_region') }] : [])]} />}
              </div>
            </div>
            {groups.map((g) => (
              <div key={g.code || 'none'} className={cn(sort === 'region' && 'mb-4 last:mb-0')}>
                {sort === 'region' && <div className="mb-2 text-xs font-medium text-text-2">{g.code ? packName(t, g.code) : t('admin.epg_iptvos_other_region')}</div>}
                <div className="grid grid-cols-1 items-stretch gap-2 min-[420px]:grid-cols-2 sm:grid-cols-3 lg:grid-cols-4 xl:grid-cols-5">
                  {g.list.map((c) => {
                    const on = covered(c.code);
                    return (
                      <button key={c.code} type="button" disabled={!canWrite || on || busy !== null} onClick={() => add(c.code)}
                        className={cn('flex h-full items-center gap-3 rounded-md border px-3 py-2.5 text-left transition-colors',
                          on ? 'border-success/40 bg-success-soft' : 'border-border hover:border-primary/50 disabled:hover:border-border')}
                        title={on ? t('admin.epg_iptvos_in_use') : t('admin.epg_iptvos_add_country')}
                        aria-label={on ? `${name(c.code)}: ${t('admin.epg_iptvos_in_use')}` : `${t('admin.epg_iptvos_add_country')}: ${name(c.code)}`}>
                        <span className="text-xl leading-none" aria-hidden>{flag(c.code)}</span>
                        <span className="min-w-0 flex-1">
                          <span className="block truncate text-ui font-medium text-text">{name(c.code)}</span>
                          {c.channels > 0 && <span className="block text-xs text-muted tabular-nums">{nChannels(c.channels)}</span>}
                        </span>
                        {on ? <Check className="size-4 shrink-0 text-success" aria-hidden />
                          : busy === c.code ? <RefreshCw className="size-4 shrink-0 animate-spin text-primary" aria-hidden />
                          : <Plus className="size-4 shrink-0 text-muted" aria-hidden />}
                      </button>
                    );
                  })}
                </div>
              </div>
            ))}
          </section>
        )}
      </CardBody>
    </Card>
  );
}
