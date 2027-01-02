import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { BellRing, Captions, Megaphone, Pencil, Play, Plus, SlidersHorizontal, Trash2, Users, X } from 'lucide-react';
import { api, ApiError } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { dateTime } from '../lib/format';
import { searchLines, useBouquets, usePackages } from '../lib/queries';
import { fromLocalInput, toLocalInput } from '../lib/statuspage';
import type { User } from '../lib/types';
import { CountryPicker } from './LineRules';
import { NumberField } from './NumberField';
import {
  Alert, Badge, Button, Card, CardBody, CardFooter, CardHeader, ComboBox, DataTable, EmptyState, Field, FormBar, FormModal, Input, Menu, MultiSelect, PageHeader, Segmented, Select, Skeleton,
  Switch, Textarea, actionsColumn, errorMessage, useDeleteAction, useLeaveGuard, useToast, useToastError, type Column, type Tone,
} from '../components/ui';

// On-screen messages (internal/admin/cards.go): what viewers see for a few
// seconds over the picture of a live channel – announcements and the renewal
// reminder. A reseller with the right writes the reminder of its own lines.

const LANGS = ['en', 'tr', 'de', 'fr', 'es'] as const;
type Lang = (typeof LANGS)[number];
type Texts = Partial<Record<string, string>>;
const POSITIONS = ['bottom', 'top', 'center', 'bottom-left', 'bottom-right', 'top-left', 'top-right'] as const;
const TEXT_MAX = 160;

interface Named { id: number; name: string }
interface Audience { packages: number[]; bouquets: number[]; resellers: number[]; servers: number[]; countries: string[]; channels: number[] }
interface Announcement {
  id: number; name: string; texts: Texts; starts_at: string | null; ends_at: string | null; per_day: number; seconds: number; position: string; enabled: boolean;
  audience: Partial<Record<keyof Audience, unknown[] | null>>; viewers: number; shows: number;
}
interface Reminder { enabled: boolean; days: number[]; texts: Texts; url: string; url_for_resellers: boolean; trials: boolean; seconds: number; position: string }
interface CardSettings { reminder: Reminder; max_variants: number; clip_at_start: boolean }
interface ResellerReminder { id: number; name: string; allowed: boolean; texts: Texts; url: string }
interface CardsState {
  cards: Announcement[]; settings: CardSettings; off: { lines: Named[]; packages: number[]; resellers: number[] };
  reminder: { viewers: number; shows: number }; servers: { can: number; cannot: number }; own: ResellerReminder[]; max: number;
  names: { servers: Named[]; resellers: Named[]; channels: Named[] };
}

const useCards = () => useQuery({ queryKey: ['cards'], queryFn: () => api<CardsState>('GET', '/api/admin/cards'), refetchInterval: 30_000 });
const options = (list: Named[] | undefined) => (list ?? []).map((x) => ({ id: x.id, label: x.name }));
const filled = (texts: Texts) => LANGS.filter((l) => texts[l]?.trim());

/** What a viewer sees: the panel draws it over a sample picture, as the stream servers do. */
function Preview({ text, address, position }: { text: string; address: string; position: string }) {
  const { t } = useI18n();
  const [shown, setShown] = useState<{ url?: string; error?: string }>({});
  useEffect(() => {
    const stop = new AbortController();
    const wait = setTimeout(async () => {
      if (!text.trim() && !address.trim()) { setShown({}); return; }
      try {
        const res = await fetch(`/api/admin/cards/preview?${new URLSearchParams({ text, address, position })}`, { credentials: 'same-origin', headers: { 'X-Requested-With': 'iptvos' }, signal: stop.signal });
        if (!res.ok) {
          const body = await res.json().catch(() => null);
          throw new ApiError(res.status, body?.error?.code ?? 'error', body?.error?.message ?? res.statusText);
        }
        const url = URL.createObjectURL(await res.blob());
        if (stop.signal.aborted) URL.revokeObjectURL(url); else setShown({ url });
      } catch (e) { if (!stop.signal.aborted) setShown({ error: errorMessage(e) }); }
    }, 300);
    return () => { stop.abort(); clearTimeout(wait); };
  }, [text, address, position]);
  useEffect(() => () => { if (shown.url) URL.revokeObjectURL(shown.url); }, [shown.url]);
  return (
    <div className="space-y-2">
      <div className="text-[13px] font-medium text-text-2">{t('admin.osm_preview')}</div>
      <div className="grid aspect-video w-full place-items-center overflow-hidden rounded-lg border border-border bg-surface-2 text-[13px] text-muted">
        {shown.url ? <img src={shown.url} alt={t('admin.osm_preview_alt')} className="size-full object-contain" /> : <span className="px-4 text-center">{shown.error ?? t('admin.osm_preview_empty')}</span>}
      </div>
    </div>
  );
}

