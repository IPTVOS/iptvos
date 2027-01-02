import { withoutBase } from './panel';

// Areas of the panel for staff accounts with custom rights (role "staff").
// Mirrors internal/adminauth/permissions.go: the server enforces, the UI only
// hides what cannot be used.

export type Permission = 'none' | 'read' | 'write';
export const AREAS = ['lines', 'channels', 'vod', 'support', 'connections', 'servers', 'accounts', 'billing', 'storefronts', 'settings', 'audit'] as const;
export type Area = (typeof AREAS)[number];

const routeArea: Record<string, Area | 'monitor' | 'self'> = {
  '': 'monitor', statistics: 'monitor', 'whats-new': 'monitor',
  lines: 'lines', packages: 'lines', customers: 'lines', restream: 'lines', newsletter: 'lines', cards: 'lines',
  channels: 'channels', 'vod-streams': 'channels', import: 'channels', providers: 'channels', epg: 'channels', categories: 'channels', bouquets: 'channels', order: 'channels',
  adult: 'vod', vod: 'vod', movies: 'vod', series: 'vod', libraries: 'vod', playout: 'vod',
  requests: 'support', reports: 'support', tickets: 'support',
  connections: 'connections',
  refusals: 'settings', // what the security rules refused (its API is the security prefix)
  servers: 'servers', system: 'servers', incidents: 'servers', reach: 'servers',
  recordings: 'servers', // planned recordings: the stream servers' API, like keeping a part of a recording
  accounts: 'accounts', team: 'accounts', resellers: 'accounts', 'reseller-reports': 'accounts',
  billing: 'billing', orders: 'billing', 'shop-settings': 'billing', 'shop-stats': 'billing', storefronts: 'storefronts',
  settings: 'settings', maintenance: 'settings', tools: 'settings', migrate: 'settings',
  audit: 'audit',
  account: 'self', 'api-docs': 'self', whmcs: 'self', // the account's own API keys
  'mass-edit': 'monitor', // the tabs check their own areas
  events: 'channels', // and the servers' right (routeAlso); its tab Alert thresholds checks the settings' right
  logs: 'servers', 'support-bundle': 'settings', // the bundle is the owner's
};

// Pages that hold a tab of another area: shown to who may read either (Incidents › Restream suspects is
// the lines' area; the tab itself checks it).
const routeAlso: Record<string, Area[]> = { incidents: ['lines'], events: ['servers'] };

/** Whether rights allow opening a route (its own area, or an area one of its tabs belongs to). */
export function seesRoute(perms: Record<string, string> | undefined, path: string): boolean {
  const seg = withoutBase(path).replace(/^\//, '').split('/')[0] ?? '';
  return allows(perms, areaOfRoute(path), 'read') || (routeAlso[seg] ?? []).some((a) => allows(perms, a, 'read'));
}

/** Area of an admin UI route like "/lines" or "/channels/12". */
export function areaOfRoute(path: string): Area | 'monitor' | 'self' | undefined {
  const seg = withoutBase(path).replace(/^\//, '').split('/')[0] ?? '';
  return routeArea[seg];
}

// Areas another right also opens, as on the server: the shops by their own right or the payments'.
const alsoGrantedBy: Partial<Record<Area, Area[]>> = { storefronts: ['billing'] };

/** Whether rights allow reading / writing an area ("monitor" and "self" are always readable). */
export function allows(perms: Record<string, string> | undefined, area: ReturnType<typeof areaOfRoute>, level: 'read' | 'write'): boolean {
  if (area === 'self') return true;
  if (area === 'monitor') return level === 'read';
  if (!area) return false;
  return [area, ...(alsoGrantedBy[area] ?? [])].some((a) => {
    const p = perms?.[a];
    return p === 'write' || (p === 'read' && level === 'read');
  });
}
