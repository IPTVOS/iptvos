// The move of Main to another server (#147, Maintenance › Move Main): the commands the page shows
// and where the move stands, without React (scripts/move.test.mjs). The installer line is the same as
// the host command's (internal/ctl/move.go InstallCommand).

export const INSTALL_URL = 'https://raw.githubusercontent.com/IPTVOS/iptvos/main/panel/deploy/install-panel.sh';

export interface MoveRecord {
  id: string;
  state: 'prepared' | 'moved' | 'arrived';
  created_at: string;
  expires_at: string;
  new_address: string;
  source_url: string;
  backup?: string;
  failures: number;
  voided: boolean;
  moved_at?: string;
  new_url?: string;
  new_panel?: string;
  told: number;
  by_hand: boolean;
  arrived_at?: string;
}

export interface MoveServer { id: number; name: string; connected: boolean; last_report_at: string | null; reached: boolean; protocol: number }

export interface MoveAnswer {
  move: MoveRecord | null;
  source: boolean;
  engine: boolean;
  panel_url: string;
  link_url?: string;
  release_token: boolean;
  has_passphrase?: boolean;
  backup_running?: boolean;
  backup_dir?: string;
  backup_file?: { name: string; size: number; created_at: string } | null;
  backup_error?: string;
  /** the backup is there, without this many files the panel cannot read */
  backup_missing?: number;
  backup_missing_first?: string;
  servers?: MoveServer[];
  /** the address set for Main in Settings › Domains ("": taken from the panel's address) */
  dns_main_ip?: string;
  /** the DNS records the panel manages at Cloudflare */
  dns_records?: MoveRecordDNS[];
}

export interface MoveRecordDNS { host: string; target: string; error?: string }

/** The new server's one line: the installer with its address, the backup and, while the repository is private, the token's file. */
export function installCommand(addr: string, backup: string, releaseToken: boolean): string {
  return `curl -fsSL ${INSTALL_URL} | sudo bash -s -- --ip ${addr} --restore /root/${backup}${releaseToken ? ' --release-token-file /root/release-token' : ''}`;
}

/** How the backup (and the token's file) get to the new server, run on this one. */
export function copyCommand(dir: string, backup: string, addr: string, releaseToken: boolean): string {
  const host = addr.includes(':') ? `[${addr}]` : addr;
  return `scp ${dir.replace(/\/$/, '')}/${backup}${releaseToken ? ' /etc/iptvos/release-token' : ''} root@${host}:/root/`;
}

/** What this panel's part is. */
export type MoveView =
  | 'start'     // no move: the wizard from the first step
  | 'prepared'  // this panel prepared a move: the backup, the command, waiting for the claim
  | 'claim'     // this panel was restored from a move's backup: take over with the code
  | 'moved'     // this panel moved away
  | 'arrived';  // this panel is the new Main

export function moveView(a: Pick<MoveAnswer, 'move' | 'source'>): MoveView {
  const m = a.move;
  if (!m) return 'start';
  if (m.state === 'moved') return 'moved';
  if (m.state === 'arrived') return 'arrived';
  return a.source ? 'prepared' : 'claim';
}

/** The step the wizard is on (1–6) on the old Main. */
export function moveStep(a: MoveAnswer): number {
  switch (moveView(a)) {
    case 'start': return 1;
    case 'prepared': return a.backup_file ? 3 : 2;
    case 'claim': return 4;
    case 'arrived': return 5;
    case 'moved': return 6;
  }
}

/** The address a person types for the new server: an IP or a DNS name, no scheme, no port, not this machine. */
export function validAddress(raw: string): boolean {
  const a = raw.trim().replace(/^\[|\]$/g, '');
  if (/^\d{1,3}(\.\d{1,3}){3}$/.test(a)) {
    const o = a.split('.').map(Number);
    return o.every((n) => n <= 255) && o[0] !== 127 && o[0] !== 0;
  }
  if (a.includes(':')) return /^[0-9a-f:]+$/i.test(a) && a !== '::' && a !== '::1' && (a.match(/::/g) ?? []).length <= 1;
  return a.length <= 253 && /^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)*\.[a-z]{2,}$/i.test(a);
}

/** The load balancers on the new Main: how many reached it. */
export function reachedCount(servers: MoveServer[] | undefined): { reached: number; total: number } {
  const l = servers ?? [];
  return { reached: l.filter((s) => s.reached).length, total: l.length };
}

/** Where a moved panel's banner leads: the new panel's address with this page's path (the same access path came with the backup); null when it is this origin (the DNS still points here). */
export function movedTarget(url: string, here: { origin: string; pathname: string; search: string }): string | null {
  let u: URL;
  try { u = new URL(url); } catch { return null; }
  if (u.protocol !== 'https:' && u.protocol !== 'http:') return null;
  if (u.origin === here.origin) return null;
  return u.origin + here.pathname + here.search;
}
