import { useState } from 'react';
import { CircleCheck, ImageIcon, Palette, RotateCcw, SwatchBook, Type } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Alert, Button, Card, CardBody, CardHeader, Field, Input, Segmented, Select, Switch, cn } from '../../components/ui';
import { AssetField, COLOR_TOKENS, contrast, contrastProblem, DENSITIES, FONT_NAMES, FONTS, HERO_STYLES, isHex, MODES, RADII, ThemeThumb, tokensOf, type EditorApi } from './shared';
import { ContrastHint } from './Wizard';

// Brand: the name, the images, the theme and its tokens (colours, fonts,
// corners, spacing, light or dark, the hero). Colours that would be hard to
// read are not sent – the hint next to them says why.

export function BrandTab({ ed }: { ed: EditorApi }) {
  const { t } = useI18n();
  const { sf, ro } = ed;
  const themes = ed.meta?.themes ?? [];
  // the tokens as typed: a colour is only sent once it is a colour and readable
  const [own, setOwn] = useState<Record<string, string>>(sf.tokens ?? {});
  const all = tokensOf(themes, sf.theme_id, own);
  const preset = tokensOf(themes, sf.theme_id);
  const badHex = COLOR_TOKENS.some((k) => own[k] && !isHex(own[k]));
  const problem = badHex ? null : contrastProblem(all);
  const commit = (next: Record<string, string>) => {
    setOwn(next);
    if (COLOR_TOKENS.every((c) => !next[c] || isHex(next[c])) && !contrastProblem(tokensOf(themes, sf.theme_id, next))) ed.patch({ tokens: next });
  };
  const setTok = (k: string, v: string) => {
    const next = { ...own, [k]: v };
    if (!v || v === preset[k]) delete next[k];
    commit(next);
  };
  const serverError = ed.saveError?.keys.some((k) => k === 'tokens' || k === 'theme_id') ? ed.saveError.message : null;
  const pickTheme = (id: string) => {
    if (id === sf.theme_id) return;
    // own colours stay when they still read well on the new theme; otherwise the theme starts clean
    const keep = contrastProblem(tokensOf(themes, id, own)) ? {} : own;
    setOwn(keep);
    ed.patch({ theme_id: id, tokens: keep });
  };

  return (
    <div className="space-y-5">
      {sf.is_default && (
        <Alert tone="info" title={t('admin.sf_default_title')}>
          {t('admin.sf_default_desc')}
          <div className="mt-3"><Switch checked={sf.landing === 'ssr'} disabled={ro} onChange={(v) => ed.patch({ landing: v ? 'ssr' : 'spa' })} label={t('admin.sf_landing')} description={t('admin.sf_landing_hint')} /></div>
        </Alert>
      )}
      <Card>
        <CardHeader icon={<SwatchBook />} title={t('admin.sf_brand_title')} description={t('admin.sf_brand_sub')} />
        <CardBody className="space-y-5">
          <Field label={t('admin.sf_name')} hint={t('admin.sf_name_hint')} required>
            {(id) => <Input id={id} value={sf.name} maxLength={60} disabled={ro} onChange={(e) => ed.patch({ name: e.target.value })} aria-invalid={!sf.name.trim()} />}
          </Field>
          <p className="text-xs text-muted">{t('admin.sf_slug_fixed', { slug: sf.slug })}</p>
          {ed.staff && !ed.own && !sf.is_default && (
            <Switch checked={sf.is_template} disabled={ro} onChange={(v) => ed.patch({ is_template: v })} label={t('admin.sf_is_template')} description={t('admin.sf_is_template_hint')} />
          )}
        </CardBody>
      </Card>

      <Card>
        <CardHeader icon={<ImageIcon />} title={t('admin.sf_images_title')} description={t('admin.sf_images_sub')} />
        <CardBody className="grid gap-5 sm:grid-cols-2">
          <AssetField sfID={sf.id} kind="logo" svg label={t('admin.brand_logo')} hint={t('admin.sf_logo_hint')} value={sf.logo} onChange={(v) => ed.patch({ logo: v })} disabled={ro} />
          <AssetField sfID={sf.id} kind="logo" svg dark label={t('admin.sf_logo_dark')} hint={t('admin.sf_logo_dark_hint')} value={sf.logo_dark} onChange={(v) => ed.patch({ logo_dark: v })} disabled={ro} />
          <AssetField sfID={sf.id} kind="favicon" label={t('admin.sf_favicon')} hint={t('admin.sf_favicon_hint')} value={sf.favicon} onChange={(v) => ed.patch({ favicon: v })} disabled={ro} />
          <AssetField sfID={sf.id} theme={sf.theme_id} kind="og" label={t('admin.sf_og')} hint={t('admin.sf_og_hint')} value={sf.og_image} onChange={(v) => ed.patch({ og_image: v })} disabled={ro} />
        </CardBody>
      </Card>

      <Card>
        <CardHeader icon={<Palette />} title={t('admin.theme')} description={t('admin.sf_theme_sub')} />
        <CardBody>
          <div role="radiogroup" aria-label={t('admin.theme')} className="grid grid-cols-2 gap-3 sm:grid-cols-3 lg:grid-cols-5">
            {themes.map((x) => {
              const on = x.id === sf.theme_id;
              return (
                <button key={x.id} type="button" role="radio" aria-checked={on} disabled={ro} onClick={() => pickTheme(x.id)} title={t(`admin.sf_theme_${x.id}_desc`)}
                  className={cn('overflow-hidden rounded-lg border-2 text-left focus-visible:ring-3 focus-visible:ring-[var(--ring)] focus-visible:outline-none', on ? 'border-primary' : 'border-border hover:border-border-strong')}>
                  <ThemeThumb theme={x} />
                  <span className="flex items-center gap-1.5 border-t border-border px-2.5 py-1.5 text-[13px] font-medium text-text">{x.name}{on && <CircleCheck className="ml-auto size-4 text-primary" />}</span>
                </button>
              );
            })}
          </div>
        </CardBody>
      </Card>

      <Card>
        <CardHeader icon={<Palette />} title={t('admin.sf_colours_title')} description={t('admin.sf_colours_sub')}
          actions={!ro && Object.keys(own).length > 0 && <Button size="sm" variant="ghost" icon={<RotateCcw />} onClick={() => { setOwn({}); ed.patch({ tokens: {} }); }}>{t('admin.sf_tok_reset_all')}</Button>} />
        <CardBody className="space-y-5">
          <div className="grid gap-x-6 gap-y-4 sm:grid-cols-2">
            {COLOR_TOKENS.map((k) => {
              const v = own[k] ?? preset[k] ?? '';
              return (
                <Field key={k} label={t(`admin.sf_tok_${k}`)} error={own[k] && !isHex(own[k]) ? t('admin.sf_tok_bad_colour') : null}>
                  {(id) => (
                    <div className="flex items-center gap-2">
                      <input id={id} type="color" disabled={ro} value={isHex(v) ? v : '#000000'} onChange={(e) => setTok(k, e.target.value)} className="h-9 w-11 shrink-0 cursor-pointer rounded-md border border-border-strong bg-surface p-0.5 disabled:cursor-not-allowed" />
                      <Input aria-label={t(`admin.sf_tok_${k}`)} disabled={ro} value={v} maxLength={7} className="w-28 font-mono" onChange={(e) => setTok(k, e.target.value.trim())} />
                      {own[k] && !ro && <Button size="icon-sm" variant="ghost" icon={<RotateCcw />} aria-label={t('admin.sf_tok_reset')} title={t('admin.sf_tok_reset')} onClick={() => setTok(k, '')} />}
                    </div>
                  )}
                </Field>
              );
            })}
          </div>
          {!badHex && (
            <div className="flex flex-wrap gap-x-6 gap-y-1.5 rounded-md bg-surface-2 px-3 py-2.5">
              <span className="flex items-center gap-2 text-xs text-text-2">{t('admin.sf_contrast_text')} <ContrastHint ratio={Math.min(contrast(all.fg, all.bg), contrast(all.fg, all.surface))} min={4.5} /></span>
              <span className="flex items-center gap-2 text-xs text-text-2">{t('admin.sf_contrast_button')} <ContrastHint ratio={contrast(all.primary_fg, all.primary)} min={3} /></span>
            </div>
          )}
          {problem && <Alert tone="danger">{t(problem === 'text' ? 'admin.sf_contrast_err_text' : 'admin.sf_contrast_err_button')} {t('admin.sf_contrast_not_saved')}</Alert>}
          {serverError && <Alert tone="danger">{serverError}</Alert>}
        </CardBody>
      </Card>

      <Card>
        <CardHeader icon={<Type />} title={t('admin.sf_type_title')} description={t('admin.sf_type_sub')} />
        <CardBody className="space-y-5">
          <div className="grid gap-5 sm:grid-cols-2">
            {(['font_heading', 'font_body'] as const).map((k) => (
              <Field key={k} label={t(`admin.sf_tok_${k}`)}>
                {(id) => <Select id={id} disabled={ro} value={all[k] ?? 'inter'} onChange={(e) => setTok(k, e.target.value)}>
                  {FONTS.map((f) => <option key={f} value={f}>{FONT_NAMES[f] ?? t('admin.sf_font_system')}</option>)}
                </Select>}
              </Field>
            ))}
          </div>
          <div className="grid gap-5 sm:grid-cols-2">
            <div className="space-y-1.5"><p className="text-[13px] font-medium text-text-2">{t('admin.sf_tok_radius')}</p>
              <Segmented size="sm" value={all.radius ?? 'md'} onChange={(v) => !ro && setTok('radius', v)} options={RADII.map((r) => ({ value: r as string, label: t(`admin.sf_radius_${r}`) }))} /></div>
            <div className="space-y-1.5"><p className="text-[13px] font-medium text-text-2">{t('admin.sf_tok_density')}</p>
              <Segmented size="sm" value={all.density ?? 'normal'} onChange={(v) => !ro && setTok('density', v)} options={DENSITIES.map((r) => ({ value: r as string, label: t(`admin.sf_density_${r}`) }))} /></div>
            <div className="space-y-1.5"><p className="text-[13px] font-medium text-text-2">{t('admin.sf_tok_mode')}</p>
              <Segmented size="sm" value={all.mode ?? 'light'} onChange={(v) => !ro && setTok('mode', v)} options={MODES.map((r) => ({ value: r as string, label: t(`admin.sf_mode_${r}`) }))} />
              <p className="text-xs text-muted">{t('admin.sf_tok_mode_hint')}</p></div>
            <Field label={t('admin.sf_tok_hero_style')} hint={t('admin.sf_tok_hero_style_hint')}>
              {(id) => <Select id={id} disabled={ro} value={all.hero_style ?? 'gradient'} onChange={(e) => setTok('hero_style', e.target.value)}>
                {HERO_STYLES.map((h) => <option key={h} value={h}>{t(`admin.sf_hero_${h}`)}</option>)}
              </Select>}
            </Field>
          </div>
        </CardBody>
      </Card>
    </div>
  );
}
