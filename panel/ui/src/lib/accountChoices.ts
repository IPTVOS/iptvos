// Reseller accounts as the choices of a select, in tree order.

import { isResellerRole, type Admin } from './types';

/** Accounts in tree order (each below its parent, siblings by name), with their depth. */
export function treeOrder(list: Admin[]): [Admin, number][] {
  const ids = new Set(list.map((a) => a.id));
  const kids = new Map<number, Admin[]>();
  const roots: Admin[] = [];
  for (const a of list) {
    if (a.parent_id && ids.has(a.parent_id)) kids.set(a.parent_id, [...(kids.get(a.parent_id) ?? []), a]);
    else roots.push(a);
  }
  const out: [Admin, number][] = [];
  const walk = (a: Admin, d: number) => {
    out.push([a, d]);
    for (const c of (kids.get(a.id) ?? []).sort((x, y) => x.username.localeCompare(y.username))) walk(c, d + 1);
  };
  for (const a of roots.sort((x, y) => x.username.localeCompare(y.username))) walk(a, 0);
  return out;
}

/** An account as a choice in a list in tree order. */
export const treeLabel = (a: Admin, depth: number) =>
  `${'\u00a0\u00a0'.repeat(depth)}${depth ? '└ ' : ''}${a.username}${a.company ? ` · ${a.company}` : ''}${a.group_name ? ` (${a.group_name})` : ''}`;

/** The accounts a reseller account can be put under, in tree order: not itself and none below it. */
export function moveTargets(everyone: Admin[], id: number): [Admin, number][] {
  const order = treeOrder(everyone.filter((a) => isResellerRole(a.role)));
  const at = order.findIndex(([a]) => a.id === id);
  if (at < 0) return order;
  let end = at + 1;
  while (end < order.length && order[end][1] > order[at][1]) end++;
  return [...order.slice(0, at), ...order.slice(end)];
}
