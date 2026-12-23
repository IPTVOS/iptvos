import { cn } from './ui';

/**
 * The IPTVOS mark: a rounded square with the "I" and a play sign – one
 * drawing for the panel, the customer area, the sales site and the favicon
 * (public/favicon.svg is the same shape).
 */
export function LogoMark({ className, tone = 'navy' }: { className?: string; tone?: 'navy' | 'primary' | 'white' }) {
  const bg = tone === 'white' ? '#ffffff' : tone === 'primary' ? 'var(--primary)' : '#0b1220';
  const fg = tone === 'white' ? '#0b1220' : '#ffffff';
  return (
    <svg viewBox="0 0 32 32" aria-hidden className={cn('shrink-0', className)}>
      <rect width="32" height="32" rx="8" fill={bg} />
      <rect x="8" y="9" width="3.6" height="14" rx="1.2" fill={fg} />
      <path d="M14.4 10.3c0-1 1.1-1.6 1.9-1.1l8.3 5.7c.8.5.8 1.7 0 2.2l-8.3 5.7c-.8.5-1.9-.1-1.9-1.1z" fill={fg} />
    </svg>
  );
}

/** The word, in the logo's own face. */
export function LogoWord({ className }: { className?: string }) {
  return <span className={cn('logo-word text-text', className)}>IPTVOS</span>;
}
