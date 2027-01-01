import type { User } from './types';

type Translate = (k: string, v?: Record<string, string | number>) => string;

/** The days of a line made with an activation code that nobody has played yet (0: an ordinary line).
 *  Until then exp_date is the last day to use it. */
export const waitingDays = (u: Pick<User, 'start_hours'>) => Math.round((u.start_hours ?? 0) / 24);

/** "30 days from the first use" */
export const fromFirstUse = (days: number, t: Translate) => t(days === 1 ? 'admin.codes_runs_one' : 'admin.codes_runs', { n: days });
