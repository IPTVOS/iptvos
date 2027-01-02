import { useI18n } from '../lib/i18n';
import type { Package, User } from '../lib/types';
import { Alert, Checkbox, Field, Select } from '../components/ui';
import { useEngineServers } from './ChannelEngineServers';
import { LEAVE, LeaveSelect, OptionGroup, sameList } from './LineRules';

// How a line is served: the stream server its viewers go to first, the output
// formats its players may ask for and what happens when all its connections
// are in use. The team sets them on a line, as defaults in a package and in a
// mass edit; a line follows its package until it gets a value of its own.

export const FORMATS = ['ts', 'hls', 'player'] as const;
export type Format = (typeof FORMATS)[number];
export const CONN_RULES = ['refuse', 'newest', 'longest', 'home', 'home_move'] as const;
export type ConnRule = (typeof CONN_RULES)[number];

/** server: 0 = none; formats: always the ticked ones (all three = no limit). */
export interface Delivery { server: number; formats: string[]; rule: string }

type Served = Pick<User, 'prefer_server' | 'out_formats' | 'conn_rule'> | Pick<Package, 'prefer_server' | 'out_formats' | 'conn_rule'>;

/** The panel keeps "all formats" as an empty list. */
const ticked = (saved?: string[]) => (saved && saved.length > 0 ? saved : [...FORMATS]);
const saved = (formats: string[]) => (FORMATS.every((f) => formats.includes(f)) ? [] : formats);

export const deliveryOf = (x?: Served): Delivery => ({ server: x?.prefer_server ?? 0, formats: ticked(x?.out_formats), rule: x?.conn_rule || 'refuse' });

export const deliveryBody = (d: Delivery) => ({ prefer_server: d.server, out_formats: saved(d.formats), conn_rule: d.rule });

export const sameDelivery = (a: Delivery, b: Delivery) => a.server === b.server && a.rule === b.rule && sameList(saved(a.formats), saved(b.formats));

/** What an edit sends: only what was changed in the form. */
export function deliveryPatch(opened: Served, d: Delivery) {
  const was = deliveryOf(opened), body = deliveryBody(d);
  const out: Partial<ReturnType<typeof deliveryBody>> = {};
  if (was.server !== d.server) out.prefer_server = body.prefer_server;
  if (!sameList(saved(was.formats), body.out_formats)) out.out_formats = body.out_formats;
  if (was.rule !== d.rule) out.conn_rule = body.conn_rule;
  return out;
}

/** The names of the three rules, as a line's "from the package" note lists them. */
export const deliveryRuleNames: Record<string, string> = { server: 'admin.ld_server', formats: 'admin.ld_formats', conn_rule: 'admin.ld_rule' };

function useServerOptions(current: number) {
  const servers = useEngineServers() ?? [];
  const list = servers.filter((s) => s.status === 'active').map((s) => ({ value: String(s.id), label: s.name }));
  // the server it names when the list is not there (no right to read the servers) or the server is not active
  if (current > 0 && !list.some((o) => o.value === String(current))) list.push({ value: String(current), label: servers.find((s) => s.id === current)?.name ?? `#${current}` });
  return list;
}

function FormatBoxes({ value, onChange }: { value: string[]; onChange: (v: string[]) => void }) {
  const { t } = useI18n();
  return (
    <div className="flex flex-wrap gap-x-6 gap-y-2">
      {FORMATS.map((f) => (
        <Checkbox key={f} checked={value.includes(f)} disabled={value.length === 1 && value.includes(f)} label={t(`admin.ld_format_${f}`)}
          onChange={(on) => onChange(on ? [...value, f] : value.filter((x) => x !== f))} />
      ))}
    </div>
  );
}

/** What unticking a format locks out: said before it is saved. */
function FormatWarnings({ formats, mag }: { formats: string[]; mag?: boolean }) {
  const { t } = useI18n();
  const links = formats.includes('ts') || formats.includes('hls');
  return (
    <>
      {!links && <Alert tone="warning">{t('admin.ld_warn_links')}</Alert>}
      {!formats.includes('player') && <Alert tone="warning">{t('admin.ld_warn_player')}</Alert>}
      {formats.length < FORMATS.length && (mag === undefined || mag) && <p className="text-[13px] text-muted">{t(mag ? 'admin.ld_mag_line' : 'admin.ld_mag_note')}</p>}
    </>
  );
}

