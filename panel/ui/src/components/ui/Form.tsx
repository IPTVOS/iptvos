import { createContext, forwardRef, useContext, useEffect, useId, useLayoutEffect, useRef, useState, type InputHTMLAttributes, type ReactNode, type SelectHTMLAttributes, type TextareaHTMLAttributes } from 'react';
import { ChevronDown } from 'lucide-react';
import { creditField } from '../../lib/credits';
import { fmtAmount, parseAmount } from '../../lib/format';
import { useI18n } from '../../lib/i18n';
import { cn } from './cn';
import { Menu } from './Menu';
import { useInToolbar } from './toolbar';

/**
 * A problem of one field, thrown by a form's submit (`throw new FieldError('amount', 'Enter an
 * amount')`): FormModal shows it under the Field of that `name` – not above the form – and
 * puts the cursor there.
 */
export class FieldError extends Error {
  field: string;
  constructor(field: string, message: string) { super(message); this.field = field; }
}

/** The field error of the form around (FormModal), read by Field `name`. */
export const FieldErrorContext = createContext<{ field: string; message: string } | null>(null);

const control =
  'h-9 w-full rounded-md border border-border-strong bg-surface px-3 text-sm text-text placeholder:text-muted ' +
  'transition-shadow focus:border-primary focus:outline-none focus:ring-3 focus:ring-[var(--ring)] ' +
  'disabled:cursor-not-allowed disabled:bg-surface-2 disabled:text-muted aria-[invalid=true]:border-danger';

/**
 * Label + control + hint/error. Pass the control as children; `id` is wired automatically via
 * render prop. `name`: the field a FormModal's FieldError (or a mapped API error) names – its
 * message then shows here, under the control.
 */
export function Field({ label, hint, error: own, required, children, className, name }: {
  label: ReactNode;
  hint?: ReactNode;
  error?: string | null;
  required?: boolean;
  children: (id: string) => ReactNode;
  className?: string;
  name?: string;
}) {
  const id = useId();
  const form = useContext(FieldErrorContext);
  const mine = !!name && form?.field === name;
  const error = own || (mine ? form.message : null);
  useEffect(() => { if (mine) document.getElementById(id)?.focus(); }, [mine, form, id]);
  return (
    <div className={cn('space-y-1.5', className)}>
      <label htmlFor={id} className="block text-[13px] leading-5 font-medium text-text-2">
        {label}
        {required && <span className="ml-0.5 text-danger">*</span>}
      </label>
      {children(id)}
      {error ? <p className="text-xs text-danger">{error}</p> : hint ? <p className="text-xs text-muted">{hint}</p> : null}
    </div>
  );
}

export const Input = forwardRef<HTMLInputElement, InputHTMLAttributes<HTMLInputElement> & { leading?: ReactNode; trailing?: ReactNode }>(
  function Input({ className, leading, trailing, ...rest }, ref) {
    if (!leading && !trailing) return <input ref={ref} className={cn(control, className)} {...rest} />;
    return (
      <div className="relative">
        {leading && <span className="pointer-events-none absolute top-1/2 left-3 -translate-y-1/2 text-muted [&_svg]:size-4">{leading}</span>}
        <input ref={ref} className={cn(control, leading && 'pl-9', trailing && 'pr-10', className)} {...rest} />
        {trailing && <span className="absolute top-1/2 right-1 -translate-y-1/2">{trailing}</span>}
      </div>
    );
  },
);

/**
 * A number field that can be cleared and retyped: while it has the focus the text is the user's
 * own (empty allowed). Each change is reported as a number – clamped to `min`/`max`, `fallback`
 * (else 0, clamped) when empty – and on blur the text shows that number again.
 */
export const NumberInput = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'value' | 'defaultValue' | 'onChange' | 'min' | 'max'> & {
  value: number | null | undefined;
  onChange: (v: number) => void;
  min?: number;
  max?: number;
  /** reported when the field is empty or not a number */
  fallback?: number;
  /** whole numbers only (rounded) */
  integer?: boolean;
  /** decimal places kept (rounded): credits have one (CreditInput) */
  decimals?: number;
  leading?: ReactNode;
  trailing?: ReactNode;
}>(function NumberInput({ value, onChange, min, max, fallback, integer, decimals, onBlur, ...rest }, ref) {
  const [text, setText] = useState<string | null>(null);
  const toNumber = (s: string) => {
    let n = s.trim() === '' ? NaN : Number(s.replace(',', '.'));
    if (!Number.isFinite(n)) n = fallback ?? 0;
    if (integer) n = Math.round(n);
    if (decimals !== undefined) n = Math.round(n * 10 ** decimals) / 10 ** decimals || 0;
    if (min !== undefined) n = Math.max(min, n);
    if (max !== undefined) n = Math.min(max, n);
    return n;
  };
  return (
    <Input ref={ref} type="number" inputMode={integer ? 'numeric' : 'decimal'} min={min} max={max} {...rest}
      value={text ?? (value == null || !Number.isFinite(value) ? '' : String(value))}
      onChange={(e) => { setText(e.target.value); const n = toNumber(e.target.value); if (n !== value) onChange(n); }}
      onBlur={(e) => { setText(null); onBlur?.(e); }} />
  );
});

