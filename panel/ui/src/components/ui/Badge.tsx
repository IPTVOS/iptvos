import type { ReactNode } from 'react';
import { useI18n } from '../../lib/i18n';
import { cn } from './cn';

export type Tone = 'neutral' | 'success' | 'warning' | 'danger' | 'info';

const tones: Record<Tone, string> = {
  neutral: 'bg-surface-3 text-text-2',
  success: 'bg-success-soft text-success',
  warning: 'bg-warning-soft text-warning',
  danger: 'bg-danger-soft text-danger',
  info: 'bg-primary-soft text-primary-hover', // --primary on its soft tint is 4.44:1 in the light theme; the hover shade passes AA
};

const dots: Record<Tone, string> = {
  neutral: 'bg-muted',
  success: 'bg-success',
  warning: 'bg-warning',
  danger: 'bg-danger',
  info: 'bg-primary',
};

/** Status pill. `dot` adds a leading indicator; `pulse` animates it (live). */
export function Badge({ tone = 'neutral', dot, pulse, children, className }: {
  tone?: Tone; dot?: boolean; pulse?: boolean; children: ReactNode; className?: string;
}) {
  return (
    <span className={cn('inline-flex items-center gap-1.5 rounded-full px-2 py-0.5 text-xs font-medium whitespace-nowrap', tones[tone], className)}>
      {dot && (
        <span className="relative flex size-1.5">
          {pulse && <span className={cn('absolute inline-flex size-full rounded-full opacity-60 motion-safe:animate-ping', dots[tone])} />}
          <span className={cn('relative inline-flex size-1.5 rounded-full', dots[tone])} />
        </span>
      )}
      {children}
    </span>
  );
}

/**
 * ALPHA: an early part of the product (the Adult Content module). The same
 * small pill everywhere – menu, page title, buttons.
 */
export function AlphaBadge({ className }: { className?: string }) {
  const { t } = useI18n();
  return (
    <span title={t('ui.badge_alpha_title')} className={cn('inline-flex shrink-0 items-center rounded px-1.5 py-px text-[10px] leading-4 font-semibold tracking-wide uppercase',
      'bg-amber-100 text-amber-800 dark:bg-amber-500/20 dark:text-amber-200', className)}>{t('ui.badge_alpha')}</span>
  );
}

/**
 * BETA: a part of the product that works but is not fully proven yet (1.0.0
 * ships it marked). The same small pill everywhere – menu, page title,
 * buttons, the plans on iptv-os.com.
 */
export function BetaBadge({ className }: { className?: string }) {
  const { t } = useI18n();
  return (
    <span title={t('ui.badge_beta_title')} className={cn('inline-flex shrink-0 items-center rounded px-1.5 py-px text-[10px] leading-4 font-semibold tracking-wide uppercase',
      'bg-violet-100 text-violet-700 dark:bg-violet-500/20 dark:text-violet-200', className)}>{t('ui.badge_beta')}</span>
  );
}
