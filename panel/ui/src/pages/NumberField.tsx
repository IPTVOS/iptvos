import { useState, type ReactNode } from 'react';
import { CreditInput, Field, Input } from '../components/ui';
import { useI18n } from '../lib/i18n';

/** A number setting with a range (Settings pages). */
export function NumberField({ label, hint, value, onChange, min, max, suffix, disabled, decimals }: {
  label: ReactNode; hint?: ReactNode; value: number; onChange: (v: number) => void; min: number; max: number; suffix?: string; disabled?: boolean;
  /** credits: 1 decimal place, read as the panel reads credits (a second one is refused, not rounded) */
  decimals?: 1;
}) {
  const { t } = useI18n();
  // The raw text while typing (so a field with min ≥ 1 can be cleared); clamped on blur.
  const [raw, setRaw] = useState<string | null>(null);
  const [badCredits, setBadCredits] = useState(false);
  const clamp = (s: string) => Math.min(max, Math.max(min, Number(s.replace(',', '.')) || 0));
  return (
    <Field label={label} hint={hint} error={badCredits ? t('admin.credits_format') : null}>
      {(id) => (
        <div className="flex items-center gap-2">
          {decimals ? (
            <CreditInput id={id} min={min} max={max} value={value} disabled={disabled} className="w-28!" onChange={onChange} onValidity={(ok) => setBadCredits(!ok)} />
          ) : (
            <Input id={id} type="number" min={min} max={max} value={raw ?? value} disabled={disabled} className="tabular w-28!"
              onChange={(e) => { setRaw(e.target.value); if (e.target.value !== '') onChange(clamp(e.target.value)); }}
              onBlur={() => { if (raw !== null) onChange(clamp(raw)); setRaw(null); }} />
          )}
          {suffix && <span className="text-[13px] text-muted">{suffix}</span>}
        </div>
      )}
    </Field>
  );
}
