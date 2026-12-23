// The Stable entry of the release channel select (Maintenance › Updates, Settings › General; #195), without
// React (scripts/updates.test.mjs).
//
// The panel knows whether the stable channel is published once a check could tell: 'published', 'none', or
// nothing yet (not checked, or the last check could not tell). Only 'none' is "no stable release yet"; an unknown
// state keeps Stable selectable – the panel checks the channel when the owner switches and refuses it then if
// none is published (error.update_no_stable) or if it cannot tell (error.update_stable_unknown).

export type StableState = 'published' | 'none' | '' | undefined;

export interface StableOption {
  disabled: boolean;
  /** the option's label: admin.updp_stable, admin.updp_stable_none or admin.updp_stable_unknown */
  label: 'admin.updp_stable' | 'admin.updp_stable_none' | 'admin.updp_stable_unknown';
}

/** The Stable option for a panel on `value` (a panel already on Stable always shows it plainly). */
export function stableOption(value: string, stable: StableState): StableOption {
  if (value === 'stable' || stable === 'published') return { disabled: false, label: 'admin.updp_stable' };
  if (stable === 'none') return { disabled: true, label: 'admin.updp_stable_none' };
  return { disabled: false, label: 'admin.updp_stable_unknown' };
}

/** Whether the "no stable release yet" hint belongs under the select. */
export const noStableYet = (value: string, stable: StableState) => stableOption(value, stable).disabled;
