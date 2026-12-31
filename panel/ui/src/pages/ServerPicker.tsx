import { useEffect, useRef } from 'react';
import { Server } from 'lucide-react';
import { useI18n } from '../lib/i18n';
import { Checkbox, cn } from '../components/ui';
import { useEngineServers, type EngineServer } from './ChannelEngineServers';

// A new live channel names its stream servers (#188, the owner's correction
// of 19 Dec 2026): no channel is saved without one, there is no default.
// The picker shows the servers (Main and the load balancers); on a
// one-server install it ticks Main – a choice on the form, saved as such.

/** The servers a new channel may name (not cancelled); null: no stream engine. */
export function usePickableServers(): EngineServer[] | null {
  return useEngineServers();
}

/** Main ticked when it is the only server (a one-server install), once. */
export function useServerPreselect(value: number[], onChange: (ids: number[]) => void, on = true) {
  const servers = usePickableServers();
  const done = useRef(false);
  useEffect(() => {
    if (!on || done.current || !servers || value.length > 0) return;
    const active = servers.filter((s) => s.status === 'active');
    if (active.length === 1) { done.current = true; onChange([active[0].id]); }
  }, [servers, value.length, onChange, on]);
}

/** The names of the stream servers a title plays through; none of its own: Main. */
export function useTitleServerNames() {
  const servers = useEngineServers();
  const { t } = useI18n();
  const main = servers?.find((s) => s.role === 'main')?.name ?? t('admin.srv_role_main');
  return (ids: number[] | undefined) => {
    const own = (ids ?? []).filter((id) => id > 0);
    return own.length === 0 ? [main] : own.map((id) => servers?.find((s) => s.id === id)?.name ?? `#${id}`);
  };
}

/** Tick boxes of the stream servers, in the order ticked (the first holds a channel's source).
 *  titles: 'only' – for movies and episodes, where none ticked means Main; 'also' – channels and titles together. */
export function ServerPicker({ value, onChange, error, disabled, titles }: { value: number[]; onChange: (ids: number[]) => void; error?: boolean; disabled?: boolean; titles?: 'only' | 'also' }) {
  const { t } = useI18n();
  const servers = usePickableServers();
  useServerPreselect(value, onChange, titles !== 'only');
  if (servers === null) return null; // no stream engine: nothing to name
  if (servers.length === 0) return <p className="text-xs text-muted">{t('admin.sp_none')}</p>;
  return (
    <div className="space-y-2">
      <div className={cn('grid gap-2 rounded-md border p-3 sm:grid-cols-2', error ? 'border-danger' : 'border-border')} role="group" aria-label={t('admin.sp_label')}>
        {servers.map((s) => (
          <Checkbox key={s.id} checked={value.includes(s.id)} disabled={disabled}
            label={<span className="inline-flex items-center gap-1.5"><Server className="size-3.5 text-muted" aria-hidden />{s.name}
              {s.role === 'main' && <span className="text-xs text-muted">({t('admin.srv_role_main')})</span>}</span>}
            onChange={(on) => onChange(on ? [...value, s.id] : value.filter((x) => x !== s.id))} />
        ))}
      </div>
      {titles !== 'only' && <p className={cn('text-xs', error ? 'text-danger' : 'text-muted')}>{t(error ? 'admin.sp_required' : 'admin.sp_hint')}</p>}
      {titles && <p className="text-xs text-muted">{t('admin.sp_titles_hint')}</p>}
    </div>
  );
}