/** One text in five languages: which are written, and the one being written. */
function TextFields({ texts, onChange, lang, onLang, hint, placeholder, disabled }: {
  texts: Texts; onChange: (v: Texts) => void; lang: Lang; onLang: (l: Lang) => void; hint?: ReactNode; placeholder?: string; disabled?: boolean;
}) {
  const { t } = useI18n();
  const text = texts[lang] ?? '';
  return (
    <div className="space-y-3">
      <Segmented<Lang> value={lang} onChange={onLang} options={LANGS.map((l) => ({ value: l, label: <span className={texts[l]?.trim() ? 'font-semibold' : undefined}>{l.toUpperCase()}</span> }))} />
      <Field label={t(`admin.osm_text_${lang}`)} hint={<>{hint} {t('admin.osm_chars', { n: TEXT_MAX - [...text].length })}</>}>
        {(id) => <Textarea id={id} rows={3} value={text} disabled={disabled} placeholder={placeholder} onChange={(e) => onChange({ ...texts, [lang]: [...e.target.value].slice(0, TEXT_MAX).join('') })} />}
      </Field>
    </div>
  );
}

function PositionField({ value, onChange, disabled }: { value: string; onChange: (v: string) => void; disabled?: boolean }) {
  const { t } = useI18n();
  return (
    <Field label={t('admin.osm_position')}>
      {(id) => <Select id={id} value={value} disabled={disabled} onChange={(e) => onChange(e.target.value)}>{POSITIONS.map((p) => <option key={p} value={p}>{t(`admin.osm_pos_${p.replace('-', '_')}`)}</option>)}</Select>}
    </Field>
  );
}

/** Things found by typing, shown as chips. */
function SearchChips({ id, value, onChange, search, placeholder, disabled }: {
  id: string; value: Named[]; onChange: (v: Named[]) => void; search: (q: string) => Promise<Named[]>; placeholder: string; disabled?: boolean;
}) {
  const { t } = useI18n();
  return (
    <div className="space-y-2">
      <ComboBox<Named> id={id} value={null} onChange={(x) => { if (x && !value.some((v) => v.id === x.id)) onChange([...value, x]); }} search={search} minChars={1} disabled={disabled}
        getKey={(x) => x.id} getLabel={(x) => x.name} placeholder={placeholder} emptyLabel={t('admin.osm_nothing_found')} />
      {value.length > 0 && (
        <div className="flex flex-wrap gap-1.5">
          {value.map((x) => (
            <span key={x.id} className="inline-flex max-w-full items-center gap-1 rounded-md bg-surface-3 py-0.5 pr-1 pl-2 text-[13px] text-text">
              <span className="truncate">{x.name}</span>
              {!disabled && <button type="button" className="rounded p-0.5 text-muted hover:text-text" aria-label={t('admin.osm_remove', { name: x.name })} onClick={() => onChange(value.filter((v) => v.id !== x.id))}><X className="size-3.5" /></button>}
            </span>
          ))}
        </div>
      )}
    </div>
  );
}

type Look = { state: 'waiting' | 'sent' | 'shown' | 'refused' | 'clip' | 'none'; reason: string };
const REASONS = ['radio', 'codec', 'weak', 'size', 'ffmpeg', 'direct', 'keys', 'slow', 'time'];

