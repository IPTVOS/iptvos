import { useCallback, useEffect, useRef, useState } from 'react';
import { fixed, formatLocale } from '../../lib/format';
import { Link, useNavigate } from 'react-router';
import { useQueryClient } from '@tanstack/react-query';
import { ArrowLeft, ArrowRight, Check, CircleCheck, LayoutTemplate, Shuffle, TriangleAlert } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { COUNTRY_CODES, countryName } from '../../lib/countries';
import { Alert, Button, Card, CardBody, Checkbox, Field, Input, PageHeader, Select, Skeleton, buttonClass, cn } from '../../components/ui';
import { sfApi, useStorefronts, type CreateInput, type Storefront } from './api';
import { contrast, errText, FOCUSES, isHex, ThemeArt, ThemeThumb, TONES } from './shared';
import { DomainBinder } from './DomainsTab';

// /storefronts/new – three steps to a draft: the theme, who the shop is (name,
// colour, currency, languages, audience), its address. The draft is made
// after the second step, so the third works on a real storefront and can be
// left for later. The second step starts with a name made up by the server
// (no storefront of the panel has it) and a main colour away from the
// panel's other storefronts of the theme; the owner keeps, shuffles or
// replaces them.

type Step = 1 | 2 | 3;

export function StorefrontWizard() {
  const { t, lang, languageName } = useI18n();
  const nav = useNavigate();
  const qc = useQueryClient();
  const q = useStorefronts();
  const d = q.data;
  const [step, setStep] = useState<Step>(1);
  const [theme, setTheme] = useState('');
  const [template, setTemplate] = useState(0);
  const [name, setName] = useState('');
  const [primary, setPrimary] = useState('');
  const [currency, setCurrency] = useState('');
  const [defLang, setDefLang] = useState('');
  const [langs, setLangs] = useState<string[]>([]);
  const [country, setCountry] = useState('');
  const [focus, setFocus] = useState('');
  const [tone, setTone] = useState('friendly');
  const [busy, setBusy] = useState(false);
  const [error, setError] = useState<string | null>(null);
  const [made, setMade] = useState<Storefront | null>(null);
  const [shuffling, setShuffling] = useState(false);
  // the last suggestion: a name or colour still equal to it is replaced by the next one, an own one stays
  const last = useRef({ name: '', primary: '' });

  const suggest = useCallback(async (what: 'all' | 'name') => {
    if (!theme) return;
    setShuffling(true);
    try {
      const s = await sfApi.suggest(theme);
      setName((n) => (what === 'name' || !n.trim() || n === last.current.name ? s.name : n));
      if (what === 'all') setPrimary((p) => (!p || p === last.current.primary ? s.primary : p));
      last.current = { name: s.name, primary: what === 'all' ? s.primary : last.current.primary };
    } catch { /* no suggestion: the owner types a name, the theme's colour stays */ } finally { setShuffling(false); }
  }, [theme]);
  useEffect(() => { if (step === 2) void suggest('all'); }, [step, suggest]);

  // the first answer fills the defaults: the first theme, the panel's currency, the panel's language
  useEffect(() => {
    if (!d || theme) return;
    setTheme(d.themes[0]?.id ?? '');
    setCurrency(d.currencies.includes(d.base_currency) ? d.base_currency : d.currencies[0] ?? d.base_currency);
    const l = d.langs.includes(lang) ? lang : d.langs[0] ?? 'en';
    setDefLang(l);
    setLangs([l]);
  }, [d, theme, lang]);

  if (q.isLoadingError) return <Alert tone="danger">{(q.error as Error).message}</Alert>;
  if (!d || !theme) return <Skeleton className="h-96" />;

  const th = d.themes.find((x) => x.id === theme) ?? d.themes[0];
  const color = primary || th.tokens.primary;
  const ratio = contrast(th.tokens.primary_fg, color);
  const tokens = { ...th.tokens, primary: isHex(color) ? color : th.tokens.primary };
  const taken = d.storefronts.some((f) => f.status !== 'disabled' && f.name.trim().toLowerCase() === name.trim().toLowerCase());
  const identityOk = name.trim().length >= 2 && !taken && isHex(color) && ratio >= 3 && langs.includes(defLang);
  const templates = d.templates ?? [];

  const create = async () => {
    setBusy(true); setError(null);
    const v: CreateInput = { name: name.trim(), theme_id: theme, currency, default_lang: defLang, langs: [defLang, ...langs.filter((l) => l !== defLang)] };
    if (primary && primary.toLowerCase() !== th.tokens.primary.toLowerCase()) v.primary = primary;
    if (country || focus || tone !== 'friendly') v.audience = { country, focus, tone: tone === 'friendly' ? '' : tone };
    if (template) v.template_id = template;
    try {
      const f = await sfApi.create(v);
      qc.invalidateQueries({ queryKey: ['storefronts'] });
      setMade(f);
      setStep(3);
    } catch (e) { setError(errText(e, t)); } finally { setBusy(false); }
  };

  const steps: [Step, string][] = [[1, 'admin.sf_wz_step_theme'], [2, 'admin.sf_wz_step_identity'], [3, 'admin.sf_wz_step_domain']];
  return (
    <div className="mx-auto max-w-6xl">
      <PageHeader title={t('admin.sf_wz_title')} description={t('admin.sf_wz_sub')} icon={<LayoutTemplate />}
        actions={!made && <Link to="/storefronts" className={buttonClass()}>{t('admin.cancel')}</Link>} />
      <ol className="mb-6 flex flex-wrap items-center gap-x-2 gap-y-2 text-sm">
        {steps.map(([n, key], i) => (
          <li key={n} className="flex items-center gap-2" aria-current={step === n ? 'step' : undefined}>
            {i > 0 && <span className="h-px w-6 bg-border-strong sm:w-10" />}
            <span className={cn('grid size-6 place-items-center rounded-full text-xs font-semibold', step > n ? 'bg-success text-white' : step === n ? 'bg-primary text-primary-fg' : 'bg-surface-3 text-muted')}>
              {step > n ? <Check className="size-3.5" /> : n}
            </span>
            <span className={cn('font-medium', step === n ? 'text-text' : 'text-muted')}>{t(key)}</span>
          </li>
        ))}
      </ol>
      {error && <Alert tone="danger" className="mb-4">{error}</Alert>}

      {step === 1 && (
        <div className="space-y-6">
          <div role="radiogroup" aria-label={t('admin.sf_wz_step_theme')} className="grid gap-5 sm:grid-cols-2 xl:grid-cols-3">
            {d.themes.map((x) => {
              const on = x.id === theme && !template;
              return (
                <button key={x.id} type="button" role="radio" aria-checked={on} onClick={() => { setTheme(x.id); setTemplate(0); setPrimary(''); }}
                  className={cn('group overflow-hidden rounded-xl border-2 bg-surface text-left transition-shadow focus-visible:ring-3 focus-visible:ring-[var(--ring)] focus-visible:outline-none',
                    on ? 'border-primary shadow-md' : 'border-border hover:border-border-strong hover:shadow-sm')}>
                  <ThemeThumb theme={x} />
                  <span className="flex items-start gap-3 border-t border-border px-4 py-3">
                    <span className="min-w-0 flex-1">
                      <span className="block text-[15px] font-semibold text-text">{x.name}</span>
                      <span className="mt-0.5 block text-[13px] text-muted">{t(`admin.sf_theme_${x.id}_desc`)}</span>
                    </span>
                    {on && <CircleCheck className="mt-0.5 size-5 shrink-0 text-primary" />}
                  </span>
                </button>
              );
            })}
          </div>
          {d.reseller && templates.length > 0 && (
            <Card>
              <CardBody className="space-y-3">
                <div><h3 className="text-sm font-semibold text-text">{t('admin.sf_wz_templates')}</h3><p className="text-[13px] text-muted">{t('admin.sf_wz_templates_sub')}</p></div>
                <div role="radiogroup" aria-label={t('admin.sf_wz_templates')} className="flex flex-wrap gap-2">
                  {templates.map((x) => (
                    <button key={x.id} type="button" role="radio" aria-checked={template === x.id} onClick={() => { setTemplate(x.id); setTheme(x.theme_id); setPrimary(''); }}
                      className={cn('rounded-md border px-3 py-2 text-left text-sm', template === x.id ? 'border-primary bg-primary-soft text-primary' : 'border-border-strong text-text hover:bg-surface-2')}>
                      <span className="block font-medium">{x.name}</span>
                      <span className="block text-xs text-muted">{d.themes.find((y) => y.id === x.theme_id)?.name ?? x.theme_id}</span>
                    </button>
                  ))}
                </div>
              </CardBody>
            </Card>
          )}
          <div className="flex justify-end"><Button variant="primary" icon={<ArrowRight />} onClick={() => setStep(2)}>{t('admin.sf_wz_next')}</Button></div>
        </div>
      )}

      {step === 2 && (
        <form className="grid gap-6 lg:grid-cols-[minmax(0,1fr)_minmax(0,26rem)]" onSubmit={(e) => { e.preventDefault(); if (identityOk && d.can_create) create(); }}>
          <Card>
            <CardBody className="space-y-5">
              <Field label={t('admin.sf_name')} hint={t('admin.sf_wz_name_hint')} required error={taken ? t('admin.sf_name_taken') : null}>
                {(id) => (
                  <div className="flex gap-2">
                    <Input id={id} autoFocus value={name} maxLength={60} onChange={(e) => setName(e.target.value)} />
                    <Button size="icon" icon={<Shuffle />} loading={shuffling} aria-label={t('admin.sf_wz_shuffle')} title={t('admin.sf_wz_shuffle')} onClick={() => void suggest('name')} />
                  </div>
                )}
              </Field>
              <Field label={t('admin.sf_wz_colour')} hint={t('admin.sf_wz_colour_hint')}>
                {(id) => (
                  <div className="flex flex-wrap items-center gap-3">
                    <input id={id} type="color" value={isHex(color) ? color : th.tokens.primary} onChange={(e) => setPrimary(e.target.value)} className="h-9 w-12 cursor-pointer rounded-md border border-border-strong bg-surface p-0.5" />
                    <Input aria-label={t('admin.sf_wz_colour')} value={color} onChange={(e) => setPrimary(e.target.value.trim())} className="w-28 font-mono" maxLength={7} aria-invalid={!isHex(color)} />
                    {primary && <Button size="sm" variant="ghost" onClick={() => setPrimary('')}>{t('admin.sf_tok_reset')}</Button>}
                    <ContrastHint ratio={ratio} min={3} />
                  </div>
                )}
              </Field>
              <div className="grid gap-5 sm:grid-cols-2">
                <Field label={t('admin.currency')} hint={t('admin.sf_currency_hint')}>
                  {(id) => <Select id={id} value={currency} onChange={(e) => setCurrency(e.target.value)}>{d.currencies.map((c) => <option key={c} value={c}>{c}</option>)}</Select>}
                </Field>
                <Field label={t('admin.sf_default_lang')} hint={t('admin.sf_default_lang_hint')}>
                  {(id) => <Select id={id} value={defLang} onChange={(e) => { setDefLang(e.target.value); setLangs((x) => (x.includes(e.target.value) ? x : [...x, e.target.value])); }}>
                    {d.langs.map((l) => <option key={l} value={l}>{languageName(l)}</option>)}</Select>}
                </Field>
              </div>
              <fieldset>
                <legend className="mb-2 text-[13px] font-medium text-text-2">{t('admin.sf_langs')}</legend>
                <div className="flex flex-wrap gap-x-5 gap-y-2">
                  {d.langs.map((l) => <Checkbox key={l} checked={langs.includes(l)} disabled={l === defLang} label={languageName(l)}
                    onChange={(v) => setLangs((x) => (v ? [...x, l] : x.filter((y) => y !== l)))} />)}
                </div>
                <p className="mt-1.5 text-xs text-muted">{t('admin.sf_langs_hint')}</p>
              </fieldset>
              <fieldset className="border-t border-border pt-5">
                <legend className="float-left mb-1 w-full text-sm font-semibold text-text">{t('admin.sf_wz_audience')}</legend>
                <p className="clear-both mb-4 text-[13px] text-muted">{t('admin.sf_wz_audience_hint')}</p>
                <div className="grid gap-5 sm:grid-cols-2">
                  <Field label={t('admin.sf_wz_country')}>
                    {(id) => <Select id={id} value={country} onChange={(e) => setCountry(e.target.value)}>
                      <option value="">{t('admin.sf_wz_country_any')}</option>
                      {[...COUNTRY_CODES].map((c) => [c, countryName(c, lang)] as const).sort((a, b) => a[1].localeCompare(b[1], lang)).map(([c, n]) => <option key={c} value={c}>{n}</option>)}
                    </Select>}
                  </Field>
                  <Field label={t('admin.sf_wz_focus')}>
                    {(id) => <Select id={id} value={focus} onChange={(e) => setFocus(e.target.value)}>{FOCUSES.map((f) => <option key={f} value={f}>{t(`admin.sf_focus_${f || 'none'}`)}</option>)}</Select>}
                  </Field>
                  <Field label={t('admin.sf_tone')} hint={t('admin.sf_wz_tone_hint')}>
                    {(id) => <Select id={id} value={tone} onChange={(e) => setTone(e.target.value)}>{TONES.map((x) => <option key={x} value={x}>{t(`admin.sf_tone_${x}`)}</option>)}</Select>}
                  </Field>
                </div>
              </fieldset>
            </CardBody>
          </Card>
          <div className="space-y-4">
            <div className="overflow-hidden rounded-xl border border-border"><ThemeArt themeID={theme} tokens={tokens} name={name.trim() || th.name} /></div>
            <p className="text-[13px] text-muted">{t(template ? 'admin.sf_wz_result_template' : 'admin.sf_wz_result')}</p>
            <div className="flex flex-wrap justify-end gap-2">
              <Button icon={<ArrowLeft />} onClick={() => setStep(1)}>{t('admin.back')}</Button>
              <Button type="submit" variant="primary" loading={busy} disabled={!identityOk || !d.can_create}>{t('admin.sf_wz_create')}</Button>
            </div>
          </div>
        </form>
      )}

      {step === 3 && made && (
        <div className="space-y-5">
          <Alert tone="success" title={t('admin.sf_wz_made', { name: made.name })}>{t('admin.sf_wz_made_desc')}</Alert>
          <Card>
            <CardBody className="space-y-5">
              <div><h3 className="text-sm font-semibold text-text">{t('admin.sf_wz_domain_title')}</h3><p className="text-[13px] text-muted">{t('admin.sf_wz_domain_sub')}</p></div>
              <DomainBinder id={made.id} onBound={() => nav(`/storefronts/${made.id}?tab=domains`)} />
            </CardBody>
          </Card>
          <div className="flex flex-wrap justify-end gap-2">
            <Button variant="primary" icon={<ArrowRight />} onClick={() => nav(`/storefronts/${made.id}`)}>{t('admin.sf_wz_skip')}</Button>
          </div>
        </div>
      )}
    </div>
  );
}

/** Whether a colour pair reads well: the ratio against the minimum the server asks for. */
export function ContrastHint({ ratio, min }: { ratio: number; min: number }) {
  const { t } = useI18n();
  const ok = ratio >= min;
  return (
    <span className={cn('inline-flex items-center gap-1 text-xs font-medium', ok ? 'text-success' : 'text-danger')}>
      {ok ? <CircleCheck className="size-3.5" /> : <TriangleAlert className="size-3.5" />}
      {t(ok ? 'admin.sf_contrast_ok' : 'admin.sf_contrast_low', { ratio: fixed(ratio, 1), min: min.toLocaleString(formatLocale()) })}
    </span>
  );
}
