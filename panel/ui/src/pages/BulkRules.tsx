import { useMemo, useRef, useState } from 'react';
import { useI18n } from '../lib/i18n';
import { useAuth } from '../lib/auth';
import { Alert, Button, Field, Modal, Textarea } from '../components/ui';
import { CountryPicker, LEAVE, LeaveSelect, OptionGroup, PreviewNote, listOf, usePreview } from './LineRules';
import { BulkDeliveryGroup, bulkDeliveryRules, bulkDeliveryStart } from './LineDelivery';

// The access rules of many lines at once (the line list and Mass edit ›
// Restrict access): countries, apps, addresses, the ISP lock and the VPN
// exemption. Every one is "Leave as is" until it is changed here; only what
// was changed is sent, and each line is saved the way its editor saves it.
// Before anything is applied the panel counts the lines that would change.

type ListMode = '' | 'set' | 'any';
type Preview = { change: number; unchanged: number; refused_count: number };

export function BulkRulesDialog({ ids, busy, onClose, onApply }: {
  ids: number[]; busy: boolean; onClose: () => void;
  /** sends the change as the bulk action "rules" */
  onApply: (extra: Record<string, unknown>) => Promise<void>;
}) {
  const { t } = useI18n();
  const { isStaff } = useAuth();
  const selected = useRef(ids).current; // the window is modal: the selection of when it opened
  const [countryMode, setCountryMode] = useState<ListMode>(LEAVE);
  const [countries, setCountries] = useState<string[]>([]);
  const [uaMode, setUaMode] = useState<ListMode>(LEAVE);
  const [uas, setUas] = useState('');
  const [ipMode, setIpMode] = useState<ListMode>(LEAVE);
  const [ips, setIps] = useState('');
  const [isp, setIsp] = useState<'' | 'on' | 'off' | 'reset'>(LEAVE);
  const [vpn, setVpn] = useState<'' | 'on' | 'off'>(LEAVE);
  const [delivery, setDelivery] = useState(bulkDeliveryStart); // the team's

  const rules = useMemo(() => {
    const list = (mode: ListMode, v: string[]) => (mode === 'any' ? [] : mode === 'set' && v.length > 0 ? v : undefined);
    const out: Record<string, unknown> = {};
    const put = (k: string, v: unknown) => { if (v !== undefined) out[k] = v; };
    put('allowed_countries', list(countryMode, countries));
    put('allowed_uas', list(uaMode, listOf(uas)));
    put('allowed_ips', list(ipMode, listOf(ips)));
    if (isp === 'on' || isp === 'off') out.isp_lock = isp === 'on';
    if (isp === 'reset') out.reset_isp = true;
    if (vpn) out.allow_vpn = vpn === 'on';
    if (isStaff) Object.assign(out, bulkDeliveryRules(delivery));
    return out;
  }, [countryMode, countries, uaMode, uas, ipMode, ips, isp, vpn, isStaff, delivery]);
  const touched = Object.keys(rules).length > 0;
  const body = useMemo(() => (touched ? { ids: selected, action: 'rules', rules } : null), [touched, selected, rules]);
  const { pre, error } = usePreview<Preview>('/api/admin/lines/bulk/preview', body);

  const modes = (any: string) => [{ value: 'set', label: t('admin.rules_set') }, { value: 'any', label: any }];
  const onOff = [{ value: 'on', label: t('admin.on') }, { value: 'off', label: t('admin.off') }];
  return (
    <Modal open onClose={onClose} onSubmit={() => { void onApply({ rules }); }} title={t('admin.restrict_section')} width={760}
      description={`${t('admin.bulk_applies_to', { n: selected.length })} ${t('admin.bulk_rules_desc')}`}
      footer={<><Button onClick={onClose}>{t('admin.cancel')}</Button>
        <Button type="submit" variant="primary" loading={busy} disabled={!pre || pre.change === 0}>{t('admin.bulk_apply', { n: pre?.change ?? 0 })}</Button></>}>
      <div className="space-y-5">
        <OptionGroup title={t('admin.bulk_rules_where')}>
          <Field label={t('admin.restrict_countries')} hint={countryMode === 'set' ? t('admin.restrict_countries_own') : undefined} className="sm:col-span-2">
            {(id) => (
              <div className="space-y-2">
                <LeaveSelect id={id} value={countryMode} onChange={(v) => setCountryMode(v as ListMode)} options={modes(t('admin.restrict_any_country'))} />
                {countryMode === 'set' && <CountryPicker value={countries} onChange={setCountries} />}
              </div>
            )}
          </Field>
          <Field label={t('admin.restrict_ips')} hint={ipMode === 'set' ? t('admin.restrict_ips_hint') : undefined}>
            {(id) => (
              <div className="space-y-2">
                <LeaveSelect id={id} value={ipMode} onChange={(v) => setIpMode(v as ListMode)} options={modes(t('admin.bulk_rules_any_ip'))} />
                {ipMode === 'set' && <Textarea aria-label={t('admin.restrict_ips')} rows={3} value={ips} onChange={(e) => setIps(e.target.value)} placeholder={'203.0.113.7\n198.51.100.0/24'} className="font-mono text-[13px]" />}
              </div>
            )}
          </Field>
          <Field label={t('admin.restrict_uas')} hint={uaMode === 'set' ? t('admin.restrict_uas_hint') : undefined}>
            {(id) => (
              <div className="space-y-2">
                <LeaveSelect id={id} value={uaMode} onChange={(v) => setUaMode(v as ListMode)} options={modes(t('admin.bulk_rules_any_app'))} />
                {uaMode === 'set' && <Textarea aria-label={t('admin.restrict_uas')} rows={3} value={uas} onChange={(e) => setUas(e.target.value)} placeholder={'TiviMate\nIPTVSmarters'} className="font-mono text-[13px]" />}
              </div>
            )}
          </Field>
        </OptionGroup>
        <OptionGroup title={t('admin.bulk_rules_network')}>
          <Field label={t('admin.isp_lock')} hint={isp === 'reset' ? t('admin.bulk_rules_isp_reset_hint') : isp ? t('admin.isp_lock_desc') : undefined}>
            {(id) => <LeaveSelect id={id} value={isp} onChange={(v) => setIsp(v as typeof isp)} options={[...onOff, { value: 'reset', label: t('admin.bulk_rules_isp_reset') }]} />}
          </Field>
          {isStaff && (
            <Field label={t('admin.allow_vpn')} hint={vpn ? t('admin.allow_vpn_desc') : undefined}>
              {(id) => <LeaveSelect id={id} value={vpn} onChange={(v) => setVpn(v as typeof vpn)} options={onOff} />}
            </Field>
          )}
        </OptionGroup>
        {isStaff && <BulkDeliveryGroup value={delivery} onChange={setDelivery} />}

        {!touched && <p className="text-[13px] text-muted">{t('admin.rules_untouched')}</p>}
        {touched && !pre && !error && <p className="text-[13px] text-muted" role="status">{t('admin.rules_counting')}</p>}
        {error && <Alert tone="danger">{error}</Alert>}
        {pre && <PreviewNote change={pre.change} total={selected.length} unchanged={pre.unchanged} />}
        {pre && pre.change > 0 && <p className="text-[13px] text-muted">{t('admin.bulk_rules_own')}</p>}
      </div>
    </Modal>
  );
}
