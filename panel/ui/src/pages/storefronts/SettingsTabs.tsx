import { useQuery } from '@tanstack/react-query';
import { useState } from 'react';
import { ExternalLink, Gift, Headset, Languages, MailWarning, Megaphone, MessageCircle, Scale, Search, SlidersHorizontal, Star } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Alert, Card, CardBody, CardHeader, Checkbox, Field, Input, NumberInput, Segmented, Select, Skeleton, Switch } from '../../components/ui';
import { sfApi, type OrderViaMode, type SFExternal, type SFOptions } from './api';
import { LField, LangStrip, type EditorApi } from './shared';

// The smaller tabs of the editor: languages and search engine texts, legal
// links and support contacts (with ordering by message), and the shop
// options of before (sections, checkout, announcement, recovery, reviews).

const isUrl = (v: string | undefined) => !v || /^https:\/\/\S+$/.test(v) || (v.startsWith('/') && !v.startsWith('//'));
/** Another shop's address: https only, no user name in it (validate.go cleanShopURL). */
const isShopUrl = (v: string | undefined) => !v || /^https:\/\/[^\s/?#"'<>\\`@]+([/?#][^\s"'<>\\`]*)?$/.test(v);
const hostOf = (v: string | undefined) => { try { return v && isShopUrl(v) ? new URL(v).host : ''; } catch { return ''; } };

export function SeoTab({ ed }: { ed: EditorApi }) {
  const { t, languageName } = useI18n();
  const { sf, ro } = ed;
  const langs = ed.meta?.langs ?? sf.langs;
  const setLangs = (l: string, on: boolean) => ed.patch({ langs: on ? [...sf.langs, l] : sf.langs.filter((x) => x !== l) });
  return (
    <div className="space-y-5">
      <Card>
        <CardHeader icon={<Languages />} title={t('admin.sf_langs_title')} description={t('admin.sf_langs_sub')} />
        <CardBody className="space-y-5">
          <Field label={t('admin.sf_default_lang')} hint={t('admin.sf_default_lang_hint')} className="max-w-xs">
            {(id) => <Select id={id} disabled={ro} value={sf.default_lang} onChange={(e) => ed.patch({ default_lang: e.target.value, langs: sf.langs.includes(e.target.value) ? sf.langs : [...sf.langs, e.target.value] })}>
              {langs.map((l) => <option key={l} value={l}>{languageName(l)}</option>)}
            </Select>}
          </Field>
          <fieldset>
            <legend className="mb-2 text-[13px] font-medium text-text-2">{t('admin.sf_langs')}</legend>
            <div className="flex flex-wrap gap-x-5 gap-y-2">
              {langs.map((l) => <Checkbox key={l} checked={sf.langs.includes(l)} disabled={ro || l === sf.default_lang} label={languageName(l)} onChange={(v) => setLangs(l, v)} />)}
            </div>
            <p className="mt-1.5 text-xs text-muted">{t('admin.sf_langs_hint')}</p>
          </fieldset>
          <Field label={t('admin.currency')} hint={t('admin.sf_currency_hint')} className="max-w-xs">
            {(id) => <Select id={id} disabled={ro} value={sf.currency} onChange={(e) => ed.patch({ currency: e.target.value })}>
              {[...new Set([...(ed.meta?.currencies ?? []), sf.currency])].map((c) => <option key={c} value={c}>{c}</option>)}
            </Select>}
          </Field>
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Search />} title={t('admin.sf_seo_title')} description={t('admin.sf_seo_sub')} />
        <CardBody className="space-y-4">
          <LangStrip />
          <LField label={t('admin.sf_seo_site_title')} hint={t('admin.sf_seo_site_title_hint')} value={sf.seo?.title} onChange={(v) => ed.patch({ seo: { ...sf.seo, title: v } })} disabled={ro} max={120} recommend={[10, 70]} />
          <LField label={t('admin.sf_seo_site_desc')} hint={t('admin.sf_seo_site_desc_hint')} rows={3} value={sf.seo?.description} onChange={(v) => ed.patch({ seo: { ...sf.seo, description: v } })} disabled={ro} max={320} recommend={[50, 170]} />
          <p className="text-[13px] text-muted">
            {t('admin.sf_seo_pages_hint')} <button type="button" className="font-medium text-primary underline" onClick={() => ed.jump({ tab: 'pages' })}>{t('admin.sf_tab_pages')}</button>
          </p>
          <Alert tone="info">{t('admin.sf_seo_note')}</Alert>
        </CardBody>
      </Card>
    </div>
  );
}