/** "Show on a line now": a look at it on a line of the operator's own, and what became of it. */
function ShowModal({ card, name, onClose }: { card: number; name: string; onClose: () => void }) {
  const { t } = useI18n();
  const [line, setLine] = useState<User | null>(null);
  const [asked, setAsked] = useState<{ id: number; watching: boolean; can: boolean; at: number } | null>(null);
  const look = useQuery({
    queryKey: ['cards-look', asked?.id, asked?.at], enabled: !!asked, queryFn: () => api<Look>('GET', `/api/admin/cards/show/${asked!.id}`),
    refetchInterval: (q) => (['shown', 'refused', 'none'].includes(q.state.data?.state ?? '') ? false : 2000),
  });
  const answer = (): { tone: 'danger' | 'info' | 'success' | 'warning'; text: string } | null => {
    if (!asked) return null;
    if (look.isError) return { tone: 'danger', text: errorMessage(look.error) };
    const { state, reason } = look.data ?? { state: 'waiting', reason: '' };
    if (state === 'shown') return { tone: 'success', text: t('admin.osm_look_shown') };
    if (state === 'sent') return { tone: 'info', text: t('admin.osm_look_sent') };
    if (state === 'clip') return { tone: 'info', text: t('admin.osm_look_clip') };
    if (state === 'refused' || state === 'none') return { tone: 'warning', text: REASONS.includes(reason) ? t(`admin.osm_why_${reason}`) : t('admin.osm_why_other', { reason: reason || '–' }) };
    return { tone: 'info', text: t(!asked.watching ? 'admin.osm_show_waits' : asked.can ? 'admin.osm_show_soon' : 'admin.osm_show_cannot') };
  };
  const a = answer();
  return (
    <FormModal title={t('admin.osm_show')} description={t('admin.osm_show_sub', { name })} onClose={onClose} submitLabel={t('admin.osm_show_do')} submitIcon={<Play />} submitDisabled={!line} success={false}
      onSubmit={async () => {
        const r = await api<{ id: number; watching: boolean; can: boolean }>('POST', '/api/admin/cards/show', { card, line: line!.username });
        setAsked({ ...r, at: Date.now() });
        return false; // the answer comes here
      }}>
      <div className="space-y-4">
        <Field label={t('admin.osm_line')} hint={t('admin.osm_show_hint')} required>
          {(id) => <ComboBox<User> id={id} value={line} onChange={(u) => { setLine(u); setAsked(null); }} search={(q) => searchLines(q, 25)} getKey={(u) => u.id} getLabel={(u) => u.username} placeholder={t('admin.osm_line_ph')} emptyLabel={t('admin.osm_nothing_found')} />}
        </Field>
        {a && <Alert tone={a.tone}>{a.text}</Alert>}
      </div>
    </FormModal>
  );
}

/** What the resellers wrote: their customers see it instead of the operator's. */
function ResellerReminders({ list }: { list: ResellerReminder[] }) {
  const { t, lang } = useI18n();
  const columns: Column<ResellerReminder>[] = [
    { key: 'name', header: t('admin.osm_own_reseller'), cell: (o) => <span className="font-medium text-text">{o.name}</span> },
    { key: 'text', header: t('admin.osm_own_text'), cell: (o) => <span className="line-clamp-2 text-[13px]">{o.texts[lang] || o.texts[filled(o.texts)[0]] || t('admin.osm_own_yours')}</span> },
    { key: 'url', header: t('admin.osm_rem_url'), cell: (o) => <span className="text-[13px] break-all">{o.url || '–'}</span> },
    { key: 'state', header: t('admin.osm_state'), cell: (o) => <Badge tone={o.allowed ? 'success' : 'neutral'}>{t(o.allowed ? 'admin.osm_own_used' : 'admin.osm_own_off')}</Badge> },
  ];
  return (
    <Card>
      <CardHeader icon={<Users />} accent="violet" title={t('admin.osm_own_list')} description={t('admin.osm_own_list_sub')} />
      <DataTable rows={list} columns={columns} rowKey={(o) => o.id} />
    </Card>
  );
}

type Draft = Omit<Announcement, 'id' | 'viewers' | 'shows' | 'audience'> & { id?: number; audience: Omit<Audience, 'channels'>; channels: Named[] };

function toDraft(c: Announcement | undefined, names: CardsState['names']): Draft {
  const ids = (k: Exclude<keyof Audience, 'countries'>) => ((c?.audience[k] ?? []) as number[]);
  return {
    id: c?.id, name: c?.name ?? '', texts: c?.texts ?? {}, starts_at: c?.starts_at ?? null, ends_at: c?.ends_at ?? null, per_day: c?.per_day ?? 1, seconds: c?.seconds ?? 10,
    position: c?.position ?? 'bottom', enabled: c?.enabled ?? false,
    audience: { packages: ids('packages'), bouquets: ids('bouquets'), resellers: ids('resellers'), servers: ids('servers'), countries: (c?.audience.countries ?? []) as string[] },
    channels: ids('channels').map((id) => names.channels.find((n) => n.id === id) ?? { id, name: `#${id}` }),
  };
}

const toBody = ({ id: _, channels, ...d }: Draft) => ({ ...d, audience: { ...d.audience, channels: channels.map((c) => c.id) } });

