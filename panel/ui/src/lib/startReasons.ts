// How a channel's start went, in words (the channel editor, the channel list,
// the bulk start); pure helpers, tested in scripts/starts.test.mjs.
import type { HealthData, StartAttempt } from './types';

type T = (key: string, vars?: Record<string, string | number>) => string;

/** Where a start ran: a 2.0 stream server by the name it came with, the main server, a load balancer by name, or a server the panel does not know. */
export function startServer(id: number, t: T, names?: Map<number, string>, name?: string): string {
  if (name) return name;
  if (id === 0) return t('admin.sr_main');
  if (id < 0) return t('admin.sr_unknown_server');
  return names?.get(id) ?? `#${id}`;
}

/** Why a start failed, in words (the server's own words in brackets; `brief`: without them). */
export function startReason(a: StartAttempt, t: T, brief = false): string {
  const key = `admin.sr_${a.ok ? 'ok' : a.reason || 'unknown'}`;
  const why = t(key);
  const text = why === key ? a.reason ?? '' : why;
  return a.detail && !brief ? `${text} (${a.detail})` : text;
}

/** "lb1: The provider has no free connection (…)". */
export function startText(a: StartAttempt, t: T, names?: Map<number, string>, brief = false): string {
  return `${startServer(a.server, t, names, a.server_name)}: ${startReason(a, t, brief)}`;
}

/** The failed starts of a channel since it last worked, newest first. */
export function failedStarts(d: HealthData | undefined, id: number): StartAttempt[] {
  const list = d?.starts.get(id) ?? [];
  const okAt = d?.records.get(id)?.ok_at;
  if (!okAt) return list;
  const since = new Date(okAt).getTime();
  return list.filter((a) => new Date(a.at).getTime() > since);
}