export function LegalTab({ ed }: { ed: EditorApi }) {
  const { t } = useI18n();
  const { sf, ro } = ed;
  const legal = sf.legal ?? {};
  const sup = sf.support ?? {};
  const via = sf.options?.order_via ?? {};
  const setLegal = (p: Partial<typeof legal>) => ed.patch({ legal: { ...legal, ...p } });
  const setSup = (p: Partial<typeof sup>) => ed.patch({ support: { ...sup, ...p } });
  const setVia = (p: Partial<typeof via>) => ed.patch({ options: { ...sf.options, order_via: { ...via, ...p } } });
  const mode: OrderViaMode = via.mode ?? '';
  const external = mode === 'external';
  const noChannel = (mode === 'extra' || mode === 'only') && !((via.whatsapp && sup.whatsapp) || (via.telegram && sup.telegram));
  const url = (k: 'terms_url' | 'privacy_url' | 'imprint_url', label: string, placeholder: string) => (
    <Field label={label} error={isUrl(legal[k]) ? null : t('admin.sf_f_url_bad')}>
      {(id) => <Input id={id} disabled={ro} value={legal[k] ?? ''} placeholder={placeholder} onChange={(e) => setLegal({ [k]: e.target.value.trim() })} />}
    </Field>
  );
  return (
    <div className="space-y-5">
      <LangStrip />
      <Card>
        <CardHeader icon={<Scale />} accent="slate" title={t('admin.sf_legal_title')} description={t('admin.sf_legal_sub')} />
        <CardBody className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-2">
            {url('terms_url', t('admin.so_terms'), 'https://…/terms')}
            {url('privacy_url', t('admin.so_privacy'), 'https://…/privacy')}
            {url('imprint_url', t('admin.sf_legal_imprint'), 'https://…/imprint')}
          </div>
          <LField label={t('admin.so_refund')} hint={t('admin.sf_legal_refund_hint')} rows={2} value={legal.refund} onChange={(v) => setLegal({ refund: v })} disabled={ro} max={500} />
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Headset />} title={t('admin.sf_support_title')} description={t('admin.sf_support_sub')} />
        <CardBody className="space-y-4">
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('admin.f_email')}>{(id) => <Input id={id} type="email" disabled={ro} value={sup.email ?? ''} onChange={(e) => setSup({ email: e.target.value.trim() })} />}</Field>
            <Field label="WhatsApp" hint={t('admin.sf_support_whatsapp_hint')}>{(id) => <Input id={id} inputMode="tel" disabled={ro} value={sup.whatsapp ?? ''} placeholder="491701234567" onChange={(e) => setSup({ whatsapp: e.target.value.replace(/\D/g, '') })} />}</Field>
            <Field label="Telegram" hint={t('admin.sf_support_telegram_hint')}>{(id) => <Input id={id} disabled={ro} value={sup.telegram ?? ''} leading={<span className="text-sm">@</span>} onChange={(e) => setSup({ telegram: e.target.value.replace(/^@+/, '').trim() })} />}</Field>
          </div>
          <LField label={t('admin.sf_support_hours')} hint={t('admin.sf_support_hours_hint')} value={sup.hours} onChange={(v) => setSup({ hours: v })} disabled={ro} max={200} />
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<MessageCircle />} accent="teal" title={t('admin.sf_ordervia_title')} description={t('admin.sf_ordervia_sub')} />
        <CardBody className="space-y-4">
          {external && <Alert tone="info">{t('admin.sf_ext_msg_off')}</Alert>}
          {!external && <>
          <Segmented<'off' | 'extra' | 'only'> value={mode === '' ? 'off' : mode} onChange={(v) => !ro && setVia({ mode: v === 'off' ? '' : v })}
            options={(['off', 'extra', 'only'] as const).map((m) => ({ value: m, label: t(`admin.sf_ordervia_${m}`) }))} />
          <p className="text-[13px] text-muted">{t(`admin.sf_ordervia_${mode === '' ? 'off' : mode}_hint`)}</p>
          </>}
          {(mode === 'extra' || mode === 'only') && (
            <div className="flex flex-wrap gap-x-6 gap-y-2">
              <Checkbox checked={!!via.whatsapp} disabled={ro || !sup.whatsapp} label="WhatsApp" onChange={(v) => setVia({ whatsapp: v })} />
              <Checkbox checked={!!via.telegram} disabled={ro || !sup.telegram} label="Telegram" onChange={(v) => setVia({ telegram: v })} />
            </div>
          )}
          {noChannel && <Alert tone="warning">{t('admin.sf_ordervia_need')}</Alert>}
        </CardBody>
      </Card>
      <ExternalShop ed={ed} />
    </div>
  );
}

