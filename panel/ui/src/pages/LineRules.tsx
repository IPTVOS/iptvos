import { useEffect, useMemo, useState, type ReactNode } from 'react';
import { useQuery, useQueryClient } from '@tanstack/react-query';
import { api } from '../lib/api';
import { useI18n } from '../lib/i18n';
import { COUNTRY_CODES, countryName, flag } from '../lib/countries';
import type { Package } from '../lib/types';
import { Alert, Button, Field, Modal, MultiSelect, Segmented, Select, Switch, Textarea, errorMessage, useToast } from '../components/ui';

// The access rules of lines beyond the line editor: the defaults a package
// gives its lines (package editor) and the pieces a mass edit shares with it.

/** One entry per line or comma, as the rule lists are typed. */
export const listOf = (s: string) => s.split(/[\n,]/).map((x) => x.trim()).filter(Boolean);

export const sameList = (a: string[], b: string[]) => a.length === b.length && [...a].sort().join('\n') === [...b].sort().join('\n');

/** Countries by name, with their flags. */
export function CountryPicker({ value, onChange }: { value: string[]; onChange: (codes: string[]) => void }) {
  const { t, lang } = useI18n();
  const options = useMemo(() => COUNTRY_CODES.map((c, i) => ({ id: i, label: `${flag(c)} ${countryName(c, lang)}`, hint: c }))
    .sort((a, b) => a.label.localeCompare(b.label, lang)), [lang]);
  return (
    <MultiSelect options={options} value={value.map((c) => COUNTRY_CODES.indexOf(c)).filter((i) => i >= 0)}
      onChange={(ids) => onChange(ids.map((i) => COUNTRY_CODES[i]))} placeholder={t('admin.restrict_any_country')} removeLabel={t('admin.remove')} />
  );
}

export type LineKinds = NonNullable<Package['line_kinds']>;
export interface PackageRules { countries: string[]; uas: string; ispLock: boolean; allowVpn: boolean; kinds: LineKinds }

export const packageRules = (p?: Package): PackageRules => ({
  countries: p?.allowed_countries ?? [], uas: (p?.allowed_uas ?? []).join('\n'), ispLock: p?.isp_lock ?? false, allowVpn: p?.allow_vpn ?? false, kinds: p?.line_kinds ?? 'all',
});

/** What saving the package sends for them. */
export const packageRulesBody = (r: PackageRules) => ({
  allowed_countries: r.countries, allowed_uas: listOf(r.uas), isp_lock: r.ispLock, allow_vpn: r.allowVpn, line_kinds: r.kinds,
});

/** The package editor's fields for what its lines start with. */
export function PackageRuleFields({ value, onChange }: { value: PackageRules; onChange: (v: PackageRules) => void }) {
  const { t } = useI18n();
  const put = (v: Partial<PackageRules>) => onChange({ ...value, ...v });
  return (
    <>
      <Field label={t('admin.pkg_line_kinds')} hint={t(`admin.pkg_line_kinds_${value.kinds}_hint`)}>
        {() => (
          <Segmented<LineKinds> value={value.kinds} onChange={(kinds) => put({ kinds })} options={[
            { value: 'all', label: t('admin.pkg_line_kinds_all') },
            { value: 'line', label: t('admin.pkg_line_kinds_line') },
            { value: 'mag', label: t('admin.pkg_line_kinds_mag') },
          ]} />
        )}
      </Field>
      <Field label={t('admin.restrict_countries')} hint={`${t('admin.restrict_countries_hint')} ${t('admin.restrict_countries_own')}`}>
        {() => <CountryPicker value={value.countries} onChange={(countries) => put({ countries })} />}
      </Field>
      <Field label={t('admin.restrict_uas')} hint={`${t('admin.restrict_uas_hint')} ${t('admin.pkg_apps_mag')}`}>
        {(id) => <Textarea id={id} rows={2} value={value.uas} onChange={(e) => put({ uas: e.target.value })} placeholder={'TiviMate\nIPTVSmarters'} className="font-mono text-[13px]" />}
      </Field>
      <Switch checked={value.ispLock} onChange={(ispLock) => put({ ispLock })} label={t('admin.isp_lock')} description={t('admin.isp_lock_desc')} />
      <Switch checked={value.allowVpn} onChange={(allowVpn) => put({ allowVpn })} label={t('admin.allow_vpn')} description={t('admin.allow_vpn_desc')} />
    </>
  );
}

