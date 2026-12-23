import { createContext, lazy, Suspense, useContext, useId, useRef, useState, type CSSProperties, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { ImageUp, Images, Trash2 } from 'lucide-react';
import { useI18n } from '../../lib/i18n';
import { Badge, Button, Input, Segmented, Textarea, cn, useToastError, type Tone } from '../../components/ui';
import { assetsKey, ImageLibrary, MAX_IMAGE } from './ImageLibrary';
import { sfApi, type AssetKind, type DemoPurpose, type FixAction, type HealthItem, type L, type ListData, type PatchKey, type SFReason, type SFStatus, type Storefront, type StorefrontPage, type StorefrontPatch, type Theme } from './api';

// What the storefront screens share: the theme tokens and their contrast
// rule, the theme pictures drawn in CSS, the per-language field, the image
// upload and the rich text field.

export const COLOR_TOKENS = ['primary', 'primary_fg', 'accent', 'bg', 'surface', 'fg', 'muted'] as const;
export const FONTS = ['inter', 'archivo', 'oswald', 'barlow-condensed', 'source-serif', 'system'] as const;
export const RADII = ['none', 'sm', 'md', 'lg', 'xl'] as const;
export const DENSITIES = ['compact', 'normal', 'airy'] as const;
export const MODES = ['dark', 'light'] as const;
export const HERO_STYLES = ['posters', 'gradient', 'image', 'plain'] as const;
export const FOCUSES = ['', 'sports', 'movies', 'family', 'expats'] as const;
export const TONES = ['friendly', 'formal', 'short'] as const;
export const POST_KINDS = ['blog', 'news', 'offer', 'help'] as const;

/** Font names as they are written (names, not words to translate). */
export const FONT_NAMES: Record<string, string> = { inter: 'Inter', archivo: 'Archivo', oswald: 'Oswald', 'barlow-condensed': 'Barlow Condensed', 'source-serif': 'Source Serif' };
const FONT_STACKS: Record<string, string> = {
  inter: 'Inter, system-ui, sans-serif',
  archivo: 'Archivo, "Arial Black", system-ui, sans-serif',
  oswald: 'Oswald, "Arial Narrow", "Roboto Condensed", sans-serif',
  'barlow-condensed': '"Barlow Condensed", "Arial Narrow", "Roboto Condensed", sans-serif',
  'source-serif': '"Source Serif 4", Georgia, "Times New Roman", serif',
  system: 'system-ui, sans-serif',
};
const RADIUS_EM: Record<string, number> = { none: 0, sm: 0.25, md: 0.5, lg: 0.9, xl: 1.4 };

const HEX = /^#[0-9a-fA-F]{6}$/;
export const isHex = (v: string) => HEX.test(v);

/** WCAG contrast ratio of two #rrggbb colours (1-21; 0 for a bad value) – the rule the server checks tokens with. */
export function contrast(a: string, b: string): number {
  const lum = (hex: string) => {
    if (!isHex(hex)) return null;
    const n = parseInt(hex.slice(1), 16);
    const lin = (c: number) => (c <= 0.04045 ? c / 12.92 : ((c + 0.055) / 1.055) ** 2.4);
    return 0.2126 * lin(((n >> 16) & 255) / 255) + 0.7152 * lin(((n >> 8) & 255) / 255) + 0.0722 * lin((n & 255) / 255);
  };
  const la = lum(a), lb = lum(b);
  if (la === null || lb === null) return 0;
  return (Math.max(la, lb) + 0.05) / (Math.min(la, lb) + 0.05);
}

/** The tokens of a storefront: the theme's preset with its own values on top. */
export function tokensOf(themes: Theme[] | undefined, themeID: string, own?: Record<string, string>): Record<string, string> {
  const out: Record<string, string> = { ...(themes?.find((x) => x.id === themeID) ?? themes?.[0])?.tokens };
  for (const [k, v] of Object.entries(own ?? {})) if (v) out[k] = v;
  return out;
}

/** What the server would refuse: text on the page under 4.5, the button text under 3. */
export function contrastProblem(tk: Record<string, string>): 'text' | 'button' | null {
  if (contrast(tk.fg, tk.bg) < 4.5 || contrast(tk.fg, tk.surface) < 4.5) return 'text';
  if (contrast(tk.primary_fg, tk.primary) < 3) return 'button';
  return null;
}

const statusTone: Record<SFStatus, Tone> = { draft: 'warning', published: 'success', disabled: 'neutral' };
export function StatusPill({ status }: { status: SFStatus }) {
  const { t } = useI18n();
  return <Badge tone={statusTone[status] ?? 'neutral'} dot>{t(`admin.sf_status_${status}`)}</Badge>;
}

/** The logo of a storefront, or its initial on the main colour. */
export function SfLogo({ sf, themes, size = 40 }: { sf: Pick<Storefront, 'logo' | 'name' | 'theme_id' | 'tokens'>; themes?: Theme[]; size?: number }) {
  const tk = tokensOf(themes, sf.theme_id, sf.tokens);
  if (sf.logo) return <img src={sf.logo} alt="" className="shrink-0 rounded-md border border-border bg-surface-2 object-contain p-1" style={{ width: size, height: size }} />;
  return (
    <span aria-hidden className="grid shrink-0 place-items-center rounded-md font-semibold" style={{ width: size, height: size, background: tk.primary ?? 'var(--color-primary)', color: tk.primary_fg ?? '#fff', fontSize: size * 0.45 }}>
      {(sf.name.trim()[0] ?? '?').toUpperCase()}
    </span>
  );
}

// ---- theme pictures ---------------------------------------------------------

const mix = (c: string, pct: number, other = 'transparent') => `color-mix(in srgb, ${c} ${pct}%, ${other})`;
const Bar = ({ w, c, h = 0.5, style }: { w: string; c: string; h?: number; style?: CSSProperties }) => <span style={{ display: 'block', width: w, height: `${h}em`, background: c, borderRadius: '1em', ...style }} />;

/** A theme in a picker: the picture of its real home page (theme.thumb, 640×400), else drawn from its tokens. */
export function ThemeThumb({ theme: x }: { theme: Theme }) {
  if (!x.thumb) return <ThemeArt themeID={x.id} tokens={x.tokens} name={x.name} />;
  return <img src={x.thumb} alt={x.name} width={640} height={400} loading="lazy" className="block aspect-[16/10] h-auto w-full object-cover" />;
}

/**
 * A theme as a small picture of its home page, drawn from its tokens: each
 * theme has its own layout, so they look like different sites. Shapes and the
 * given name only – no sample words, no real titles.
 */
export function ThemeArt({ themeID, tokens: k, name, className }: { themeID: string; tokens: Record<string, string>; name: string; className?: string }) {
  const r = `${RADIUS_EM[k.radius] ?? 0.5}em`;
  const head: CSSProperties = { fontFamily: FONT_STACKS[k.font_heading] ?? FONT_STACKS.inter, color: k.fg, lineHeight: 1.05 };
  const btn = (extra?: CSSProperties) => <span style={{ display: 'inline-block', width: '6.5em', height: '1.7em', background: k.primary, borderRadius: r, ...extra }} />;
  const nav = (
    <div style={{ display: 'flex', alignItems: 'center', gap: '0.8em', padding: '0.9em 1.4em' }}>
      <span style={{ width: '1.1em', height: '1.1em', background: k.primary, borderRadius: themeID === 'clean' ? '50%' : r }} />
      <Bar w="4em" c={k.fg} h={0.45} />
      <span style={{ flex: 1 }} />
      <Bar w="2.4em" c={k.muted} h={0.35} /><Bar w="2.4em" c={k.muted} h={0.35} /><Bar w="2.4em" c={k.muted} h={0.35} />
      {themeID !== 'minimal' && btn({ width: '3.6em', height: '1.2em' })}
    </div>
  );
  let body: ReactNode;
  if (themeID === 'cinema') {
    body = (
      <div style={{ position: 'relative', flex: 1, overflow: 'hidden' }}>
        <div style={{ position: 'absolute', inset: '38% -4% -22% -4%', display: 'flex', gap: '0.7em', transform: 'rotate(-5deg)' }}>
          {[k.primary, k.accent, k.muted, k.primary, k.accent, k.muted, k.primary].map((c, i) => (
            <span key={i} style={{ flex: 1, borderRadius: r, background: `linear-gradient(160deg, ${mix(c, 55, k.surface)}, ${k.surface})`, marginTop: i % 2 ? '1.4em' : 0 }} />
          ))}
        </div>
        <div style={{ position: 'absolute', inset: 0, background: `linear-gradient(180deg, ${k.bg} 30%, ${mix(k.bg, 35)} 100%)` }} />
        <div style={{ position: 'relative', padding: '1.6em 1.6em 0' }}>
          <div style={{ ...head, fontSize: '2.9em', fontWeight: 600, textTransform: 'uppercase', letterSpacing: '0.02em' }}>{name}</div>
          <Bar w="46%" c={k.muted} style={{ marginTop: '1em' }} /><Bar w="34%" c={k.muted} style={{ marginTop: '0.5em' }} />
          <div style={{ display: 'flex', gap: '0.7em', marginTop: '1.3em' }}>{btn()}<span style={{ width: '5em', height: '1.7em', border: `0.12em solid ${k.muted}`, borderRadius: r }} /></div>
        </div>
      </div>
    );
  } else if (themeID === 'clean') {
    body = (
      <div style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', padding: '1.5em 1.6em 0', background: `radial-gradient(60% 70% at 50% 0%, ${mix(k.primary, 16)}, transparent), radial-gradient(40% 50% at 85% 10%, ${mix(k.accent, 18)}, transparent)` }}>
        <span style={{ width: '5.5em', height: '1.1em', borderRadius: '1em', background: mix(k.primary, 14), border: `0.08em solid ${mix(k.primary, 35)}` }} />
        <div style={{ ...head, fontSize: '2.5em', fontWeight: 700, letterSpacing: '-0.03em', marginTop: '0.35em' }}>{name}</div>
        <Bar w="52%" c={k.muted} style={{ marginTop: '0.9em' }} /><Bar w="38%" c={k.muted} style={{ marginTop: '0.5em' }} />
        <div style={{ marginTop: '1.1em' }}>{btn({ borderRadius: '2em', boxShadow: `0 0.5em 1.2em ${mix(k.primary, 35)}` })}</div>
        <div style={{ display: 'flex', gap: '0.9em', width: '100%', marginTop: '1.4em', flex: 1 }}>
          {[0, 1, 2].map((i) => (
            <span key={i} style={{ flex: 1, background: k.surface, borderRadius: `${r} ${r} 0 0`, border: `0.08em solid ${i === 1 ? k.primary : mix(k.fg, 10)}`, borderBottom: 0, padding: '0.8em', boxShadow: `0 0.3em 1em ${mix(k.fg, 6)}` }}>
              <Bar w="50%" c={k.fg} h={0.4} /><Bar w="70%" c={i === 1 ? k.primary : k.muted} h={0.8} style={{ marginTop: '0.6em' }} />
            </span>
          ))}
        </div>
      </div>
    );
  } else if (themeID === 'bold') {
    body = (
      <div style={{ flex: 1, display: 'flex', gap: '1.4em', padding: '1.2em 1.6em 1.6em', alignItems: 'stretch' }}>
        <div style={{ flex: 1.15, display: 'flex', flexDirection: 'column', justifyContent: 'center' }}>
          <div style={{ ...head, fontSize: '3.4em', fontWeight: 800, letterSpacing: '-0.04em' }}>
            <span style={{ background: `linear-gradient(transparent 58%, ${k.accent} 58%)` }}>{name}</span>
          </div>
          <Bar w="80%" c={k.muted} style={{ marginTop: '1.1em', borderRadius: 0 }} /><Bar w="55%" c={k.muted} style={{ marginTop: '0.5em', borderRadius: 0 }} />
          <div style={{ marginTop: '1.3em' }}>{btn({ boxShadow: `0.35em 0.35em 0 ${k.fg}`, height: '2em', width: '7.5em' })}</div>
        </div>
        <div style={{ flex: 1, position: 'relative' }}>
          <span style={{ position: 'absolute', inset: '0 0.8em 0.8em 0', background: k.primary, border: `0.14em solid ${k.fg}` }} />
          <span style={{ position: 'absolute', right: 0, bottom: 0, width: '46%', height: '46%', background: k.accent, border: `0.14em solid ${k.fg}` }} />
          <span style={{ position: 'absolute', left: '12%', top: '14%', width: '34%', height: '0.7em', background: k.primary_fg }} />
        </div>
      </div>
    );
  } else if (themeID === 'minimal') {
    body = (
      <div style={{ flex: 1, display: 'flex', flexDirection: 'column', alignItems: 'center', padding: '0 1.6em' }}>
        <span style={{ width: '100%', height: '0.06em', background: mix(k.fg, 18) }} />
        <div style={{ ...head, fontSize: '2.7em', fontWeight: 500, marginTop: '0.95em', fontStyle: 'italic' }}>{name}</div>
        <span style={{ width: '2.4em', height: '0.1em', background: k.accent, margin: '1em 0' }} />
        <Bar w="44%" c={k.muted} h={0.4} /><Bar w="36%" c={k.muted} h={0.4} style={{ marginTop: '0.5em' }} />
        <span style={{ marginTop: '1.2em', width: '5em', height: '0.45em', background: k.primary, boxShadow: `0 0.5em 0 -0.19em ${k.primary}` }} />
        <div style={{ width: '70%', marginTop: '1.9em', flex: 1, borderTop: `0.06em solid ${mix(k.fg, 18)}` }}>
          {[0, 1, 2].map((i) => (
            <div key={i} style={{ display: 'flex', alignItems: 'center', justifyContent: 'space-between', padding: '0.75em 0', borderBottom: `0.06em solid ${mix(k.fg, 18)}` }}>
              <Bar w="34%" c={k.fg} h={0.4} /><Bar w="12%" c={k.primary} h={0.4} />
            </div>
          ))}
        </div>
      </div>
    );
  } else if (themeID === 'clarity') {
    const rule = `0.06em solid ${mix(k.fg, 14)}`;
    body = (
      <div style={{ flex: 1, display: 'flex', gap: '1.4em', padding: '0 1.6em', borderTop: rule }}>
        <div style={{ width: '18%', paddingTop: '1.5em', borderRight: rule }}>
          {[0, 1, 2, 3, 4].map((i) => (
            <div key={i} style={{ display: 'flex', alignItems: 'center', gap: '0.4em', marginTop: i ? '0.75em' : 0 }}>
              <Bar w="0.9em" c={k.primary} h={0.35} /><Bar w={`${58 - i * 6}%`} c={k.muted} h={0.3} />
            </div>
          ))}
        </div>
        <div style={{ flex: 1, display: 'flex', flexDirection: 'column', paddingTop: '1.3em' }}>
          <Bar w="18%" c={k.muted} h={0.3} />
          <div style={{ ...head, fontSize: '2.5em', fontWeight: 700, letterSpacing: '-0.02em', marginTop: '0.35em' }}>{name}</div>
          <Bar w="70%" c={k.muted} style={{ marginTop: '0.9em' }} /><Bar w="50%" c={k.muted} style={{ marginTop: '0.5em' }} />
          <div style={{ marginTop: '1.1em' }}>{btn()}</div>
          <div style={{ display: 'grid', gridTemplateColumns: 'repeat(4, 1fr)', gap: '0.8em', marginTop: 'auto', marginBottom: '1.2em', paddingTop: '0.8em', borderTop: rule }}>
            {[0, 1, 2, 3].map((i) => (
              <div key={i} style={{ display: 'flex', alignItems: 'center', gap: '0.35em' }}>
                <span style={{ width: '0.7em', height: '0.7em', flex: 'none', border: `0.12em solid ${k.primary}`, borderRadius: r }} /><Bar w="70%" c={k.muted} h={0.3} />
              </div>
            ))}
          </div>
        </div>
      </div>
    );
  } else {
    body = (
      <div style={{ position: 'relative', flex: 1, overflow: 'hidden', background: `repeating-linear-gradient(115deg, transparent 0 2.2em, ${mix(k.surface, 90)} 2.2em 4.4em)` }}>
        <span style={{ position: 'absolute', right: '-6%', top: '-10%', width: '44%', height: '130%', background: `linear-gradient(180deg, ${mix(k.primary, 85)}, ${mix(k.accent, 60)})`, transform: 'skewX(-14deg)' }} />
        <div style={{ position: 'relative', padding: '1.5em 1.6em 0' }}>
          <span style={{ display: 'inline-block', width: '4.6em', height: '1em', background: k.accent, transform: 'skewX(-14deg)' }} />
          <div style={{ ...head, fontSize: '3.5em', fontWeight: 700, fontStyle: 'italic', textTransform: 'uppercase', marginTop: '0.12em' }}>{name}</div>
          <Bar w="40%" c={k.muted} style={{ marginTop: '0.9em', borderRadius: 0 }} />
          <div style={{ marginTop: '1.1em' }}>{btn({ transform: 'skewX(-14deg)', height: '1.9em' })}</div>
        </div>
        <div style={{ position: 'absolute', left: 0, right: 0, bottom: 0, display: 'flex', gap: '0.8em', padding: '0.7em 1.6em', background: k.surface, borderTop: `0.14em solid ${k.primary}` }}>
          {[0, 1, 2, 3].map((i) => <span key={i} style={{ flex: 1, height: '0.9em', background: mix(i === 0 ? k.primary : k.muted, i === 0 ? 100 : 35) }} />)}
        </div>
      </div>
    );
  }
  return (
    <div aria-hidden className={cn('overflow-hidden', className)} style={{ containerType: 'inline-size', aspectRatio: '16 / 10', background: k.bg }}>
      <div style={{ fontSize: '2.6cqw', height: '100%', display: 'flex', flexDirection: 'column', color: k.fg, fontFamily: FONT_STACKS[k.font_body] ?? FONT_STACKS.inter }}>
        {nav}
        {body}
      </div>
    </div>
  );
}

// ---- texts per language -----------------------------------------------------

interface EditLang { lang: string; setLang: (l: string) => void; langs: string[]; def: string }
const EditLangContext = createContext<EditLang>({ lang: 'en', setLang: () => {}, langs: ['en'], def: 'en' });
export const EditLangProvider = EditLangContext.Provider;
export const useEditLang = () => useContext(EditLangContext);

/** The language the fields below are written in (and the preview shows). */
export function LangStrip({ className }: { className?: string }) {
  const { t, languageName } = useI18n();
  const { lang, setLang, langs, def } = useEditLang();
  if (langs.length < 2) return null;
  return (
    <div className={cn('flex flex-wrap items-center gap-2', className)}>
      <span className="text-[13px] text-muted">{t('admin.sf_lang_editing')}</span>
      <Segmented size="sm" value={lang} onChange={setLang} options={langs.map((l) => ({ value: l, label: l === def ? `${languageName(l)} ★` : languageName(l) }))} />
    </div>
  );
}

/** The length of a text as the server counts it: in characters (an emoji is one, not two). */
export const charCount = (v: string) => [...v].length;

/**
 * A text in the language being edited; the other languages keep theirs. Languages still empty are listed next to the label.
 * `max` is the server's limit (a longer text is cut there); `recommend` is the length that reads best (search engines show
 * titles of 10-70 characters in full): the counter turns amber outside it.
 */
export function LField({ label, value, onChange, rows, hint, disabled, max, recommend }: {
  label: ReactNode; value: L | undefined | null; onChange: (v: L) => void; rows?: number; hint?: ReactNode; disabled?: boolean; max?: number; recommend?: [number, number];
}) {
  const { t } = useI18n();
  const { lang, setLang, langs, def } = useEditLang();
  const id = useId();
  const v = value ?? {};
  const set = (text: string) => {
    // over the limit: a paste into an empty field is cut there; anything else that grows the text is not taken (cutting would eat its end)
    if (max && charCount(text) > max) {
      if (v[lang]) return;
      text = [...text].slice(0, max).join('');
    }
    const next = { ...v, [lang]: text };
    if (!text) delete next[lang];
    onChange(next);
  };
  const missing = langs.filter((l) => !v[l]?.trim());
  const placeholder = lang === def ? undefined : v[def] || v.en;
  const len = charCount(v[lang] ?? '');
  const off = recommend && len > 0 && (len < recommend[0] || len > recommend[1]);
  const counter = max ? (
    <span className={cn('tabular shrink-0', len >= max ? 'font-medium text-danger' : off || len > max * 0.9 ? 'text-warning' : '')}
      title={recommend ? t('admin.sf_len_recommend', { min: recommend[0], max: recommend[1] }) : undefined}>
      {len}/{recommend ? recommend[1] : max}{recommend && len > recommend[1] ? ` (${t('admin.sf_len_max', { n: max })})` : ''}
    </span>
  ) : null;
  return (
    <div className="space-y-1.5">
      <div className="flex flex-wrap items-center justify-between gap-x-3 gap-y-1">
        <label htmlFor={id} className="text-[13px] font-medium text-text-2">{label}</label>
        {langs.length > 1 && missing.length > 0 && missing.length < langs.length && (
          <span className="flex items-center gap-1 text-[11px] text-muted">
            {t('admin.sf_lang_missing')}
            {missing.map((l) => <button key={l} type="button" onClick={() => setLang(l)} className="rounded bg-warning-soft px-1 font-semibold text-warning uppercase hover:opacity-80">{l}</button>)}
          </span>
        )}
      </div>
      {rows
        ? <Textarea id={id} rows={rows} disabled={disabled} value={v[lang] ?? ''} placeholder={placeholder} onChange={(e) => set(e.target.value)} />
        : <Input id={id} disabled={disabled} value={v[lang] ?? ''} placeholder={placeholder} onChange={(e) => set(e.target.value)} />}
      {(hint || counter) && <p className="flex justify-between gap-3 text-xs text-muted"><span>{hint}</span>{counter}</p>}
    </div>
  );
}

// ---- images -----------------------------------------------------------------

/** An image of the storefront: shows it, picks one of the library (its uploads, the demo pictures), uploads another (PNG, JPEG, WebP; logos also SVG), or takes it off. */
export function AssetField({ sfID, kind, value, onChange, label, hint, disabled, dark, svg, theme, purposes }: {
  sfID: number; kind: AssetKind; value: string; onChange: (path: string) => void; label: ReactNode; hint?: ReactNode; disabled?: boolean;
  /** the storefront's theme as edited: its demo pictures come first in the library */
  theme?: string;
  /** the demo pictures drawn for the field, the best first: they come first in the library */
  purposes?: DemoPurpose[];
  /** show it on a dark ground (a logo for dark pages) */
  dark?: boolean; svg?: boolean;
}) {
  const { t } = useI18n();
  const qc = useQueryClient();
  const toastError = useToastError();
  const file = useRef<HTMLInputElement>(null);
  const [busy, setBusy] = useState(false);
  const [library, setLibrary] = useState(false);
  const upload = async (f: File) => {
    if (f.size > MAX_IMAGE) { toastError(new Error(t('admin.sf_asset_too_big'))); return; }
    setBusy(true);
    try { onChange((await sfApi.upload(sfID, f, kind)).path); qc.invalidateQueries({ queryKey: assetsKey(sfID) }); } catch (e) { toastError(e); } finally { setBusy(false); }
  };
  return (
    <div className="space-y-1.5">
      <p className="text-[13px] font-medium text-text-2">{label}</p>
      <div className="flex flex-wrap items-center gap-x-3 gap-y-2">
        <button type="button" disabled={disabled} onClick={() => setLibrary(true)} aria-label={t('admin.sf_lib_choose')} title={t('admin.sf_lib_choose')}
          className={cn('grid h-14 w-24 shrink-0 place-items-center overflow-hidden rounded-md border border-border enabled:hover:border-primary', dark ? 'bg-neutral-900' : 'bg-surface-2')}>
          {value ? <img src={value} alt="" className="max-h-full max-w-full object-contain" /> : <span className={cn('text-xs', dark ? 'text-neutral-400' : 'text-muted')}>–</span>}
        </button>
        <input ref={file} type="file" accept={`image/png,image/jpeg,image/webp${svg ? ',image/svg+xml' : ''}`} className="hidden"
          onChange={(e) => { const x = e.target.files?.[0]; if (x) upload(x); e.target.value = ''; }} />
        <span className="flex flex-wrap items-center gap-2">
          <Button size="sm" icon={<Images />} disabled={disabled || busy} onClick={() => setLibrary(true)}>{t('admin.sf_lib_choose')}</Button>
          <Button size="sm" variant="ghost" icon={<ImageUp />} loading={busy} disabled={disabled} onClick={() => file.current?.click()}>{t('admin.brand_upload')}</Button>
          {value && <Button size="sm" variant="ghost" icon={<Trash2 />} disabled={disabled} onClick={() => onChange('')}>{t('admin.remove')}</Button>}
        </span>
      </div>
      {hint && <p className="text-xs text-muted">{hint}</p>}
      {library && <ImageLibrary sfID={sfID} kind={kind} value={value} svg={svg} theme={theme} purposes={purposes} onPick={onChange} onClose={() => setLibrary(false)} />}
    </div>
  );
}

// ---- rich text --------------------------------------------------------------

const MailEditor = lazy(() => import('../../components/MailEditor').then((m) => ({ default: m.MailEditor })));

/** Formatted text (the editor of the newsletter); the server keeps what its allow-list permits. */
export function RichText({ value, onChange, placeholder }: { value: string; onChange: (html: string) => void; placeholder?: string }) {
  return (
    <Suspense fallback={<div className="h-64 rounded-xl border border-border" />}>
      <MailEditor value={value} onChange={onChange} placeholder={placeholder} placeholders={[]} />
    </Suspense>
  );
}

// ---- the editor's hand to its tabs ------------------------------------------

export type TabKey = 'brand' | 'pages' | 'offer' | 'seo' | 'legal' | 'options' | 'domains' | 'posts' | 'reviews' | 'stats' | 'health';
/** Where a link of a finding leads: the tab, the page, the section, the field and the languages it is about (comma-separated). */
export interface Jump { tab: TabKey; page?: string; section?: string; field?: string; lang?: string }

/** What a tab of the editor gets: the storefront as edited, and how to change it. */
export interface EditorApi {
  sf: Storefront;
  /** nothing can be changed (a viewer, a closed storefront) */
  ro: boolean;
  /** a reseller's storefront: own prices, no restream, no price adjustment */
  own: boolean;
  /** the signed-in account is the operator's staff */
  staff: boolean;
  meta: ListData | undefined;
  tokens: Record<string, string>;
  /** changes fields; saved a moment later */
  patch: (p: StorefrontPatch) => void;
  /** the last save the server refused, with the fields it carried */
  saveError: { message: string; keys: PatchKey[] } | null;
  pages: StorefrontPage[];
  /**
   * changes a page (by its path); saved a moment later, and undoable. Quick changes to one page (typing) are one step;
   * `step` makes the change a step of its own (adding, moving, deleting a section).
   */
  setPage: (path: string, fn: (p: StorefrontPage) => StorefrontPage, step?: boolean) => void;
  addPage: (p: StorefrontPage) => void;
  removePage: (path: string) => Promise<void>;
  orderPages: (paths: string[]) => void;
  page: string;
  setPagePath: (path: string) => void;
  /** the section a jump link asked for (opened and scrolled to) */
  focus: string | null;
  /** the field of the page a jump link asked for (page title or description: the page settings open) */
  focusField: string | null;
  /** the field was shown: a later visit of the page does not open it again */
  clearFocusField: () => void;
  /** the section picked in the list or in the preview (outlined in the preview) */
  selected: string | null;
  select: (id: string | null) => void;
  /** counts undo and redo: the forms start again from the restored state */
  rev: number;
  sectionTypes: string[];
  icons: string[];
  jump: (to: Jump) => void;
  /** saves what is pending now */
  flush: () => Promise<boolean>;
  /** fills the storefront with demo content from its theme (replace: the standard pages made again) and reloads the editor */
  fill: (replace: boolean) => Promise<void>;
  /** rewrites what a finding of the distinctness check is about from the copy bank and reloads the editor */
  rewrite: (r: SFReason) => Promise<void>;
  /** applies a fix of a health finding and reloads the editor */
  fix: (it: HealthItem, action: FixAction) => Promise<void>;
  /** applies the safe fix of every finding and reloads the editor; how many were applied */
  fixAll: () => Promise<number>;
}

/** A group of fields inside a card. */
export function Group({ title, hint, children, className }: { title?: ReactNode; hint?: ReactNode; children: ReactNode; className?: string }) {
  return (
    <section className={cn('space-y-4', className)}>
      {title && <div><h4 className="text-sm font-semibold text-text">{title}</h4>{hint && <p className="mt-0.5 text-[13px] text-muted">{hint}</p>}</div>}
      {children}
    </section>
  );
}

/** An error as a sentence (the storefront API's message as it came). */
export function errText(e: unknown, _t?: (key: string) => string): string {
  return e instanceof Error ? e.message : String(e);
}
