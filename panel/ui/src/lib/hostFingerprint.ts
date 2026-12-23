// The SHA256 fingerprint of a load balancer's SSH host key, as the operator reads it in the
// provider's console (panel/internal/streamlink/install_ssh.go checks the same spelling, and
// it alone decides). It is optional (the owner's decision of 19 Dec 2026): without it the panel
// accepts the key the server shows on first use and saves it. The page only helps with the
// typing: it takes the fingerprint out of a pasted ssh-keygen line and says what is wrong
// before anything is sent.

export type FingerprintProblem = 'empty' | 'md5' | 'several' | 'incomplete' | 'format';

/** "SHA256:" and the 43 characters of the unpadded base64 of a 32-byte digest, nothing else. */
const COMPLETE = /^SHA256:[A-Za-z0-9+/]{42}[AEIMQUYcgkosw048]$/;
const STARTED = /^SHA256:[A-Za-z0-9+/]{0,42}$/;
const MD5 = /^(MD5:)?[0-9a-f]{2}(:[0-9a-f]{2}){15}$/i;

/**
 * What the operator typed or pasted: the fingerprint to send, or what is wrong with it.
 * A whole line of `ssh-keygen -lf` ("256 SHA256:… root@lb (ED25519)") gives its fingerprint;
 * several fingerprints at once give none (the page asks for one line).
 */
export function readFingerprint(input: string): { value: string; problem: FingerprintProblem | null } {
  const words = input.trim().split(/\s+/).filter(Boolean);
  if (!words.length) return { value: '', problem: 'empty' };
  const named = [...new Set(words.filter((w) => w.startsWith('SHA256:')))];
  if (named.length > 1) return { value: '', problem: 'several' };
  const v = named[0] ?? (words.length === 1 ? words[0] : '');
  if (COMPLETE.test(v)) return { value: v, problem: null };
  if (words.some((w) => MD5.test(w))) return { value: '', problem: 'md5' };
  return { value: '', problem: STARTED.test(v) && v !== '' ? 'incomplete' : 'format' };
}

export interface InstallTarget { id: number; ssh_pinned?: boolean }
export interface InstallForm {
  name: string; host: string; port: string; password: string; fingerprint: string;
  /** a new server's role: a load balancer (default) or a proxy server (#191) */
  role?: 'lb' | 'proxy';
}

/** A new server, and one without a saved SSH host key, may be given its fingerprint (optional). */
export function takesFingerprint(server?: InstallTarget): boolean {
  return !server || !server.ssh_pinned;
}

/**
 * The install request of the form, or null while it may not be sent: no password, no address,
 * or a fingerprint field that holds something other than one complete fingerprint. An empty
 * field sends none (the panel accepts the key on first use). A server with a saved key gets no
 * fingerprint in its request: the saved key decides, the page cannot name another.
 */
export function installRequest(server: InstallTarget | undefined, f: InstallForm): { path: string; body: Record<string, unknown> } | null {
  if (!f.password) return null;
  let fingerprint: string | undefined;
  if (takesFingerprint(server)) {
    const fp = readFingerprint(f.fingerprint);
    if (fp.problem && fp.problem !== 'empty') return null;
    fingerprint = fp.value || undefined;
  }
  if (server) {
    return { path: `/api/admin/engine/servers/${server.id}/install`,
      body: { password: f.password, ...(fingerprint ? { host_fingerprint: fingerprint } : {}) } };
  }
  const port = Number(f.port);
  if (!f.host.trim() || !Number.isInteger(port) || port < 1 || port > 65535) return null;
  return { path: '/api/admin/engine/install',
    body: { name: f.name.trim(), host: f.host.trim(), port, password: f.password,
      ...(f.role === 'proxy' ? { role: 'proxy' } : {}), ...(fingerprint ? { host_fingerprint: fingerprint } : {}) } };
}

/**
 * The kinds of host key the panel names when a server showed another key than the fingerprint's,
 * and the file whose fingerprint the operator then reads in the console (/etc/ssh/…).
 */
export const HOST_KEY_FILES: Record<string, string> = {
  ED25519: 'ssh_host_ed25519_key.pub', ECDSA: 'ssh_host_ecdsa_key.pub', RSA: 'ssh_host_rsa_key.pub',
};
