import type { ReactNode } from 'react';
import { useQuery } from '@tanstack/react-query';
import {
  ArrowDown, ArrowUp, BadgeCheck, Columns3, Calendar, ChartNoAxesColumn, CircleHelp, Clock, CreditCard, Download, Film, Globe, Headset, Heart, Images, LifeBuoy, ListOrdered, Lock, Mail,
  MonitorSmartphone, MousePointerClick, Newspaper, PanelTop, Plus, Rows3, Shield, Signal, Star, Tags, Text, Trash2, Trophy, Tv, Wallet, Zap,
} from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { COUNTRY_CODES, countryName } from '../../lib/countries';
import { Alert, Button, Checkbox, Field, Input, MultiSelect, Select, Switch, cn } from '../../components/ui';
import { sfApi, type DemoPurpose, type L, type SFSection } from './api';
import { AssetField, HERO_STYLES, LField, POST_KINDS, RichText, useEditLang, type EditorApi } from './shared';

// The form of every section type (storefront/sections.go): what a section of
// that type holds, per language where it is text. A section's data is kept
// as the object the server sent; the forms change the fields they know.

// eslint-disable-next-line @typescript-eslint/no-explicit-any
type Data = Record<string, any>;
interface FormProps { data: Data; set: (patch: Data) => void; ed: EditorApi; ro: boolean }

export const SECTION_ICON: Record<string, ReactNode> = {
  hero: <PanelTop />, features: <Rows3 />, pricing: <Tags />, compare: <Columns3 />, stats: <ChartNoAxesColumn />, logos: <Images />, devices: <MonitorSmartphone />, how: <ListOrdered />,
  faq: <CircleHelp />, troubleshoot: <LifeBuoy />, reviews: <Star />, payment: <CreditCard />, richtext: <Text />, cta: <MousePointerClick />, contact: <Mail />, channels: <Tv />, posts: <Newspaper />,
};
const FEATURE_ICON: Record<string, ReactNode> = {
  tv: <Tv />, film: <Film />, bolt: <Zap />, shield: <Shield />, globe: <Globe />, devices: <MonitorSmartphone />, clock: <Clock />, headset: <Headset />, star: <Star />,
  wallet: <Wallet />, signal: <Signal />, download: <Download />, calendar: <Calendar />, trophy: <Trophy />, heart: <Heart />, lock: <Lock />,
};
const DEVICE_KINDS = ['smarttv', 'android', 'ios', 'mag', 'pc', 'firestick'];
const STAT_KINDS = ['channels', 'movies', 'series', 'countries'];
const TARGETS = ['pricing', 'trial', 'contact', 'url'];
const COMPARE_ROWS = ['price', 'monthly', 'connections', 'channels', 'features', 'first_only'];
/** The server's limits of a section's texts, in characters (storefront/sections.go): headlines and labels, paragraphs. */
const SHORT = 200, TEXT = 2000;

/** What a new section of a type starts with. */
export function blankSection(type: string): Data {
  switch (type) {
    case 'hero': return { headline: {}, subline: {}, cta_label: {}, cta_target: 'pricing' };
    case 'features': return { title: {}, items: [{ icon: 'tv', title: {}, text: {} }, { icon: 'bolt', title: {}, text: {} }, { icon: 'shield', title: {}, text: {} }] };
    case 'pricing': return { title: {}, intro: {} };
    case 'compare': return { title: {}, intro: {} };
    case 'stats': return { show: ['channels', 'movies', 'series'] };
    case 'logos': return { title: {}, source: 'main' };
    case 'devices': return { title: {}, items: DEVICE_KINDS.slice(0, 4).map((kind) => ({ kind, note: {} })) };
    case 'how': return { title: {}, steps: [{ title: {}, text: {} }, { title: {}, text: {} }, { title: {}, text: {} }] };
    case 'faq': return { title: {}, items: [{ q: {}, a: {} }] };
    case 'troubleshoot': return { title: {}, intro: {}, items: [{ problem: {}, first: {} }] };
    case 'richtext': return { title: {}, html: {} };
    case 'cta': return { headline: {}, text: {}, button: {}, target: 'pricing' };
    case 'contact': return { title: {}, intro: {}, form: true };
    case 'channels': return { title: {}, intro: {} };
    case 'posts': return { title: {}, kind: '' };
    default: return { title: {} };
  }
}