/**
 * A number of credits: one decimal place (2.5; panel/internal/credit). The text is read as the panel reads it
 * (lib/credits parseCredits: "2.5", "2,5", "2.50"); a second decimal place ("2.55") is refused, not rounded –
 * the field is marked invalid (a modal's submit stops there) and its value stays as it was.
 */
export const CreditInput = forwardRef<HTMLInputElement, Omit<Parameters<typeof NumberInput>[0], 'integer' | 'decimals' | 'step'> & {
  /** whether the text is an amount of credits – for a field that shows a message */
  onValidity?: (ok: boolean) => void;
}>(function CreditInput({ value, onChange, min, max, fallback, onBlur, onValidity, leading, trailing, className, ...rest }, ref) {
  const [text, setText] = useState<string | null>(null);
  const opts = { min, max, fallback };
  const invalid = text != null && creditField(text, opts) === null;
  return (
    <Input ref={ref} type="text" inputMode="decimal" autoComplete="off" {...rest} leading={leading} trailing={trailing}
      className={cn('tabular', className)} aria-invalid={invalid || rest['aria-invalid']}
      value={text ?? (value == null || !Number.isFinite(value) ? '' : String(value))}
      onChange={(e) => {
        setText(e.target.value);
        const n = creditField(e.target.value, opts);
        onValidity?.(n !== null);
        if (n !== null && n !== value) onChange(n);
      }}
      onBlur={(e) => { if (text != null && creditField(text, opts) !== null) setText(null); onBlur?.(e); }} />
  );
});

/**
 * An amount of money, kept in cents: "49", "49,90", "49.90", "1.234,50" – the last comma or dot
 * is the decimal one. Each change is reported (null: empty, or not an amount – the field is then
 * marked invalid); on blur the text shows the amount as the page's language writes it.
 */