/**
 * Selling through another shop (e.g. WHMCS): the plans link to its cart
 * instead of the checkout – one address for every plan and/or one per plan,
 * a plan without either is not shown –, the account's Renew button to its
 * client area (required), and the free trial stays here or goes there too.
 * That shop bills every line: the panel takes no money there, and customers
 * sign in here read-only or not at all. Every address is https and shown
 * with its host.
 */
function ExternalShop({ ed }: { ed: EditorApi }) {
  const { t } = useI18n();
  const { sf, ro, own } = ed;
  const via = sf.options?.order_via ?? {};
  const on = via.mode === 'external';
  const ext: SFExternal = via.external ?? {};
  const settings = useQuery({ queryKey: ['storefront-settings'], queryFn: sfApi.settings });
  const offer = useQuery({ queryKey: ['storefront-offer', sf.id], queryFn: () => sfApi.offer(sf.id), enabled: on });
  const [wasOn] = useState(on); // switched on now: its open orders of the checkout are worth a warning
  const blocked = own && settings.data && !settings.data.external_for_resellers;
  const set = (p: Partial<SFExternal>) => ed.patch({ options: { ...sf.options, order_via: { ...via, external: { ...ext, ...p } } } });
  const toggle = (v: boolean) => ed.patch({ options: { ...sf.options, order_via: { ...via, mode: v ? 'external' : '',
    // a first setup keeps the trials on the panel
    external: v && Object.keys(ext).length === 0 ? { panel_trials: true } : ext } } });
  const setPkg = (id: number, v: string) => {
    const next = { ...(ext.packages ?? {}) };
    if (v) next[String(id)] = v; else delete next[String(id)];
    set({ packages: next });
  };
  const all = sf.package_ids.length === 0;
  const sold = (offer.data?.packages ?? []).filter((p) => (all ? p.in_shop || p.sold : sf.package_ids.includes(p.id)));
  const trials = (offer.data?.trials ?? []).filter((p) => sf.trial_package_ids.length === 0 || sf.trial_package_ids.includes(p.id));
  const target = (v: string | undefined) => {
    const host = hostOf(v);
    return host ? <span className="inline-flex items-center gap-1"><ExternalLink className="size-3" />{t('admin.sf_ext_opens', { host })}</span> : undefined;
  };
  const urlField = (label: string, value: string | undefined, onChange: (v: string) => void, placeholder: string, hint?: string) => (
    <Field label={label} hint={target(value) ?? hint} error={isShopUrl(value) ? null : t('admin.sf_ext_url_bad')}>
      {(id) => <Input id={id} disabled={ro} value={value ?? ''} placeholder={placeholder} onChange={(e) => onChange(e.target.value.trim())} />}
    </Field>
  );
  const noAddress = on && !ext.url && Object.keys(ext.packages ?? {}).length === 0;
  return (
    <Card>
      <CardHeader icon={<ExternalLink />} accent="slate" title={t('admin.sf_ext_title')} description={t('admin.sf_ext_sub')} />
      <CardBody className="space-y-4">
        {blocked && !on
          ? <Alert tone="info">{t('admin.sf_ext_blocked')}</Alert>
          : <Switch checked={on} disabled={ro} onChange={toggle} label={t('admin.sf_ext_on')} description={t('admin.sf_ext_on_hint')} />}
        {blocked && on && <Alert tone="warning">{t('admin.sf_ext_blocked_on')}</Alert>}
        {on && <>
          {urlField(t('admin.sf_ext_url'), ext.url, (v) => set({ url: v }), 'https://billing.example.com/cart.php?a=add&pid=1', t('admin.sf_ext_url_hint'))}
          <fieldset className="space-y-2">
            <legend className="mb-1 text-[13px] font-medium text-text-2">{t('admin.sf_ext_packages')}</legend>
            <p className="text-xs text-muted">{t('admin.sf_ext_packages_hint')}</p>
            {offer.isLoading && <Skeleton className="h-24" />}
            {offer.data && sold.length === 0 && <p className="text-sm text-muted">{t('admin.sf_ext_packages_none')}</p>}
            {sold.map((p) => {
              const mine = ext.packages?.[String(p.id)];
              const used = mine || ext.url;
              return (
                <div key={p.id} className="grid gap-2 rounded-md border border-border p-3 sm:grid-cols-[minmax(0,14rem)_1fr] sm:items-start">
                  <div className="min-w-0">
                    <p className="truncate text-sm font-medium text-text">{p.name}</p>
                    <p className="text-xs text-muted">{used ? (mine ? t('admin.sf_ext_pkg_own') : t('admin.sf_ext_pkg_shared')) : t('admin.sf_ext_pkg_hidden')}</p>
                  </div>
                  <Field label={<span className="sr-only">{t('admin.sf_ext_pkg_url', { name: p.name })}</span>} className="space-y-0" hint={target(mine)} error={isShopUrl(mine) ? null : t('admin.sf_ext_url_bad')}>
                    {(id) => <Input id={id} disabled={ro} value={mine ?? ''} placeholder={ext.url || 'https://billing.example.com/cart.php?a=add&pid=…'} onChange={(e) => setPkg(p.id, e.target.value.trim())} />}
                  </Field>
                </div>
              );
            })}
          </fieldset>
          {urlField(t('admin.sf_ext_renew'), ext.renew_url, (v) => set({ renew_url: v }), 'https://billing.example.com/clientarea.php?action=services', t('admin.sf_ext_renew_hint'))}
          <Switch checked={ext.panel_login !== 'off'} disabled={ro} onChange={(v) => set(v ? { panel_login: 'readonly' } : { panel_login: 'off', panel_trials: false })} label={t('admin.sf_ext_login')}
            description={t(ext.panel_login === 'off' ? 'admin.sf_ext_login_off_hint' : 'admin.sf_ext_login_on_hint')} />
          <Checkbox checked={!!ext.panel_trials} disabled={ro || ext.panel_login === 'off'} onChange={(v) => set({ panel_trials: v })} label={t('admin.sf_ext_trials')} />
          <p className="-mt-2 text-xs text-muted">{t(ext.panel_trials ? 'admin.sf_ext_trials_on_hint' : 'admin.sf_ext_trials_off_hint')}</p>
          {!ext.panel_trials && trials.map((p) => (
            <Field key={p.id} label={t('admin.sf_ext_pkg_url', { name: p.name })} hint={target(ext.packages?.[String(p.id)])} error={isShopUrl(ext.packages?.[String(p.id)]) ? null : t('admin.sf_ext_url_bad')}>
              {(id) => <Input id={id} disabled={ro} value={ext.packages?.[String(p.id)] ?? ''} placeholder="https://billing.example.com/cart.php?a=add&pid=…" onChange={(e) => setPkg(p.id, e.target.value.trim())} />}
            </Field>
          ))}
          <Alert tone="info">{t('admin.sf_ext_tags')}</Alert>
          {noAddress && <Alert tone="warning">{t('admin.sf_ext_need')}</Alert>}
          {!ext.renew_url && <Alert tone="warning">{t('admin.sf_ext_renew_need')}</Alert>}
          {!wasOn && !!offer.data?.open_orders && <Alert tone="warning">{t('admin.sf_ext_open_orders', { n: offer.data.open_orders })}</Alert>}
        </>}
      </CardBody>
    </Card>
  );
}