/** The line that names a section in the list: its headline or title in the language being edited. */
export function sectionSummary(sec: SFSection, lang: string, def: string): string {
  const d = (sec.data ?? {}) as Data;
  const m: L | undefined = d.headline ?? d.title;
  return (m?.[lang] || m?.[def] || m?.en || '').trim();
}

/** A list of entries (feature points, steps, questions): add, take off, move. */
function Items<T>({ items, onChange, render, blank, addLabel, max, ro }: {
  items: T[] | undefined; onChange: (v: T[]) => void; render: (item: T, set: (patch: Partial<T>) => void, i: number) => ReactNode; blank: () => T; addLabel: string; max: number; ro: boolean;
}) {
  const { t } = useI18n();
  const list = items ?? [];
  const move = (i: number, by: -1 | 1) => { const n = [...list]; [n[i], n[i + by]] = [n[i + by], n[i]]; onChange(n); };
  return (
    <div className="space-y-3">
      {list.map((it, i) => (
        <div key={i} className="rounded-md border border-border bg-surface-2/50 p-3">
          <div className="mb-2 flex items-center gap-1">
            <span className="tabular mr-auto text-xs font-semibold text-muted">{i + 1}</span>
            <Button size="icon-sm" variant="ghost" icon={<ArrowUp />} disabled={ro || i === 0} aria-label={t('admin.move_up')} title={t('admin.move_up')} onClick={() => move(i, -1)} />
            <Button size="icon-sm" variant="ghost" icon={<ArrowDown />} disabled={ro || i === list.length - 1} aria-label={t('admin.move_down')} title={t('admin.move_down')} onClick={() => move(i, 1)} />
            <Button size="icon-sm" variant="danger-ghost" icon={<Trash2 />} disabled={ro} aria-label={t('admin.remove')} title={t('admin.remove')} onClick={() => onChange(list.filter((_, j) => j !== i))} />
          </div>
          <div className="space-y-3">{render(it, (patch) => onChange(list.map((x, j) => (j === i ? { ...x, ...patch } : x))), i)}</div>
        </div>
      ))}
      {list.length < max && <Button size="sm" icon={<Plus />} disabled={ro} onClick={() => onChange([...list, blank()])}>{addLabel}</Button>}
    </div>
  );
}

function Target({ value, url, onValue, onUrl, ro }: { value: string; url: string; onValue: (v: string) => void; onUrl: (v: string) => void; ro: boolean }) {
  const { t } = useI18n();
  const bad = value === 'url' && !!url && !(url.startsWith('https://') || (url.startsWith('/') && !url.startsWith('//')));
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <Field label={t('admin.sf_f_target')}>{(id) => <Select id={id} disabled={ro} value={value || 'pricing'} onChange={(e) => onValue(e.target.value)}>{TARGETS.map((x) => <option key={x} value={x}>{t(`admin.sf_target_${x}`)}</option>)}</Select>}</Field>
      {value === 'url' && <Field label={t('admin.sf_f_url')} error={bad ? t('admin.sf_f_url_bad') : null} hint={t('admin.sf_f_url_hint')}>{(id) => <Input id={id} disabled={ro} value={url} placeholder="https://… /pricing" onChange={(e) => onUrl(e.target.value.trim())} />}</Field>}
    </div>
  );
}

function MaxField({ value, onChange, ro, max = 60 }: { value: number | undefined; onChange: (n: number) => void; ro: boolean; max?: number }) {
  const { t } = useI18n();
  return <Field label={t('admin.sf_f_max')} hint={t('admin.sf_f_max_hint')}>{(id) => <Input id={id} type="number" min={0} max={max} className="w-28" disabled={ro} value={value || ''} onChange={(e) => onChange(Math.max(0, Math.min(max, Number(e.target.value) || 0)))} />}</Field>;
}

function HeroForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  const b: Data = data.b ?? {};
  const setB = (patch: Data) => set({ b: { headline: {}, subline: {}, cta_label: {}, ...b, ...patch } });
  return (
    <>
      <LField label={t('admin.sf_f_headline')} value={data.headline} onChange={(v) => set({ headline: v })} disabled={ro} max={SHORT} />
      <LField label={t('admin.sf_f_subline')} value={data.subline} onChange={(v) => set({ subline: v })} rows={2} disabled={ro} max={TEXT} />
      <LField label={t('admin.sf_f_button')} value={data.cta_label} onChange={(v) => set({ cta_label: v })} disabled={ro} max={SHORT} />
      <Target value={data.cta_target} url={data.cta_url ?? ''} onValue={(v) => set({ cta_target: v })} onUrl={(v) => set({ cta_url: v })} ro={ro} />
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.sf_tok_hero_style')} hint={t('admin.sf_f_hero_style_hint')}>
          {(id) => <Select id={id} disabled={ro} value={data.style ?? ''} onChange={(e) => set({ style: e.target.value })}>
            <option value="">{t('admin.sf_f_theme_default')}</option>
            {HERO_STYLES.map((x) => <option key={x} value={x}>{t(`admin.sf_hero_${x}`)}</option>)}
          </Select>}
        </Field>
        <AssetField sfID={ed.sf.id} theme={ed.sf.theme_id} kind="hero" purposes={['hero']} label={t('admin.sf_f_image')} hint={t('admin.sf_f_image_hint')} value={data.image ?? ''} onChange={(v) => set({ image: v })} disabled={ro} />
      </div>
      <div>
        <p className="mb-2 text-[13px] font-medium text-text-2">{t('admin.sf_f_badges')}</p>
        <Items<L> items={data.badges} onChange={(v) => set({ badges: v })} blank={() => ({})} addLabel={t('admin.sf_f_badge_add')} max={6} ro={ro}
          render={(it, _set, i) => <LField label={t('admin.sf_f_badge')} value={it} onChange={(v) => set({ badges: (data.badges as L[]).map((x, j) => (j === i ? v : x)) })} disabled={ro} max={SHORT} />} />
      </div>
      <div className="space-y-4 rounded-md border border-border p-4">
        <Switch checked={!!data.ab} disabled={ro} onChange={(v) => set(v ? { ab: true, b: { headline: {}, subline: {}, cta_label: {}, ...b } } : { ab: false })} label={t('admin.sf_f_ab')} description={t('admin.sf_f_ab_hint')} />
        {data.ab && (
          <>
            <LField label={t('admin.sf_f_ab_headline')} value={b.headline} onChange={(v) => setB({ headline: v })} disabled={ro} max={SHORT} />
            <LField label={t('admin.sf_f_ab_subline')} value={b.subline} onChange={(v) => setB({ subline: v })} rows={2} disabled={ro} max={TEXT} />
            <LField label={t('admin.sf_f_ab_button')} value={b.cta_label} onChange={(v) => setB({ cta_label: v })} disabled={ro} max={SHORT} hint={t('admin.sf_f_ab_empty')} />
          </>
        )}
      </div>
    </>
  );
}

function Title({ data, set, ro }: Pick<FormProps, 'data' | 'set' | 'ro'>) {
  const { t } = useI18n();
  return <LField label={t('admin.sf_f_title')} value={data.title} onChange={(v) => set({ title: v })} disabled={ro} max={SHORT} />;
}

/** The picture of a section that has no image of its own kind, drawn above its content, and what a screen reader says of it; the library lists the demo pictures of the purposes given first. */
function Picture({ data, set, ed, ro, purposes }: FormProps & { purposes: DemoPurpose[] }) {
  const { t } = useI18n();
  return (
    <div className="grid gap-4 sm:grid-cols-2">
      <AssetField sfID={ed.sf.id} theme={ed.sf.theme_id} kind="section" purposes={purposes} label={t('admin.sf_f_picture')} hint={t('admin.sf_f_picture_hint')} value={data.image ?? ''} onChange={(v) => set({ image: v })} disabled={ro} />
      {data.image && <LField label={t('admin.sf_f_picture_alt')} hint={t('admin.sf_f_picture_alt_hint')} value={data.image_alt} onChange={(v) => set({ image_alt: v })} disabled={ro} max={SHORT} />}
    </div>
  );
}

function FeaturesForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  type Item = { icon: string; title: L; text: L };
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <Items<Item> items={data.items} onChange={(v) => set({ items: v })} blank={() => ({ icon: 'star', title: {}, text: {} })} addLabel={t('admin.sf_f_feature_add')} max={12} ro={ro}
        render={(it, setIt) => (
          <>
            <div role="radiogroup" aria-label={t('admin.sf_f_icon')} className="flex flex-wrap gap-1">
              {ed.icons.map((ic) => (
                <button key={ic} type="button" role="radio" aria-checked={it.icon === ic} aria-label={ic} title={ic} disabled={ro} onClick={() => setIt({ icon: ic })}
                  className={cn('grid size-8 place-items-center rounded-md border [&_svg]:size-4', it.icon === ic ? 'border-primary bg-primary-soft text-primary' : 'border-transparent text-text-2 hover:bg-surface-3')}>
                  {FEATURE_ICON[ic] ?? <BadgeCheck />}
                </button>
              ))}
            </div>
            <LField label={t('admin.sf_f_title')} value={it.title} onChange={(v) => setIt({ title: v })} disabled={ro} max={SHORT} />
            <LField label={t('admin.sf_f_text')} value={it.text} onChange={(v) => setIt({ text: v })} rows={2} disabled={ro} max={TEXT} />
          </>
        )} />
      <Picture data={data} set={set} ed={ed} ro={ro} purposes={['features']} />
    </>
  );
}

function PricingForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  const offer = useQuery({ queryKey: ['storefront-offer', ed.sf.id], queryFn: () => sfApi.offer(ed.sf.id) }).data;
  const sold = (offer?.packages ?? []).filter((p) => p.sold);
  return (
    <>
      <Alert tone="info">{t('admin.sf_f_pricing_note')} <button type="button" className="font-medium text-primary underline" onClick={() => ed.jump({ tab: 'offer' })}>{t('admin.sf_tab_offer')}</button></Alert>
      <Title data={data} set={set} ro={ro} />
      <LField label={t('admin.sf_f_intro')} value={data.intro} onChange={(v) => set({ intro: v })} rows={2} disabled={ro} max={TEXT} />
      <Field label={t('admin.sf_f_pricing_cats')} hint={t('admin.sf_f_pricing_cats_hint')}>
        {() => <MultiSelect disabled={ro} options={(offer?.categories ?? []).map((c) => ({ id: c.id, label: c.name }))} value={data.category_ids ?? []} onChange={(ids) => set({ category_ids: ids })} placeholder={t('admin.sf_all_categories')} />}
      </Field>
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.sf_f_highlight')}>
          {(id) => <Select id={id} disabled={ro} value={data.highlight_package_id ?? 0} onChange={(e) => set({ highlight_package_id: Number(e.target.value) })}>
            <option value={0}>{t('admin.sf_f_highlight_none')}</option>
            {sold.map((p) => <option key={p.id} value={p.id}>{p.name}</option>)}
          </Select>}
        </Field>
        <MaxField value={data.max} onChange={(n) => set({ max: n })} ro={ro} />
      </div>
      <Switch checked={!!data.show_compare} disabled={ro} onChange={(v) => set({ show_compare: v })} label={t('admin.sf_f_compare')} description={t('admin.sf_f_compare_hint')} />
      <Switch checked={!!data.by_term} disabled={ro} onChange={(v) => set({ by_term: v })} label={t('admin.sf_f_by_term')} description={t('admin.sf_f_by_term_hint')} />
    </>
  );
}

function CompareForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  const offer = useQuery({ queryKey: ['storefront-offer', ed.sf.id], queryFn: () => sfApi.offer(ed.sf.id) }).data;
  const rows: string[] = data.rows ?? [];
  return (
    <>
      <Alert tone="info">{t('admin.sf_f_cmp_note')} <button type="button" className="font-medium text-primary underline" onClick={() => ed.jump({ tab: 'offer' })}>{t('admin.sf_tab_offer')}</button></Alert>
      <Title data={data} set={set} ro={ro} />
      <LField label={t('admin.sf_f_intro')} value={data.intro} onChange={(v) => set({ intro: v })} rows={2} disabled={ro} max={TEXT} />
      <Field label={t('admin.sf_f_pricing_cats')} hint={t('admin.sf_f_pricing_cats_hint')}>
        {() => <MultiSelect disabled={ro} options={(offer?.categories ?? []).map((c) => ({ id: c.id, label: c.name }))} value={data.category_ids ?? []} onChange={(ids) => set({ category_ids: ids })} placeholder={t('admin.sf_all_categories')} />}
      </Field>
      <fieldset>
        <legend className="mb-2 text-[13px] font-medium text-text-2">{t('admin.sf_f_cmp_rows')}</legend>
        <div className="flex flex-wrap gap-x-5 gap-y-2">
          {COMPARE_ROWS.map((k) => <Checkbox key={k} checked={rows.includes(k)} disabled={ro} label={t(`admin.sf_cmp_row_${k}`)} onChange={(v) => set({ rows: COMPARE_ROWS.filter((x) => (x === k ? v : rows.includes(x))) })} />)}
        </div>
        <p className="mt-2 text-xs text-muted">{t('admin.sf_f_cmp_rows_hint')} {t('admin.sf_f_cmp_features_hint')}</p>
      </fieldset>
    </>
  );
}