/** The fields of a line's or a package's form. mag: the line is a MAG line (undefined: a package, which may have both kinds). */
export function DeliveryFields({ value, onChange, mag }: { value: Delivery; onChange: (v: Delivery) => void; mag?: boolean }) {
  const { t } = useI18n();
  const servers = useServerOptions(value.server);
  const put = (v: Partial<Delivery>) => onChange({ ...value, ...v });
  return (
    <>
      <Field label={t('admin.ld_server')} hint={t('admin.ld_server_hint')}>
        {(id) => (
          <Select id={id} value={String(value.server)} onChange={(e) => put({ server: Number(e.target.value) })}>
            <option value="0">{t('admin.ld_server_none')}</option>
            {servers.map((s) => <option key={s.value} value={s.value}>{s.label}</option>)}
          </Select>
        )}
      </Field>
      <Field label={t('admin.ld_formats')} hint={t('admin.ld_formats_hint')}>
        {() => <FormatBoxes value={value.formats} onChange={(formats) => put({ formats })} />}
      </Field>
      <FormatWarnings formats={value.formats} mag={mag} />
      <Field label={t('admin.ld_rule')} hint={t(`admin.ld_rule_${value.rule}_hint`)}>
        {(id) => (
          <Select id={id} value={value.rule} onChange={(e) => put({ rule: e.target.value })}>
            {CONN_RULES.map((r) => <option key={r} value={r}>{t(`admin.ld_rule_${r}`)}</option>)}
          </Select>
        )}
      </Field>
    </>
  );
}

/** A mass edit's choices: each is "Leave as is" until it is changed. */
export interface BulkDelivery { server: string; formatsOn: boolean; formats: string[]; rule: string }
export const bulkDeliveryStart: BulkDelivery = { server: LEAVE, formatsOn: false, formats: [...FORMATS], rule: LEAVE };

/** What a mass edit sends for them: only what was changed. */
export function bulkDeliveryRules(b: BulkDelivery) {
  const out: Record<string, unknown> = {};
  if (b.server !== LEAVE) out.prefer_server = Number(b.server);
  if (b.formatsOn) out.out_formats = saved(b.formats);
  if (b.rule !== LEAVE) out.conn_rule = b.rule;
  return out;
}

export function BulkDeliveryGroup({ value, onChange }: { value: BulkDelivery; onChange: (v: BulkDelivery) => void }) {
  const { t } = useI18n();
  const servers = useServerOptions(0);
  const put = (v: Partial<BulkDelivery>) => onChange({ ...value, ...v });
  return (
    <OptionGroup title={t('admin.ld_title')}>
      <Field label={t('admin.ld_server')} hint={value.server !== LEAVE ? t('admin.ld_server_hint') : undefined}>
        {(id) => <LeaveSelect id={id} value={value.server} onChange={(server) => put({ server })} options={[{ value: '0', label: t('admin.ld_server_none') }, ...servers]} />}
      </Field>
      <Field label={t('admin.ld_rule')} hint={value.rule !== LEAVE ? t(`admin.ld_rule_${value.rule}_hint`) : undefined}>
        {(id) => <LeaveSelect id={id} value={value.rule} onChange={(rule) => put({ rule })} options={CONN_RULES.map((r) => ({ value: r, label: t(`admin.ld_rule_${r}`) }))} />}
      </Field>
      <Field label={t('admin.ld_formats')} hint={value.formatsOn ? t('admin.ld_formats_hint') : undefined} className="sm:col-span-2">
        {(id) => (
          <div className="space-y-2">
            <LeaveSelect id={id} value={value.formatsOn ? 'set' : LEAVE} onChange={(v) => put({ formatsOn: v === 'set' })} options={[{ value: 'set', label: t('admin.rules_set') }]} />
            {value.formatsOn && <FormatBoxes value={value.formats} onChange={(formats) => put({ formats })} />}
            {value.formatsOn && <FormatWarnings formats={value.formats} />}
          </div>
        )}
      </Field>
    </OptionGroup>
  );
}

/** Why a viewer is not on the stream server his line prefers (a connection's not_preferred). */
export function NotPreferred({ why }: { why?: string }) {
  const { t } = useI18n();
  if (!why) return null;
  return <span className="block truncate text-xs text-muted" title={t(`admin.ld_why_${why}`)}>{t(`admin.ld_why_${why}`)}</span>;
}
