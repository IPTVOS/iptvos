// Passkeys in the browser (WebAuthn) for the vendor app and the panel: the
// server's options (go-webauthn's JSON, binary fields as base64url) become the
// browser's, and the browser's answer becomes JSON for the server again.

const b64u = {
  decode(s: string): ArrayBuffer {
    const b = atob(s.replace(/-/g, '+').replace(/_/g, '/') + '==='.slice((s.length + 3) % 4));
    const out = new Uint8Array(b.length);
    for (let i = 0; i < b.length; i++) out[i] = b.charCodeAt(i);
    return out.buffer;
  },
  encode(buf: ArrayBuffer | null): string | null {
    if (!buf) return null;
    let s = '';
    for (const c of new Uint8Array(buf)) s += String.fromCharCode(c);
    return btoa(s).replace(/\+/g, '-').replace(/\//g, '_').replace(/=+$/, '');
  },
};

/** The browser can use passkeys. */
export const passkeysSupported = () => typeof window !== 'undefined' && !!window.PublicKeyCredential && !!navigator.credentials;

type Json = Record<string, any>; // eslint-disable-line @typescript-eslint/no-explicit-any

/** A new passkey: options from …/register/begin, the result for …/register/finish. */
export async function createPasskey(options: Json): Promise<Json> {
  const pk = { ...options.publicKey };
  pk.challenge = b64u.decode(pk.challenge);
  pk.user = { ...pk.user, id: b64u.decode(pk.user.id) };
  pk.excludeCredentials = (pk.excludeCredentials ?? []).map((c: Json) => ({ ...c, id: b64u.decode(c.id) }));
  const cred = (await navigator.credentials.create({ publicKey: pk })) as PublicKeyCredential | null;
  if (!cred) throw new Error('cancelled');
  const r = cred.response as AuthenticatorAttestationResponse;
  return {
    id: cred.id, rawId: b64u.encode(cred.rawId), type: cred.type, authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
    clientExtensionResults: cred.getClientExtensionResults(),
    response: { clientDataJSON: b64u.encode(r.clientDataJSON), attestationObject: b64u.encode(r.attestationObject), transports: r.getTransports?.() ?? [] },
  };
}

/** A sign-in with a passkey: options from …/login/begin, the result for …/login/finish. */
export async function getPasskey(options: Json): Promise<Json> {
  const pk = { ...options.publicKey };
  pk.challenge = b64u.decode(pk.challenge);
  if (pk.allowCredentials) pk.allowCredentials = pk.allowCredentials.map((c: Json) => ({ ...c, id: b64u.decode(c.id) }));
  const cred = (await navigator.credentials.get({ publicKey: pk, mediation: options.mediation })) as PublicKeyCredential | null;
  if (!cred) throw new Error('cancelled');
  const r = cred.response as AuthenticatorAssertionResponse;
  return {
    id: cred.id, rawId: b64u.encode(cred.rawId), type: cred.type, authenticatorAttachment: cred.authenticatorAttachment ?? undefined,
    clientExtensionResults: cred.getClientExtensionResults(),
    response: { clientDataJSON: b64u.encode(r.clientDataJSON), authenticatorData: b64u.encode(r.authenticatorData), signature: b64u.encode(r.signature), userHandle: b64u.encode(r.userHandle) },
  };
}

/** The browser's own refusal (cancelled, timed out, not allowed) – no error to show. */
export const passkeyCancelled = (e: unknown) => e instanceof DOMException && (e.name === 'NotAllowedError' || e.name === 'AbortError') || (e instanceof Error && e.message === 'cancelled');

/** A device name to suggest for a new passkey. */
export function deviceName(): string {
  const ua = navigator.userAgent;
  if (/iPhone/.test(ua)) return 'iPhone';
  if (/iPad/.test(ua)) return 'iPad';
  if (/Android/.test(ua)) return 'Android';
  if (/Macintosh/.test(ua)) return 'Mac';
  if (/Windows/.test(ua)) return 'Windows';
  if (/Linux/.test(ua)) return 'Linux';
  return 'Passkey';
}
