// What Maintenance › Updates shows of the last update job (#184), without React (scripts/updates.test.mjs).
//
// A running update is the terminal. A finished one keeps the terminal and its celebration for a short time
// after it ended, then the page goes back to its normal state with the update as one line ("Show log"). A
// failed one stays until the owner dismisses it. A job the host never picked up (queued for more than ten
// minutes, the host's own limit in internal/hostops) is not running.

export interface ViewJob { id: string; status: 'queued' | 'running' | 'done' | 'failed'; created: string; ended?: string }

/** How long a finished update stays on screen after it ended. */
export const SHOW_FINISHED_MS = 2 * 60_000;
/** A queued job the host did not start within this is stale (internal/hostops Active). */
export const STALE_QUEUED_MS = 10 * 60_000;

export type UpdateView =
  | { kind: 'none' }
  /** queued or running: the terminal, live */
  | { kind: 'running' }
  /** just finished: the terminal with the celebration until `until` (ms) */
  | { kind: 'finished'; until: number }
  /** failed and not dismissed: the terminal stays */
  | { kind: 'failed' }
  /** the normal state: the last update as one line */
  | { kind: 'line'; outcome: 'done' | 'failed' | 'stale' };

const ms = (iso?: string) => { const n = iso ? Date.parse(iso) : NaN; return Number.isFinite(n) ? n : NaN; };

/** Whether the job still runs or waits for the host (a stale queued job does not). */
export function jobRunning(job: ViewJob | null | undefined, now: number): boolean {
  if (!job) return false;
  if (job.status === 'running') return true;
  return job.status === 'queued' && !(now - ms(job.created) > STALE_QUEUED_MS);
}

/** What the page shows of the job; `dismissed` is the id of the failed job the owner put away. */
export function updateView(job: ViewJob | null | undefined, now: number, dismissed: string | null): UpdateView {
  if (!job) return { kind: 'none' };
  if (jobRunning(job, now)) return { kind: 'running' };
  if (job.status === 'queued') return { kind: 'line', outcome: 'stale' };
  if (job.status === 'failed') return dismissed === job.id ? { kind: 'line', outcome: 'failed' } : { kind: 'failed' };
  // done: from when it ended (an older panel does not say: from when it began)
  const end = ms(job.ended) || ms(job.created);
  const until = end + SHOW_FINISHED_MS;
  return Number.isFinite(until) && now < until ? { kind: 'finished', until } : { kind: 'line', outcome: 'done' };
}

/** The browser remembers which failed update was dismissed (a convenience: without it the failure shows again). */
export const DISMISS_KEY = 'iptvos.updates.dismissed';
