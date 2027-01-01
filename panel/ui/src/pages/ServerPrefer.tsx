import { useEffect, useMemo, useRef, useState } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { MapPin, Save } from 'lucide-react';
import { api } from '../lib/api';
import { useAuth } from '../lib/auth';
import { useI18n } from '../lib/i18n';
import { COUNTRY_CODES, countryName, flag } from '../lib/countries';
import { PREFER_MAX, parseASNs, type PreferMode } from '../lib/serverPage';
import { ENGINE_KEY, type EngineServer } from './EngineSettings';
import {
  Alert, Button, Card, CardBody, CardFooter, CardHeader, Field, Input, MultiSelect, Segmented, useToast, useToastError,
} from '../components/ui';

// The server page's card "Preferred viewers": the countries and providers a stream server is for, and whether others
// may use it at all (panel/internal/streamlink/prefer.go).

export function PreferCard({ s }: { s: EngineServer }) {
  const { t, lang } = useI18n();
  const { canWrite } = useAuth();
  const qc = useQueryClient();
  const toast = useToast();
  const toastError = useToastError();
  const init = () => ({ mode: s.prefer_mode ?? '' as PreferMode, countries: s.prefer_countries ?? [], asns: (s.prefer_asns ?? []).map((n) => `AS${n}`).join(', ') });
  const [f, setF] = useState(init);
  const [busy, setBusy] = useState(false);
  const key = JSON.stringify(init());
  const dirty = JSON.stringify(f) !== key;
  // a rule changed elsewhere shows at once; the 5-second refresh must not take back what is being edited
  const shown = useRef(key);
  useEffect(() => {
    if (JSON.stringify(f) === shown.current) setF(init());
    shown.current = key;
  }, [key]); // eslint-disable-line react-hooks/exhaustive-deps
  const options = useMemo(() => COUNTRY_CODES.map((c, i) => ({ id: i, label: `${flag(c)} ${countryName(c, lang)}`, hint: c }))
    .sort((a, b) => a.label.localeCompare(b.label, lang)), [lang]);
  const asns = parseASNs(f.asns);
  const n = f.countries.length + (asns?.length ?? 0);
  const fits = n > 0 && f.countries.length <= PREFER_MAX && (asns?.length ?? 0) <= PREFER_MAX;
  const valid = f.mode === '' || (asns !== null && fits);
  const ro = !canWrite || s.status === 'cancelled';
  const save = async () => {
    setBusy(true);
    try {
      await api('PUT', `/api/admin/engine/servers/${s.id}/prefer`, f.mode === '' ? { mode: '', countries: [], asns: [] } : { mode: f.mode, countries: f.countries, asns });
      // the form takes the stored values as they come back
      setF(f.mode === '' ? { mode: '', countries: [], asns: '' } : { ...f, asns: (asns ?? []).map((x) => `AS${x}`).join(', ') });
      await qc.invalidateQueries({ queryKey: ['engine-server', String(s.id)] });
      await qc.invalidateQueries({ queryKey: ENGINE_KEY });
      toast(t('admin.srv_pref_saved'));
    } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  return (
    <Card>
      <form onSubmit={(e) => { e.preventDefault(); if (dirty && valid) void save(); }}>
        <CardHeader icon={<MapPin />} accent="teal" title={t('admin.srv_pref_title')} description={t('admin.srv_pref_desc')} />
        <CardBody className="space-y-5">
          <Field label={t('admin.srv_pref_mode')} hint={t(`admin.srv_pref_${f.mode || 'all'}_hint`)}>
            {() => <Segmented<PreferMode> value={f.mode} onChange={(v) => !ro && setF({ ...f, mode: v })} options={[
              { value: '', label: t('admin.srv_pref_all') }, { value: 'prefer', label: t('admin.srv_pref_prefer') }, { value: 'only', label: t('admin.srv_pref_only') }]} />}
          </Field>
          {f.mode !== '' && <>
            <div className="grid items-start gap-4 md:grid-cols-2">
              <Field label={t('admin.pa_countries')}>
                {() => <MultiSelect options={options} value={f.countries.map((c) => COUNTRY_CODES.indexOf(c)).filter((i) => i >= 0)} disabled={ro}
                  onChange={(ids) => setF({ ...f, countries: ids.map((i) => COUNTRY_CODES[i]) })} placeholder={t('admin.srv_pref_countries_add')} removeLabel={t('admin.remove')} />}
              </Field>
              <Field label={t('admin.srv_pref_asns')} hint={t('admin.srv_pref_asns_hint')} error={asns === null ? t('admin.srv_pref_asns_bad') : null}>
                {(id) => <Input id={id} value={f.asns} disabled={ro} placeholder="AS64500, AS64501" onChange={(e) => setF({ ...f, asns: e.target.value })} />}
              </Field>
            </div>
            {dirty && asns !== null && !fits && <p className="text-xs text-muted">{t('admin.srv_pref_needs', { n: PREFER_MAX })}</p>}
            {f.countries.length > 0 && s.detail?.geo_country === false && <Alert tone="warning">{t('admin.srv_pref_no_country')}</Alert>}
            {(asns?.length ?? 0) > 0 && s.detail?.geo_asn === false && <Alert tone="warning">{t('admin.srv_pref_no_network')}</Alert>}
          </>}
        </CardBody>
        {!ro && <CardFooter className="flex items-center justify-end gap-2">
          {dirty && <Button type="button" onClick={() => setF(init())}>{t('ui.discard')}</Button>}
          <Button type="submit" variant="primary" icon={<Save />} loading={busy} disabled={!dirty || !valid}>{t('admin.save')}</Button>
        </CardFooter>}
      </form>
    </Card>
  );
}