function AnnouncementModal({ card, state, onClose }: { card?: Announcement; state: CardsState; onClose: () => void }) {
  const { t, lang: ui } = useI18n();
  const qc = useQueryClient();
  const packages = usePackages();
  const bouquets = useBouquets();
  const [d, setD] = useState(() => toDraft(card, state.names));
  const [lang, setLang] = useState<Lang>(() => filled(card?.texts ?? {})[0] ?? (LANGS.find((l) => l === ui) ?? 'en'));
  const [from, setFrom] = useState(toLocalInput(d.starts_at));
  const [to, setTo] = useState(toLocalInput(d.ends_at));
  const set = (p: Partial<Draft>) => setD((x) => ({ ...x, ...p }));
  const aud = (p: Partial<Draft['audience']>) => setD((x) => ({ ...x, audience: { ...x.audience, ...p } }));
  const a = d.audience;
  const everyone = t('admin.osm_all');
  return (
    <FormModal title={card ? t('admin.osm_edit') : t('admin.osm_new')} width={860} onClose={onClose} submitDisabled={!d.name.trim() || filled(d.texts).length === 0}
      onSubmit={async () => {
        const body = toBody({ ...d, name: d.name.trim(), starts_at: from ? fromLocalInput(from) : null, ends_at: to ? fromLocalInput(to) : null });
        await api(card ? 'PUT' : 'POST', card ? `/api/admin/cards/${card.id}` : '/api/admin/cards', body);
        await qc.invalidateQueries({ queryKey: ['cards'] });
      }}>
      <div className="space-y-5">
        <div className="grid items-start gap-5 md:grid-cols-2">
          <div className="space-y-4">
            <Field label={t('admin.osm_name')} hint={t('admin.osm_name_hint')} required>{(id) => <Input id={id} value={d.name} maxLength={80} onChange={(e) => set({ name: e.target.value })} />}</Field>
            <TextFields texts={d.texts} onChange={(texts) => set({ texts })} lang={lang} onLang={setLang} hint={t('admin.osm_text_hint')} />
          </div>
          <div className="space-y-4">
            <Preview text={d.texts[lang] ?? ''} address="" position={d.position} />
            <PositionField value={d.position} onChange={(position) => set({ position })} />
          </div>
        </div>
        <div className="grid items-start gap-4 border-t border-border pt-4 sm:grid-cols-2">
          <Field label={t('admin.osm_from')} hint={t('admin.osm_from_hint')}>{(id) => <Input id={id} type="datetime-local" value={from} onChange={(e) => setFrom(e.target.value)} />}</Field>
          <Field label={t('admin.osm_to')} hint={t('admin.osm_to_hint')}>{(id) => <Input id={id} type="datetime-local" value={to} onChange={(e) => setTo(e.target.value)} />}</Field>
          <NumberField label={t('admin.osm_per_day')} hint={t('admin.osm_per_day_hint')} value={d.per_day} onChange={(per_day) => set({ per_day })} min={1} max={24} />
          <NumberField label={t('admin.osm_seconds')} hint={t('admin.osm_seconds_hint')} value={d.seconds} onChange={(seconds) => set({ seconds })} min={5} max={30} suffix={t('admin.osm_s')} />
        </div>
        <div className="space-y-4 border-t border-border pt-4">
          <div>
            <h3 className="text-sm font-semibold text-text">{t('admin.osm_audience')}</h3>
            <p className="mt-0.5 text-[13px] text-muted">{t('admin.osm_audience_sub')}</p>
          </div>
          <div className="grid items-start gap-4 sm:grid-cols-2">
            <Field label={t('admin.osm_packages')}>{() => <MultiSelect options={(packages.data ?? []).map((p) => ({ id: p.id, label: p.name }))} value={a.packages} onChange={(v) => aud({ packages: v })} placeholder={everyone} removeLabel={t('admin.remove')} />}</Field>
            <Field label={t('admin.osm_bouquets')}>{() => <MultiSelect options={(bouquets.data ?? []).map((b) => ({ id: b.id, label: b.name }))} value={a.bouquets} onChange={(v) => aud({ bouquets: v })} placeholder={everyone} removeLabel={t('admin.remove')} />}</Field>
            <Field label={t('admin.osm_resellers')}>{() => <MultiSelect options={options(state.names.resellers)} value={a.resellers} onChange={(v) => aud({ resellers: v })} placeholder={everyone} removeLabel={t('admin.remove')} />}</Field>
            <Field label={t('admin.osm_servers')} hint={t('admin.osm_servers_hint')}>{() => <MultiSelect options={options(state.names.servers)} value={a.servers} onChange={(v) => aud({ servers: v })} placeholder={everyone} removeLabel={t('admin.remove')} />}</Field>
            <Field label={t('admin.osm_countries')} hint={t('admin.osm_countries_hint')}>{() => <CountryPicker value={a.countries} onChange={(v) => aud({ countries: v })} />}</Field>
            <Field label={t('admin.osm_channels')}>
              {(id) => <SearchChips id={id} value={d.channels} onChange={(channels) => set({ channels })} search={(q) => api<Named[]>('GET', `/api/admin/cards/channels?q=${encodeURIComponent(q)}`)} placeholder={everyone} />}
            </Field>
          </div>
        </div>
        <div className="border-t border-border pt-4">
          <Switch checked={d.enabled} onChange={(enabled) => set({ enabled })} label={t('admin.osm_enabled')} description={t('admin.osm_enabled_hint')} />
        </div>
      </div>
    </FormModal>
  );
}