function StatsForm({ data, set, ro }: FormProps) {
  const { t } = useI18n();
  const show: string[] = data.show ?? [];
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <fieldset>
        <legend className="mb-2 text-[13px] font-medium text-text-2">{t('admin.sf_f_stats_show')}</legend>
        <div className="flex flex-wrap gap-x-5 gap-y-2">
          {STAT_KINDS.map((k) => <Checkbox key={k} checked={show.includes(k)} disabled={ro} label={t(`admin.sf_stat_${k}`)} onChange={(v) => set({ show: STAT_KINDS.filter((x) => (x === k ? v : show.includes(x))) })} />)}
        </div>
        <p className="mt-2 text-xs text-muted">{t('admin.sf_f_stats_hint')}</p>
      </fieldset>
    </>
  );
}

function LogosForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <div className="grid gap-4 sm:grid-cols-2">
        {!ed.own && (
          <Field label={t('admin.sf_f_logos_source')}>
            {(id) => <Select id={id} disabled={ro} value={data.source || 'main'} onChange={(e) => set({ source: e.target.value })}>
              <option value="main">{t('admin.sf_f_logos_main')}</option><option value="restream">{t('admin.sf_f_logos_restream')}</option>
            </Select>}
          </Field>
        )}
        <MaxField value={data.max} onChange={(n) => set({ max: n })} ro={ro} />
      </div>
      <p className="text-xs text-muted">{t('admin.sf_f_logos_hint')}</p>
    </>
  );
}

function DevicesForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  type Item = { kind: string; note: L };
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <Items<Item> items={data.items} onChange={(v) => set({ items: v })} blank={() => ({ kind: 'smarttv', note: {} })} addLabel={t('admin.sf_f_device_add')} max={DEVICE_KINDS.length} ro={ro}
        render={(it, setIt) => (
          <div className="grid gap-3 sm:grid-cols-[12rem_minmax(0,1fr)]">
            <Field label={t('admin.sf_f_device')}>{(id) => <Select id={id} disabled={ro} value={it.kind} onChange={(e) => setIt({ kind: e.target.value })}>{DEVICE_KINDS.map((k) => <option key={k} value={k}>{t(`admin.sf_device_${k}`)}</option>)}</Select>}</Field>
            <LField label={t('admin.sf_f_note')} value={it.note} onChange={(v) => setIt({ note: v })} disabled={ro} max={TEXT} />
          </div>
        )} />
      <Picture data={data} set={set} ed={ed} ro={ro} purposes={['devices']} />
    </>
  );
}

function HowForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  type Step = { title: L; text: L };
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <Items<Step> items={data.steps} onChange={(v) => set({ steps: v })} blank={() => ({ title: {}, text: {} })} addLabel={t('admin.sf_f_step_add')} max={6} ro={ro}
        render={(it, setIt) => (
          <>
            <LField label={t('admin.sf_f_title')} value={it.title} onChange={(v) => setIt({ title: v })} disabled={ro} max={SHORT} />
            <LField label={t('admin.sf_f_text')} value={it.text} onChange={(v) => setIt({ text: v })} rows={2} disabled={ro} max={TEXT} />
          </>
        )} />
      <Picture data={data} set={set} ed={ed} ro={ro} purposes={['app']} />
    </>
  );
}

function FAQForm({ data, set, ro }: FormProps) {
  const { t } = useI18n();
  type QA = { q: L; a: L };
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <Items<QA> items={data.items} onChange={(v) => set({ items: v })} blank={() => ({ q: {}, a: {} })} addLabel={t('admin.sf_f_faq_add')} max={40} ro={ro}
        render={(it, setIt) => (
          <>
            <LField label={t('admin.sf_f_question')} value={it.q} onChange={(v) => setIt({ q: v })} disabled={ro} max={300} />
            <LField label={t('admin.sf_f_answer')} value={it.a} onChange={(v) => setIt({ a: v })} rows={3} disabled={ro} max={3000} />
          </>
        )} />
    </>
  );
}