export const MoneyInput = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'value' | 'defaultValue' | 'onChange'> & {
  value: number | null | undefined;
  onChange: (cents: number | null) => void;
  /** a credit or a discount line: "-5,00" */
  allowNegative?: boolean;
  /** after the amount: "EUR", "€ / month" */
  currency?: ReactNode;
  /** the language the amount is shown in ("en" in the vendor panel) */
  locale?: string;
  /** whether the text is an amount (or empty) – for a form outside a modal that keeps its Save off */
  onValidity?: (ok: boolean) => void;
  leading?: ReactNode;
}>(function MoneyInput({ value, onChange, allowNegative, currency, locale = 'en', onValidity, onBlur, className, ...rest }, ref) {
  const [text, setText] = useState<string | null>(null);
  const parse = (s: string): number | null => {
    const v = s.trim();
    const neg = allowNegative && v.startsWith('-');
    const body = neg ? v.slice(1) : v;
    if (!/^[0-9][0-9.,\s']*$/.test(body)) return null;
    const c = parseAmount(body);
    return c == null ? null : neg ? -c : c;
  };
  const shown = text ?? (value == null || !Number.isFinite(value) ? '' : fmtAmount(value, locale));
  const invalid = text != null && text.trim() !== '' && parse(text) == null;
  return (
    <Input ref={ref} inputMode="decimal" autoComplete="off" {...rest} value={shown} aria-invalid={invalid || rest['aria-invalid']}
      className={cn('tabular', className)}
      trailing={currency != null ? <span className="pr-2 text-sm text-text-2">{currency}</span> : undefined}
      onChange={(e) => {
        setText(e.target.value);
        const c = parse(e.target.value);
        onValidity?.(c != null || e.target.value.trim() === '');
        if (c !== value) onChange(c);
      }}
      onBlur={(e) => { if (text != null && parse(text) != null) setText(null); onBlur?.(e); }} />
  );
});

/** A local day as a date field wants it: "2026-11-22". */
export const toDateInput = (d: Date | string) => {
  const x = typeof d === 'string' ? new Date(d) : d;
  return Number.isNaN(x.getTime()) ? '' : new Date(x.getTime() - x.getTimezoneOffset() * 60000).toISOString().slice(0, 10);
};

/** A day ("2026-11-22", "" for none): the browser's date picker, the same everywhere. */
export const DateInput = forwardRef<HTMLInputElement, Omit<InputHTMLAttributes<HTMLInputElement>, 'type' | 'value' | 'defaultValue' | 'onChange'> & {
  value: string | null | undefined;
  onChange: (day: string) => void;
}>(function DateInput({ value, onChange, className, ...rest }, ref) {
  // max-w-48 unless the caller sizes it (cn does not merge Tailwind classes)
  return <Input ref={ref} type="date" {...rest} value={value ?? ''} onChange={(e) => onChange(e.target.value)}
    className={cn('tabular', !/(^|\s)(max-)?w-/.test(className ?? '') && 'max-w-48', className)} />;
});

/** Multi-line text, e.g. one entry per line lists. */
export const Textarea = forwardRef<HTMLTextAreaElement, TextareaHTMLAttributes<HTMLTextAreaElement>>(function Textarea({ className, rows = 4, ...rest }, ref) {
  return <textarea ref={ref} rows={rows} className={cn(control, 'h-auto py-2 leading-relaxed', className)} {...rest} />;
});

/**
 * Native select with a chevron. variant "prominent": a large, highlighted
 * choice that decides the purchase (plan, connections) – e.g. in the checkout.
 */
export function Select({ className, children, variant = 'default', ...rest }: SelectHTMLAttributes<HTMLSelectElement> & { variant?: 'default' | 'prominent' }) {
  const prominent = variant === 'prominent';
  // Width classes belong on the wrapper, or the chevron sits outside a narrow select.
  const cls = (className ?? '').split(/\s+/).filter(Boolean);
  const isWidth = (c: string) => /^([a-z0-9]+:)*(max-w-|min-w-|w-|flex-|shrink|grow)/.test(c);
  return (
    <div className={cn('relative', cls.filter(isWidth).join(' '))}>
      <select className={cn(control, 'appearance-none pr-9',
        prominent && 'h-13 cursor-pointer rounded-xl border-2 border-primary bg-primary-soft/40 pr-11 text-base font-semibold text-text shadow-sm hover:bg-primary-soft/70',
        cls.filter((c) => !isWidth(c)).join(' '))} {...rest}>{children}</select>
      <ChevronDown className={cn('pointer-events-none absolute top-1/2 -translate-y-1/2', prominent ? 'right-4 size-5 text-primary' : 'right-3 size-4 text-muted')} />
    </div>
  );
}

/** Accessible toggle switch with optional description. */
export function Switch({ checked, onChange, label, description, disabled }: {
  checked: boolean; onChange: (v: boolean) => void; label: ReactNode; description?: ReactNode; disabled?: boolean;
}) {
  const id = useId();
  return (
    <div className="flex items-start justify-between gap-4">
      <label htmlFor={id} className="min-w-0 cursor-pointer">
        <span className="block text-sm font-medium text-text">{label}</span>
        {description && <span className="mt-0.5 block text-xs text-muted">{description}</span>}
      </label>
      <button
        id={id}
        type="button"
        role="switch"
        aria-checked={checked}
        disabled={disabled}
        onClick={() => onChange(!checked)}
        className={cn(
          'relative mt-0.5 inline-flex h-5 w-9 shrink-0 rounded-full transition-colors disabled:opacity-50',
          checked ? 'bg-primary' : 'bg-border-strong',
        )}
      >
        <span className={cn('absolute top-0.5 left-0.5 size-4 rounded-full bg-white shadow transition-transform', checked && 'translate-x-4')} />
      </button>
    </div>
  );
}

const NARROW = '(max-width: 639px)';

/**
 * Segmented control for 2-5 mutually exclusive options (filters, types).
 * `fit`: a list toolbar's state filter with many options keeps to one row – it takes the room the
 * toolbar leaves, shows the options that fit (the chosen one always) and the rest under "More".
 */
export function Segmented<T extends string>({ value, onChange, options, size = 'md', fit }: {
  value: T;
  onChange: (v: T) => void;
  options: { value: T; label: ReactNode; count?: number }[];
  size?: 'sm' | 'md';
  fit?: boolean;
}) {
  const { t } = useI18n();
  if (useInToolbar()) size = 'md';
  // a phone keeps the old behaviour: the list's filters stand open in its filter sheet (ListFilters), all states in view
  const [narrow, setNarrow] = useState(() => typeof window !== 'undefined' && window.matchMedia(NARROW).matches);
  useEffect(() => {
    if (!fit) return;
    const m = window.matchMedia(NARROW);
    const on = () => setNarrow(m.matches);
    m.addEventListener('change', on);
    return () => m.removeEventListener('change', on);
  }, [fit]);
  fit = fit && !narrow;
  const box = useRef<HTMLDivElement>(null);
  const ruler = useRef<HTMLDivElement>(null);
  const [m, setM] = useState<{ widths: number[]; more: number; avail: number } | null>(null);
  // re-measured when the options or their counts change (a new label's width: the observer on the ruler)
  const sig = options.map((o) => `${o.value}:${o.count ?? ''}`).join('|');
  useLayoutEffect(() => {
    if (!fit) return;
    const el = box.current, r = ruler.current;
    if (!el || !r) return;
    const measure = () => {
      const w = (k: Element) => Math.ceil(k.getBoundingClientRect().width);
      const kids = Array.from(r.children);
      const last = kids.pop();
      const more = last ? w(last) : 0;
      const next = { widths: kids.map(w), more, avail: el.clientWidth - 8 };
      setM((p) => (p && p.more === next.more && p.avail === next.avail && p.widths.join() === next.widths.join() ? p : next));
    };
    measure();
    const ro = new ResizeObserver(measure);
    ro.observe(el);
    ro.observe(r);
    return () => ro.disconnect();
  }, [fit, sig, t]);
  const btn = (on: boolean) => cn(
    'inline-flex items-center gap-1.5 rounded-[5px] font-medium whitespace-nowrap transition-colors',
    // the frame (1 px border, 2 px padding) adds 6 px: a segmented control is as high as a button of its size
    // (md 36 px like every field and button, sm 32 px like a small button)
    size === 'sm' ? 'h-[26px] px-2.5 text-[13px]' : 'h-[30px] px-3 text-sm',
    on ? 'bg-surface text-text shadow-sm' : 'text-muted hover:text-text',
  );
  const body = (o: { label: ReactNode; count?: number }) => <>{o.label}{o.count !== undefined && <span className="tabular text-xs text-muted">{o.count}</span>}</>;
  // as many as fit, in their order; the chosen one always stays in the row
  let shown = options;
  if (fit && m && m.widths.reduce((a, w) => a + w, 0) > m.avail) {
    const ci = options.findIndex((o) => o.value === value);
    let used = m.more + (ci >= 0 ? m.widths[ci] : 0);
    shown = options.filter((_, i) => {
      if (i === ci) return true;
      if (used + m.widths[i] <= m.avail) { used += m.widths[i]; return true; }
      used = Infinity;
      return false;
    });
  }
  const hidden = options.filter((o) => !shown.includes(o));
  const radios = shown.map((o) => (
    <button key={o.value} type="button" role="radio" aria-checked={value === o.value} onClick={() => onChange(o.value)} className={btn(value === o.value)}>
      {body(o)}
    </button>
  ));
  const frame = 'inline-flex max-w-full rounded-md border border-border-strong bg-surface-2 p-0.5';
  if (!fit) return <div role="radiogroup" className={cn(frame, 'overflow-x-auto')}>{radios}</div>;
  // the rest beside the radio group, in the same frame: a menu button is not one of the radios
  const group = (
    <div className={cn(frame, 'overflow-hidden')}>
      <div role="radiogroup" className="inline-flex">{radios}</div>
      {hidden.length > 0 && (
        <Menu align="start" label={t('ui.more')} items={hidden.map((o) => ({ label: <span className="flex items-center gap-2">{body(o)}</span>, onSelect: () => onChange(o.value) }))}
          trigger={(p) => <button type="button" {...p} aria-haspopup="menu" className={btn(false)}>{t('ui.more')}<ChevronDown className="size-3.5" /></button>} />
      )}
    </div>
  );
  return (
    <div ref={box} className="relative min-w-32 flex-[1_1_0%]">
      {/* an invisible copy of every option and of "More", for measuring */}
      <div aria-hidden className="pointer-events-none invisible fixed top-0 left-0 h-0 w-0 overflow-hidden">
        <div ref={ruler} className="flex w-max">
          {options.map((o) => <span key={o.value} className={btn(false)}>{body(o)}</span>)}
          <span className={btn(false)}>{t('ui.more')}<ChevronDown className="size-3.5" /></span>
        </div>
      </div>
      {group}
    </div>
  );
}