function stateOf(c: Announcement): { key: string; tone: Tone } {
  const now = new Date();
  if (!c.enabled) return { key: 'off', tone: 'neutral' };
  if (c.ends_at && new Date(c.ends_at) <= now) return { key: 'ended', tone: 'neutral' };
  if (c.starts_at && new Date(c.starts_at) > now) return { key: 'planned', tone: 'info' };
  return { key: 'on', tone: 'success' };
}

function Announcements({ state, onNew, onEdit }: { state: CardsState; onNew: () => void; onEdit: (c: Announcement) => void }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const del = useDeleteAction();
  const toastError = useToastError();
  const [show, setShow] = useState<Announcement | null>(null);
  const toggle = async (c: Announcement) => {
    try {
      await api('PUT', `/api/admin/cards/${c.id}`, { ...toBody(toDraft(c, state.names)), enabled: !c.enabled });
      await qc.invalidateQueries({ queryKey: ['cards'] });
    } catch (e) { toastError(e); }
  };
  const audience = (c: Announcement) => (['packages', 'bouquets', 'resellers', 'servers', 'countries', 'channels'] as const).filter((k) => (c.audience[k] ?? []).length > 0).map((k) => t(`admin.osm_${k}`)).join(', ') || t('admin.osm_everyone');
  const columns: Column<Announcement>[] = [
    { key: 'name', header: t('admin.osm_name'), cell: (c) => (
      <div className="min-w-0">
        <div className="truncate font-medium text-text">{c.name}</div>
        <div className="line-clamp-1 text-[13px] text-muted">{c.texts[lang] || c.texts[filled(c.texts)[0]]}</div>
      </div>
    ) },
    { key: 'state', header: t('admin.osm_state'), cell: (c) => { const s = stateOf(c); return <Badge tone={s.tone}>{t(`admin.osm_state_${s.key}`)}</Badge>; } },
    { key: 'when', header: t('admin.osm_when'), hideBelow: 'lg', cell: (c) => <span className="tabular text-[13px]">{c.starts_at || c.ends_at ? `${c.starts_at ? dateTime(c.starts_at) : '…'} – ${c.ends_at ? dateTime(c.ends_at) : '…'}` : t('admin.osm_always')}</span> },
    { key: 'audience', header: t('admin.osm_audience'), hideBelow: 'xl', cell: (c) => <span className="text-[13px]">{audience(c)}</span> },
    { key: 'seen', header: t('admin.osm_seen'), align: 'right', cell: (c) => <span className="tabular" title={t('admin.osm_shows', { n: c.shows.toLocaleString(lang) })}>{c.viewers.toLocaleString(lang)}</span> },
  ];
  if (canWrite) columns.push(actionsColumn(t('admin.actions'), (c) => (
    <div className="flex items-center justify-end gap-2">
      <Switch checked={c.enabled} onChange={() => void toggle(c)} label={<span className="sr-only">{t('admin.osm_enabled')}</span>} />
      <Menu label={t('admin.actions')} items={[
        { label: t('admin.osm_show'), icon: <Play />, onSelect: () => setShow(c) },
        { label: t('admin.edit'), icon: <Pencil />, onSelect: () => onEdit(c) },
        { label: t('admin.delete'), icon: <Trash2 />, danger: true, onSelect: () => void del({ title: t('admin.osm_delete', { name: c.name }), description: t('admin.osm_delete_sub'),
          action: async () => { await api('DELETE', `/api/admin/cards/${c.id}`); await qc.invalidateQueries({ queryKey: ['cards'] }); } }) },
      ]} />
    </div>
  ), 'w-28'));
  return (
    <Card>
      <CardHeader icon={<Megaphone />} accent="violet" title={t('admin.osm_announcements')} description={t('admin.osm_announcements_sub')} />
      <DataTable rows={state.cards} columns={columns} rowKey={(c) => c.id} onRowClick={canWrite ? onEdit : undefined}
        empty={<EmptyState icon={<Megaphone />} title={t('admin.osm_empty')} description={t('admin.osm_empty_sub')} action={canWrite ? <Button icon={<Plus />} onClick={onNew}>{t('admin.osm_new')}</Button> : undefined} />} />
      {show && <ShowModal card={show.id} name={show.name} onClose={() => setShow(null)} />}
    </Card>
  );
}