type Applied = { lines: number; change: number; by_hand: number; unchanged: number };

/** Applies a package's defaults to the lines it has, after showing what that does. */
export function ApplyRulesModal({ pkg, onClose }: { pkg: Package; onClose: () => void }) {
  const { t } = useI18n();
  const toast = useToast();
  const qc = useQueryClient();
  const pre = useQuery({ queryKey: ['package-line-rules', pkg.id], queryFn: () => api<Applied>('GET', `/api/admin/packages/${pkg.id}/line-rules`), staleTime: 0, gcTime: 0 });
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const apply = async () => {
    setBusy(true);
    setError(null);
    try {
      const r = await api<Applied>('POST', `/api/admin/packages/${pkg.id}/line-rules`);
      toast(t('admin.pkg_rules_applied', { n: r.change }));
      void qc.invalidateQueries({ queryKey: ['users'] });
      onClose();
    } catch (e) { setError(errorMessage(e)); } finally { setBusy(false); }
  };
  const p = pre.data;
  return (
    <Modal open onClose={onClose} onSubmit={() => { void apply(); }} title={t('admin.pkg_rules_apply_title', { name: pkg.name })} description={`${t('admin.pkg_rules_apply_desc')} ${t('admin.ld_apply_also')}`}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary" loading={busy} disabled={!p || p.change === 0}>{t('admin.bulk_apply', { n: p?.change ?? 0 })}</Button></>}>
      <div className="space-y-4">
        {pre.isLoading && <p className="text-[13px] text-muted" role="status">{t('admin.rules_counting')}</p>}
        {pre.error && <Alert tone="danger">{errorMessage(pre.error)}</Alert>}
        {error && <Alert tone="danger">{error}</Alert>}
        {p && <PreviewNote change={p.change} total={p.lines} unchanged={p.unchanged} />}
        {p && p.by_hand > 0 && <Alert tone="warning">{t('admin.pkg_rules_by_hand', { n: p.by_hand })}</Alert>}
      </div>
    </Modal>
  );
}

// ---- shared by the mass edits that show what they would change -----------------------------

/** What a change would do, counted by the panel a moment after the last change of body (null: not asked). */
export function usePreview<T>(path: string, body: Record<string, unknown> | null) {
  const [pre, setPre] = useState<T | null>(null);
  const [error, setError] = useState<string | null>(null);
  const key = body ? JSON.stringify(body) : '';
  useEffect(() => {
    setPre(null);
    setError(null);
    if (!key) return;
    let gone = false;
    const timer = setTimeout(() => {
      api<T>('POST', path, JSON.parse(key)).then((p) => { if (!gone) setPre(p); }, (e) => { if (!gone) setError(errorMessage(e)); });
    }, 400);
    return () => { gone = true; clearTimeout(timer); };
  }, [path, key]);
  return { pre, error };
}

/** How many of the selection change, and how many have all of it already. */
export function PreviewNote({ change, total, unchanged }: { change: number; total: number; unchanged: number }) {
  const { t } = useI18n();
  return (
    <Alert tone={change > 0 ? 'info' : 'warning'}>
      <span className="font-semibold">{t('admin.rules_change', { n: change, total })}</span>
      {unchanged > 0 && ` ${t('admin.rules_unchanged', { n: unchanged })}`}
    </Alert>
  );
}

/** A group of a mass edit's window: a small heading over a two-column grid. */
export function OptionGroup({ title, children }: { title: string; children: ReactNode }) {
  return (
    <section className="space-y-3 border-t border-border pt-4 first:border-t-0 first:pt-0">
      <h3 className="text-xs font-semibold tracking-wide text-muted uppercase">{title}</h3>
      <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">{children}</div>
    </section>
  );
}

export const LEAVE = '';

/** A choice that is "Leave as is" until another one is taken. */
export function LeaveSelect({ id, value, onChange, options }: { id?: string; value: string; onChange: (v: string) => void; options: { value: string; label: string }[] }) {
  const { t } = useI18n();
  return (
    <Select id={id} value={value} onChange={(e) => onChange(e.target.value)}>
      <option value={LEAVE}>{t('admin.rules_leave')}</option>
      {options.map((o) => <option key={o.value} value={o.value}>{o.label}</option>)}
    </Select>
  );
}
