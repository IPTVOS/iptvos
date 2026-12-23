import type { ReactNode } from 'react';
import { Badge } from './Badge';
import { cn } from './cn';

/** A state's tone (docs/design.md › StatusDot): ok, warn (needs a look), crit (down), off (cancelled, idle), info (waiting). */
export type StatusTone = 'ok' | 'warn' | 'crit' | 'off' | 'info';

const dot: Record<StatusTone, string> = { ok: 'bg-success', warn: 'bg-warning', crit: 'bg-danger', off: 'bg-muted', info: 'bg-primary' };
const badgeTone = { ok: 'success', warn: 'warning', crit: 'danger', off: 'neutral', info: 'info' } as const;

/**
 * A state as a dot with its word (docs/design.md › StatusDot). As a badge (default) the word is visible; `bare` draws
 * only the 10 px dot (a table's first column, a card's corner) – its word is then the accessible name and the hover
 * text, and the row says it again where it matters. `pulse`: live (connected), never with reduced motion. `on` is
 * the short form for online / offline.
 */
export function StatusDot({ on, tone, label, pulse, bare, className }: {
  on?: boolean; tone?: StatusTone; label: ReactNode; pulse?: boolean; bare?: boolean; className?: string;
}) {
  const t: StatusTone = tone ?? (on ? 'ok' : 'crit');
  const live = pulse ?? (tone == null && !!on);
  if (!bare) return <Badge tone={badgeTone[t]} dot pulse={live} className={className}>{label}</Badge>;
  const text = typeof label === 'string' ? label : undefined;
  return (
    <span role="img" aria-label={text} title={text} className={cn('relative inline-flex size-2.5 shrink-0', className)}>
      {live && <span className={cn('absolute inline-flex size-full rounded-full opacity-50 motion-safe:animate-ping', dot[t])} />}
      <span className={cn('relative inline-flex size-2.5 rounded-full ring-2 ring-surface', dot[t], t === 'off' && 'opacity-70')} />
    </span>
  );
}