export function OptionsTab({ ed }: { ed: EditorApi }) {
  const { t } = useI18n();
  const { sf, ro } = ed;
  const o = sf.options;
  const ann = o.announcement ?? { enabled: false, text: {}, link: '', tone: 'primary', until: null };
  const rec = o.recovery ?? { enabled: false, hours: 6, coupon: '' };
  const pop = o.trial_popup ?? {};
  const set = (p: Partial<SFOptions>) => ed.patch({ options: { ...o, ...p } });
  const hide: [keyof SFOptions, string][] = [['hide_stats', 'admin.so_stats'], ['hide_logos', 'admin.so_logos'], ['hide_how', 'admin.so_how'], ['hide_devices', 'admin.so_devices'], ['hide_payment', 'admin.so_payment'], ['hide_faq', 'admin.so_faq']];
  return (
    <div className="space-y-5">
      <LangStrip />
      <Card>
        <CardHeader icon={<SlidersHorizontal />} accent="teal" title={t('admin.sf_options_title')} description={t('admin.sf_options_sub')} />
        <CardBody className="grid gap-x-6 gap-y-3 sm:grid-cols-2">
          {hide.map(([k, label]) => <Switch key={k} checked={!o[k]} disabled={ro} onChange={(v) => set({ [k]: !v })} label={t(label)} />)}
          <Switch checked={!o.hide_upsell} disabled={ro} onChange={(v) => set({ hide_upsell: !v })} label={t('admin.so_upsell')} description={t('admin.so_upsell_hint')} />
          <Switch checked={!o.hide_coupon} disabled={ro} onChange={(v) => set({ hide_coupon: !v })} label={t('admin.so_coupon')} description={t('admin.so_coupon_hint')} />
          <div className="border-t border-border pt-3 sm:col-span-2">
            <p className="mb-2 text-sm font-medium text-text">{t('admin.so_devices_title')}</p>
            <div className="grid gap-3 sm:grid-cols-2">
              <Switch checked={!o.no_app} disabled={ro} onChange={(v) => set({ no_app: !v })} label={t('admin.so_dev_app')} />
              <Switch checked={!o.no_mag} disabled={ro} onChange={(v) => set({ no_mag: !v })} label={t('admin.so_dev_mag')} />
            </div>
          </div>
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Megaphone />} accent="orange" title={t('admin.so_ann_title')} description={t('admin.so_ann_sub')} />
        <CardBody className="space-y-4">
          <Switch checked={ann.enabled} disabled={ro} onChange={(v) => set({ announcement: { ...ann, enabled: v } })} label={t('admin.so_ann_on')} />
          <LField label={t('admin.so_ann_text')} value={ann.text} onChange={(v) => set({ announcement: { ...ann, text: v } })} disabled={ro} max={300} />
          <div className="grid gap-4 sm:grid-cols-3">
            <Field label={t('admin.so_ann_link')} error={isUrl(ann.link) ? null : t('admin.sf_f_url_bad')}>{(id) => <Input id={id} disabled={ro} value={ann.link ?? ''} placeholder="https://… /pricing" onChange={(e) => set({ announcement: { ...ann, link: e.target.value.trim() } })} />}</Field>
            <Field label={t('admin.so_ann_tone')}>{(id) => <Select id={id} disabled={ro} value={ann.tone || 'primary'} onChange={(e) => set({ announcement: { ...ann, tone: e.target.value } })}>
              <option value="primary">{t('admin.so_tone_primary')}</option><option value="success">{t('admin.so_tone_success')}</option><option value="warning">{t('admin.so_tone_warning')}</option></Select>}</Field>
            <Field label={t('admin.so_ann_until')} hint={t('admin.so_ann_until_hint')}>{(id) => <Input id={id} type="date" disabled={ro} value={ann.until ? ann.until.slice(0, 10) : ''}
              onChange={(e) => set({ announcement: { ...ann, until: e.target.value ? new Date(e.target.value + 'T23:59:59').toISOString() : null } })} />}</Field>
          </div>
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Gift />} accent="teal" title={t('admin.sf_pop_title')} description={t('admin.sf_pop_sub')} />
        <CardBody className="space-y-4">
          <Switch checked={!!pop.on} disabled={ro} onChange={(v) => set({ trial_popup: { ...pop, on: v } })} label={t('admin.sf_pop_on')} description={t('admin.sf_pop_on_hint')} />
          {pop.on && (
            <>
              <Field label={t('admin.sf_pop_delay')} hint={t('admin.sf_pop_delay_hint')}>{(id) => <NumberInput id={id} min={10} max={120} fallback={25} disabled={ro} value={pop.delay || 25} onChange={(v) => set({ trial_popup: { ...pop, delay: v } })} className="w-28" />}</Field>
              <LField label={t('admin.sf_f_title')} value={pop.title} onChange={(v) => set({ trial_popup: { ...pop, title: v } })} disabled={ro} max={80} />
              <LField label={t('admin.sf_f_text')} hint={t('admin.sf_pop_text_hint')} rows={2} value={pop.text} onChange={(v) => set({ trial_popup: { ...pop, text: v } })} disabled={ro} max={300} />
            </>
          )}
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<Star />} accent="violet" title={t('admin.sf_reviews_opt_title')} description={t('admin.sf_reviews_opt_sub')} />
        <CardBody className="space-y-4">
          <Switch checked={!!o.reviews} disabled={ro} onChange={(v) => set({ reviews: v })} label={t('admin.sf_reviews_opt_on')} description={t('admin.sf_reviews_opt_hint')} />
          <LField label={t('admin.so_success')} hint={t('admin.so_success_hint')} rows={2} value={o.success_note} onChange={(v) => set({ success_note: v })} disabled={ro} max={500} />
        </CardBody>
      </Card>
      <Card>
        <CardHeader icon={<MailWarning />} accent="pink" title={t('admin.so_rec_title')} description={t('admin.so_rec_sub')} />
        <CardBody className="space-y-4">
          <Switch checked={rec.enabled} disabled={ro} onChange={(v) => set({ recovery: { ...rec, enabled: v } })} label={t('admin.so_rec_on')} description={t('admin.so_rec_on_hint')} />
          <div className="grid gap-4 sm:grid-cols-2">
            <Field label={t('admin.so_rec_hours')}>{(id) => <Input id={id} type="number" min={1} max={48} disabled={ro} value={rec.hours || ''} onChange={(e) => set({ recovery: { ...rec, hours: Number(e.target.value) } })} className="w-28" />}</Field>
            <Field label={t('admin.so_rec_coupon')} hint={t('admin.so_rec_coupon_hint')}>{(id) => <Input id={id} disabled={ro} value={rec.coupon ?? ''} onChange={(e) => set({ recovery: { ...rec, coupon: e.target.value.toUpperCase() } })} className="font-mono uppercase" />}</Field>
          </div>
        </CardBody>
      </Card>
    </div>
  );
}