function TroubleshootForm({ data, set, ro }: FormProps) {
  const { t } = useI18n();
  type Item = { problem: L; first: L };
  return (
    <>
      <Alert tone="info">{t('admin.sf_f_trouble_hint')}</Alert>
      <Title data={data} set={set} ro={ro} />
      <LField label={t('admin.sf_f_intro')} value={data.intro} onChange={(v) => set({ intro: v })} rows={2} disabled={ro} max={TEXT} />
      <Items<Item> items={data.items} onChange={(v) => set({ items: v })} blank={() => ({ problem: {}, first: {} })} addLabel={t('admin.sf_f_problem_add')} max={10} ro={ro}
        render={(it, setIt) => (
          <>
            <LField label={t('admin.sf_f_problem')} value={it.problem} onChange={(v) => setIt({ problem: v })} disabled={ro} max={SHORT} />
            <LField label={t('admin.sf_f_first')} value={it.first} onChange={(v) => setIt({ first: v })} rows={2} disabled={ro} max={TEXT} />
          </>
        )} />
      <div>
        <p className="text-[13px] font-medium text-text-2">{t('admin.sf_f_checklist')}</p>
        <p className="mb-2 text-xs text-muted">{t('admin.sf_f_checklist_hint')}</p>
        <Items<L> items={data.checklist} onChange={(v) => set({ checklist: v })} blank={() => ({})} addLabel={t('admin.sf_f_checklist_add')} max={6} ro={ro}
          render={(it, _set, i) => <LField label={t('admin.sf_f_badge')} value={it} onChange={(v) => set({ checklist: (data.checklist as L[]).map((x, j) => (j === i ? v : x)) })} disabled={ro} max={SHORT} />} />
      </div>
    </>
  );
}

function ReviewsForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  return (
    <>
      <Alert tone="info">{t('admin.sf_f_reviews_note')} <button type="button" className="font-medium text-primary underline" onClick={() => ed.jump({ tab: 'reviews' })}>{t('admin.sf_tab_reviews')}</button></Alert>
      <Title data={data} set={set} ro={ro} />
      <MaxField value={data.max} onChange={(n) => set({ max: n })} ro={ro} max={24} />
    </>
  );
}

function PaymentForm({ data, set, ro }: FormProps) {
  const { t } = useI18n();
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <LField label={t('admin.sf_f_note')} value={data.note} onChange={(v) => set({ note: v })} rows={2} disabled={ro} max={TEXT} hint={t('admin.sf_f_payment_hint')} />
    </>
  );
}

function RichTextForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  const { lang } = useEditLang();
  const html: L = data.html ?? {};
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <div className="space-y-1.5">
        <p className="text-[13px] font-medium text-text-2">{t('admin.sf_f_text')} <span className="font-normal text-muted uppercase">· {lang}</span></p>
        {ro
          ? <div className="rounded-md border border-border p-3 text-sm" dangerouslySetInnerHTML={{ __html: html[lang] ?? '' }} />
          : <RichText key={lang} value={html[lang] ?? ''} onChange={(v) => { const next = { ...html, [lang]: v }; if (!v) delete next[lang]; set({ html: next }); }} />}
      </div>
      <Picture data={data} set={set} ed={ed} ro={ro} purposes={['app']} />
    </>
  );
}

function CTAForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  return (
    <>
      <LField label={t('admin.sf_f_headline')} value={data.headline} onChange={(v) => set({ headline: v })} disabled={ro} max={SHORT} />
      <LField label={t('admin.sf_f_text')} value={data.text} onChange={(v) => set({ text: v })} rows={2} disabled={ro} max={TEXT} />
      <LField label={t('admin.sf_f_button')} value={data.button} onChange={(v) => set({ button: v })} disabled={ro} max={SHORT} />
      <Target value={data.target} url={data.url ?? ''} onValue={(v) => set({ target: v })} onUrl={(v) => set({ url: v })} ro={ro} />
      <Picture data={data} set={set} ed={ed} ro={ro} purposes={['devices', 'features']} />
    </>
  );
}

function ContactForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  return (
    <>
      <Alert tone="info">{t('admin.sf_f_contact_note')} <button type="button" className="font-medium text-primary underline" onClick={() => ed.jump({ tab: 'legal' })}>{t('admin.sf_tab_legal')}</button></Alert>
      <Title data={data} set={set} ro={ro} />
      <LField label={t('admin.sf_f_intro')} value={data.intro} onChange={(v) => set({ intro: v })} rows={2} disabled={ro} max={TEXT} />
      <Switch checked={!!data.form} disabled={ro} onChange={(v) => set({ form: v })} label={t('admin.sf_f_contact_form')} description={t('admin.sf_f_contact_form_hint')} />
    </>
  );
}

function ChannelsForm({ data, set, ro }: FormProps) {
  const { t, lang } = useI18n();
  const picked: string[] = data.countries ?? [];
  return (
    <>
      <Title data={data} set={set} ro={ro} />
      <LField label={t('admin.sf_f_intro')} value={data.intro} onChange={(v) => set({ intro: v })} rows={2} disabled={ro} max={TEXT} />
      <Field label={t('admin.sf_f_countries')} hint={t('admin.sf_f_countries_hint')}>
        {(id) => (
          <div className="space-y-2">
            {picked.length > 0 && (
              <div className="flex flex-wrap gap-1.5">
                {picked.map((c) => (
                  <span key={c} className="inline-flex items-center gap-1 rounded-full bg-surface-3 py-0.5 pr-1 pl-2.5 text-xs font-medium text-text">
                    {countryName(c, lang)}
                    <button type="button" disabled={ro} onClick={() => set({ countries: picked.filter((x) => x !== c) })} aria-label={`${t('admin.remove')}: ${countryName(c, lang)}`} className="grid size-4 place-items-center rounded-full text-muted hover:text-danger">×</button>
                  </span>
                ))}
              </div>
            )}
            <Select id={id} disabled={ro || picked.length >= 30} value="" onChange={(e) => e.target.value && set({ countries: [...picked, e.target.value] })} className="max-w-xs">
              <option value="">{t('admin.sf_f_country_add')}</option>
              {[...COUNTRY_CODES].filter((c) => !picked.includes(c)).map((c) => [c, countryName(c, lang)] as const).sort((a, b) => a[1].localeCompare(b[1], lang)).map(([c, n]) => <option key={c} value={c}>{n}</option>)}
            </Select>
          </div>
        )}
      </Field>
      <MaxField value={data.max} onChange={(n) => set({ max: n })} ro={ro} />
    </>
  );
}

function PostsForm({ data, set, ed, ro }: FormProps) {
  const { t } = useI18n();
  return (
    <>
      <Alert tone="info">{t('admin.sf_f_posts_note')} <button type="button" className="font-medium text-primary underline" onClick={() => ed.jump({ tab: 'posts' })}>{t('admin.sf_tab_posts')}</button></Alert>
      <Title data={data} set={set} ro={ro} />
      <div className="grid gap-4 sm:grid-cols-2">
        <Field label={t('admin.sf_post_kind')}>
          {(id) => <Select id={id} disabled={ro} value={data.kind ?? ''} onChange={(e) => set({ kind: e.target.value })}>
            <option value="">{t('admin.sf_post_kind_all')}</option>
            {POST_KINDS.map((k) => <option key={k} value={k}>{t(`admin.sf_post_kind_${k}`)}</option>)}
          </Select>}
        </Field>
        <MaxField value={data.max} onChange={(n) => set({ max: n })} ro={ro} max={12} />
      </div>
    </>
  );
}

const FORMS: Record<string, (p: FormProps) => ReactNode> = {
  hero: HeroForm, features: FeaturesForm, pricing: PricingForm, compare: CompareForm, stats: StatsForm, logos: LogosForm, devices: DevicesForm, how: HowForm, faq: FAQForm, troubleshoot: TroubleshootForm,
  reviews: ReviewsForm, payment: PaymentForm, richtext: RichTextForm, cta: CTAForm, contact: ContactForm, channels: ChannelsForm, posts: PostsForm,
};

/** The form of a section, by its type. */
export function SectionForm({ sec, onData, ed }: { sec: SFSection; onData: (data: Data) => void; ed: EditorApi }) {
  const { t } = useI18n();
  const Form = FORMS[sec.type];
  const data = (sec.data ?? {}) as Data;
  if (!Form) return <Alert tone="warning">{t('admin.sf_sec_unknown', { type: sec.type })}</Alert>;
  return <div className="space-y-4"><Form data={data} set={(patch) => onData({ ...data, ...patch })} ed={ed} ro={ed.ro} /></div>;
}