const daysText = (days: number[]) => days.join(', ');
/** "7, 3, 1" → numbers; null: something else stands there. */
function parseDays(s: string): number[] | null {
  const list = s.split(/[\s,;]+/).filter(Boolean);
  if (list.length > 6 || list.some((x) => !/^\d{1,2}$/.test(x) || +x < 1 || +x > 60)) return null;
  return list.map(Number);
}

/** The renewal reminder and how messages reach apps that do not draw them themselves. */
function SettingsForm({ state }: { state: CardsState }) {
  const { t, lang: ui } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const packages = usePackages();
  const init = () => ({ ...state.settings.reminder, days: daysText(state.settings.reminder.days), max: state.settings.max_variants, clip: state.settings.clip_at_start, off: state.off });
  const [f, setF] = useState(init);
  const [saved, setSaved] = useState(f);
  const [lang, setLang] = useState<Lang>(LANGS.find((l) => l === ui) ?? 'en');
  const [show, setShow] = useState(false);
  const [busy, setBusy] = useState(false);
  const dirty = JSON.stringify(f) !== JSON.stringify(saved);
  const key = JSON.stringify(init());
  useEffect(() => { if (!dirty) { const v = init(); setF(v); setSaved(v); } }, [key]); // eslint-disable-line react-hooks/exhaustive-deps
  useLeaveGuard(dirty);
  const days = parseDays(f.days);
  const set = (p: Partial<typeof f>) => setF((x) => ({ ...x, ...p }));
  const ro = !canWrite;
  const standard = t('admin.osm_reminder_days');
  const save = async () => {
    if (!days) return;
    setBusy(true);
    try {
      const body = { settings: { reminder: { enabled: f.enabled, days, texts: f.texts, url: f.url.trim(), url_for_resellers: f.url_for_resellers, trials: f.trials, seconds: f.seconds, position: f.position }, max_variants: f.max, clip_at_start: f.clip },
        off: { lines: f.off.lines.map((l) => l.name), packages: f.off.packages, resellers: f.off.resellers } };
      const s = await api<CardsState>('PUT', '/api/admin/cards/settings', body);
      setSaved(f);
      qc.setQueryData(['cards'], s);
      toast(t('admin.saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  return (
    <form className="space-y-5" onSubmit={(e) => { e.preventDefault(); if (dirty && days && !busy) void save(); }}>
      <Card>
        <CardHeader icon={<BellRing />} accent="amber" title={t('admin.osm_rem_title')} description={t('admin.osm_rem_sub')}
          actions={canWrite ? <Button size="sm" icon={<Play />} disabled={dirty} title={dirty ? t('admin.osm_save_first') : undefined} onClick={() => setShow(true)}>{t('admin.osm_show')}</Button> : undefined} />
        <CardBody className="space-y-5">
          <Switch checked={f.enabled} disabled={ro} onChange={(enabled) => set({ enabled })} label={t('admin.osm_rem_enabled')} description={t('admin.osm_rem_enabled_hint', { n: state.reminder.viewers.toLocaleString(ui) })} />
          <div className="grid items-start gap-5 border-t border-border pt-4 lg:grid-cols-2">
            <div className="space-y-4">
              <TextFields texts={f.texts} onChange={(texts) => set({ texts })} lang={lang} onLang={setLang} hint={t('admin.osm_rem_text_hint')} placeholder={lang === ui ? standard : undefined} disabled={ro} />
              <Field label={t('admin.osm_rem_url')} hint={t('admin.osm_rem_url_hint')}>{(id) => <Input id={id} value={f.url} disabled={ro} maxLength={80} placeholder="example.com/renew" onChange={(e) => set({ url: e.target.value })} />}</Field>
            </div>
            <div className="space-y-4">
              <Preview text={f.texts[lang]?.trim() ? f.texts[lang]! : standard} address={f.url} position={f.position} />
              <PositionField value={f.position} onChange={(position) => set({ position })} disabled={ro} />
            </div>
          </div>
          <div className="grid items-start gap-4 border-t border-border pt-4 sm:grid-cols-2">
            <Field label={t('admin.osm_rem_days')} hint={t('admin.osm_rem_days_hint')} error={days ? null : t('admin.osm_rem_days_bad')}>{(id) => <Input id={id} value={f.days} disabled={ro} inputMode="numeric" onChange={(e) => set({ days: e.target.value })} />}</Field>
            <NumberField label={t('admin.osm_seconds')} hint={t('admin.osm_seconds_hint')} value={f.seconds} onChange={(seconds) => set({ seconds })} min={5} max={30} suffix={t('admin.osm_s')} disabled={ro} />
          </div>
          <div className="space-y-4 border-t border-border pt-4">
            <Switch checked={f.url_for_resellers} disabled={ro} onChange={(url_for_resellers) => set({ url_for_resellers })} label={t('admin.osm_rem_url_all')} description={t('admin.osm_rem_url_all_hint')} />
            <Switch checked={f.trials} disabled={ro} onChange={(trials) => set({ trials })} label={t('admin.osm_rem_trials')} description={t('admin.osm_rem_trials_hint')} />
          </div>
          <div className="space-y-4 border-t border-border pt-4">
            <div>
              <h3 className="text-sm font-semibold text-text">{t('admin.osm_rem_off')}</h3>
              <p className="mt-0.5 text-[13px] text-muted">{t('admin.osm_rem_off_sub')}</p>
            </div>
            <div className="grid items-start gap-4 lg:grid-cols-3">
              <Field label={t('admin.osm_packages')}>{() => <MultiSelect disabled={ro} options={(packages.data ?? []).map((p) => ({ id: p.id, label: p.name }))} value={f.off.packages} onChange={(v) => set({ off: { ...f.off, packages: v } })} placeholder={t('admin.osm_none')} removeLabel={t('admin.remove')} />}</Field>
              <Field label={t('admin.osm_resellers')}>{() => <MultiSelect disabled={ro} options={options(state.names.resellers)} value={f.off.resellers} onChange={(v) => set({ off: { ...f.off, resellers: v } })} placeholder={t('admin.osm_none')} removeLabel={t('admin.remove')} />}</Field>
              <Field label={t('admin.osm_lines')}>
                {(id) => <SearchChips id={id} value={f.off.lines} disabled={ro} onChange={(lines) => set({ off: { ...f.off, lines } })} search={(q) => searchLines(q, 25).then((l) => l.map((u) => ({ id: u.id, name: u.username })))} placeholder={t('admin.osm_none')} />}
              </Field>
            </div>
          </div>
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<SlidersHorizontal />} accent="slate" title={t('admin.osm_apps_title')} description={t('admin.osm_apps_sub')} />
        <CardBody className="space-y-5">
          <NumberField label={t('admin.osm_max')} hint={t('admin.osm_max_hint')} value={f.max} onChange={(max) => set({ max })} min={1} max={8} disabled={ro} />
          <div className="border-t border-border pt-4">
            <Switch checked={f.clip} disabled={ro} onChange={(clip) => set({ clip })} label={t('admin.osm_clip')} description={t('admin.osm_clip_hint')} />
          </div>
        </CardBody>
      </Card>
      {canWrite && <FormBar autoHide dirty={dirty} saving={busy} disabled={!dirty || !days} onDiscard={() => setF(saved)} />}
      {show && <ShowModal card={0} name={t('admin.osm_rem_title')} onClose={() => setShow(false)} />}
    </form>
  );
}

interface Own { allowed: boolean; texts: Texts; url: string; inherited: { texts: Texts | null; url: string; position: string } }

/** A reseller's own reminder: text and address; the rest is the operator's. */
function OwnReminder() {
  const { t, lang: ui } = useI18n();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const q = useQuery({ queryKey: ['cards-own'], queryFn: () => api<Own>('GET', '/api/admin/cards/own') });
  const [f, setF] = useState<Own | null>(null);
  const [lang, setLang] = useState<Lang>(LANGS.find((l) => l === ui) ?? 'en');
  const [busy, setBusy] = useState(false);
  const d = f ?? q.data;
  const dirty = !!f && JSON.stringify(f) !== JSON.stringify(q.data);
  useLeaveGuard(dirty);
  const save = async () => {
    setBusy(true);
    try {
      qc.setQueryData(['cards-own'], await api<Own>('PUT', '/api/admin/cards/own', { texts: d!.texts, url: d!.url.trim() }));
      setF(null);
      toast(t('admin.saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  // as the lines will see it: a text of the reseller's in any language, else the operator's, else the panel's
  const texts: Texts = d && filled(d.texts).length > 0 ? d.texts : d?.inherited.texts ?? {};
  const shown = texts[lang]?.trim() || texts.en?.trim() || texts[filled(texts)[0]] || t('admin.osm_reminder_days');
  return (
    <div className="space-y-5">
      <PageHeader title={t('admin.osm_own_title')} description={t('admin.osm_own_sub')} />
      {q.isError && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {q.isLoading && <Skeleton className="h-64" />}
      {d && !d.allowed && <EmptyState icon={<BellRing />} title={t('admin.osm_own_title')} description={t('error.cards_right_off')} />}
      {d?.allowed && (
        <Card>
          <form onSubmit={(e) => { e.preventDefault(); if (dirty && !busy) void save(); }}>
            <CardHeader icon={<BellRing />} accent="amber" title={t('admin.osm_rem_title')} description={t('admin.osm_own_card')} />
            <CardBody>
              <div className="grid items-start gap-5 lg:grid-cols-2">
                <div className="space-y-4">
                  <TextFields texts={d.texts} onChange={(texts) => setF({ ...d, texts })} lang={lang} onLang={setLang} hint={t('admin.osm_rem_text_hint')} placeholder={filled(d.texts).length === 0 ? shown : undefined} />
                  <Field label={t('admin.osm_rem_url')} hint={t(d.inherited.url ? 'admin.osm_own_url_hint' : 'admin.osm_own_url_none')}>{(id) => <Input id={id} value={d.url} maxLength={80} placeholder={d.inherited.url || 'example.com/renew'} onChange={(e) => setF({ ...d, url: e.target.value })} />}</Field>
                </div>
                <Preview text={shown} address={d.url.trim() || d.inherited.url} position={d.inherited.position} />
              </div>
            </CardBody>
            <CardFooter className="flex items-center justify-end gap-2">
              {dirty && <Button onClick={() => setF(null)}>{t('ui.discard')}</Button>}
              <Button type="submit" variant="primary" loading={busy} disabled={!dirty}>{t('admin.save')}</Button>
            </CardFooter>
          </form>
        </Card>
      )}
    </div>
  );
}

export function CardsPage() {
  const { isReseller } = useAuth();
  return isReseller ? <OwnReminder /> : <StaffCards />;
}

function StaffCards() {
  const { t } = useI18n();
  const { canWrite } = useAuth();
  const q = useCards();
  const [edit, setEdit] = useState<Announcement | 'new' | null>(null);
  const d = q.data;
  const full = useMemo(() => !!d && d.cards.length >= d.max, [d]);
  return (
    <div className="space-y-5">
      <PageHeader icon={<Captions />} title={t('admin.osm_title')} description={t('admin.osm_sub')}
        actions={canWrite ? <Button variant="primary" icon={<Plus />} disabled={!d || full} title={full ? t('error.cards_full', { n: d!.max }) : undefined} onClick={() => setEdit('new')}>{t('admin.osm_new')}</Button> : undefined} />
      {q.isError && <Alert tone="danger">{errorMessage(q.error)}</Alert>}
      {q.isLoading && <><Skeleton className="h-40" /><Skeleton className="h-96" /></>}
      {d && d.servers.cannot > 0 && <Alert tone="info">{t('admin.osm_cannot', { n: d.servers.cannot })}</Alert>}
      {d && <Announcements state={d} onNew={() => setEdit('new')} onEdit={setEdit} />}
      {d && <SettingsForm state={d} />}
      {d && d.own.length > 0 && <ResellerReminders list={d.own} />}
      {d && edit && <AnnouncementModal card={edit === 'new' ? undefined : edit} state={d} onClose={() => setEdit(null)} />}
    </div>
  );
}
