import { useMemo, useRef, useState, type ReactNode } from 'react';
import { encode } from 'uqr';
import { AlertTriangle, CircleCheck, Eye, EyeOff, Info } from 'lucide-react';
import { cn } from './cn';
import { Button } from './Button';
import { Input } from './Form';

/** QR code rendered as crisp SVG (always dark-on-white so every scanner reads it). */
export function QRCode({ value, size = 176, label }: { value: string; size?: number; label: string }) {
  const { data, size: n } = useMemo(() => encode(value, { ecc: 'M', border: 2 }), [value]);
  const path = useMemo(() => {
    let d = '';
    data.forEach((row, y) => row.forEach((on, x) => { if (on) d += `M${x},${y}h1v1h-1z`; }));
    return d;
  }, [data]);
  return (
    <svg role="img" aria-label={label} viewBox={`0 0 ${n} ${n}`} width={size} height={size} shapeRendering="crispEdges" className="rounded-md border border-border bg-white">
      <path d={path} fill="#111" />
    </svg>
  );
}

/** Rough password strength 0-4 (length + character variety). */
export function passwordScore(pw: string): number {
  if (!pw) return 0;
  let s = pw.length >= 10 ? 1 : 0;
  if (pw.length >= 14) s++;
  const kinds = [/[a-z]/, /[A-Z]/, /\d/, /[^A-Za-z0-9]/].filter((r) => r.test(pw)).length;
  if (kinds >= 3) s++;
  if (kinds === 4 && pw.length >= 12) s++;
  return Math.min(4, s);
}

/** Password field with show/hide toggle and optional strength meter. */
export function PasswordInput({ id, value, onChange, autoComplete = 'current-password', strength, strengthLabels, invalid, autoFocus, showLabel, hideLabel, placeholder, disabled }: {
  id?: string;
  value: string;
  placeholder?: string; // e.g. dots for a stored secret that is never shown
  disabled?: boolean;
  onChange: (v: string) => void;
  autoComplete?: string;
  strength?: boolean;
  strengthLabels?: string[];
  invalid?: boolean;
  autoFocus?: boolean;
  showLabel: string;
  hideLabel: string;
}) {
  const [show, setShow] = useState(false);
  const score = passwordScore(value);
  const tones = ['bg-danger', 'bg-danger', 'bg-warning', 'bg-success', 'bg-success'];
  return (
    <div className="space-y-1.5">
      <Input
        id={id}
        type={show ? 'text' : 'password'}
        value={value}
        onChange={(e) => onChange(e.target.value)}
        autoComplete={autoComplete}
        aria-invalid={invalid}
        autoFocus={autoFocus}
        placeholder={placeholder}
        disabled={disabled}
        trailing={<Button variant="ghost" size="icon-sm" disabled={disabled} onClick={() => setShow((s) => !s)} icon={show ? <EyeOff /> : <Eye />} aria-label={show ? hideLabel : showLabel} />}
      />
      {strength && value && (
        <div className="flex items-center gap-2">
          <div className="flex flex-1 gap-1">
            {[0, 1, 2, 3].map((i) => <div key={i} className={cn('h-1 flex-1 rounded-full', i < score ? tones[score] : 'bg-surface-3')} />)}
          </div>
          {strengthLabels && <span className="text-xs text-muted">{strengthLabels[score]}</span>}
        </div>
      )}
    </div>
  );
}

/** Single field for a 6-digit TOTP code (or a recovery code when `allowText`). */
export function CodeInput({ value, onChange, allowText, autoFocus, invalid, label }: {
  value: string; onChange: (v: string) => void; allowText?: boolean; autoFocus?: boolean; invalid?: boolean; label: string;
}) {
  const ref = useRef<HTMLInputElement>(null);
  return (
    <input
      ref={ref}
      aria-label={label}
      value={value}
      autoFocus={autoFocus}
      aria-invalid={invalid}
      inputMode={allowText ? 'text' : 'numeric'}
      autoComplete="one-time-code"
      maxLength={allowText ? 12 : 6}
      placeholder={allowText ? 'xxxxx-xxxxx' : '000000'}
      onChange={(e) => onChange(allowText ? e.target.value : e.target.value.replace(/\D/g, ''))}
      className={cn(
        'h-12 w-full rounded-md border border-border-strong bg-surface text-center font-mono text-2xl tracking-[0.4em] text-text',
        'placeholder:text-border-strong focus:border-primary focus:ring-3 focus:ring-[var(--ring)] focus:outline-none aria-[invalid=true]:border-danger',
        allowText && 'text-lg tracking-[0.15em]',
      )}
    />
  );
}

/** Inline message box. */
export function Alert({ tone = 'info', title, children, className, action }: {
  tone?: 'info' | 'success' | 'warning' | 'danger'; title?: ReactNode; children?: ReactNode; className?: string;
  action?: ReactNode; // e.g. a button on the right
}) {
  const styles = {
    info: ['border-primary/25 bg-primary-soft text-text', <Info key="i" className="text-primary" />],
    success: ['border-success/25 bg-success-soft text-text', <CircleCheck key="s" className="text-success" />],
    warning: ['border-warning/30 bg-warning-soft text-text', <AlertTriangle key="w" className="text-warning" />],
    danger: ['border-danger/25 bg-danger-soft text-text', <AlertTriangle key="d" className="text-danger" />],
  } as const;
  const [cls, icon] = styles[tone];
  return (
    <div role={tone === 'danger' ? 'alert' : 'status'} className={cn('flex flex-wrap gap-3 rounded-md border px-3.5 py-3 text-sm [&>svg]:mt-0.5 [&>svg]:size-4 [&>svg]:shrink-0', cls, className)}>
      {icon}
      <div className="min-w-0 flex-1">
        {title && <p className="font-medium">{title}</p>}
        {children && <div className={cn('text-text-2', title && 'mt-0.5')}>{children}</div>}
      </div>
      {/* on a phone the action goes below the text (beside it, the text was a narrow column), lined up with it */}
      {action && <div className="shrink-0 self-center max-sm:basis-full max-sm:pl-7">{action}</div>}
    </div>
  );
}

/** Initials avatar with a stable color per name. */
export function Avatar({ name, size = 28 }: { name: string; size?: number }) {
  const hue = [...name].reduce((h, c) => (h * 31 + c.charCodeAt(0)) % 360, 7);
  return (
    <span
      aria-hidden
      className="inline-flex shrink-0 items-center justify-center rounded-full font-semibold text-white uppercase"
      style={{ width: size, height: size, fontSize: size * 0.4, background: `oklch(0.55 0.13 ${hue})` }}
    >
      {name.slice(0, 2)}
    </span>
  );
}
