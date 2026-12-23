// An ed25519 SSH key made in the browser: the private part is saved as a file
// on the admin's computer and never sent anywhere; the panel gets the public
// line only. OpenSSH's own format (openssh-key-v1, unencrypted) so ssh,
// PuTTY 0.75+ and every client read it as it is.

function u32(n: number): Uint8Array {
  return new Uint8Array([(n >>> 24) & 255, (n >>> 16) & 255, (n >>> 8) & 255, n & 255]);
}
function str(b: Uint8Array | string): Uint8Array {
  const bytes = typeof b === 'string' ? new TextEncoder().encode(b) : b;
  return cat(u32(bytes.length), bytes);
}
function cat(...parts: Uint8Array[]): Uint8Array {
  const out = new Uint8Array(parts.reduce((a, p) => a + p.length, 0));
  let o = 0;
  for (const p of parts) { out.set(p, o); o += p.length; }
  return out;
}
function b64(b: Uint8Array): string {
  let s = '';
  for (const c of b) s += String.fromCharCode(c);
  return btoa(s);
}

/** Whether this browser can make the key (WebCrypto Ed25519). */
export async function canMakeKey(): Promise<boolean> {
  try {
    await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify']);
    return true;
  } catch { return false; }
}

/** A new key: the private key file's text and the public authorized_keys line. */
export async function makeKey(comment: string): Promise<{ privateKey: string; publicKey: string }> {
  const kp = (await crypto.subtle.generateKey({ name: 'Ed25519' }, true, ['sign', 'verify'])) as CryptoKeyPair;
  const pub = new Uint8Array(await crypto.subtle.exportKey('raw', kp.publicKey));
  const pkcs8 = new Uint8Array(await crypto.subtle.exportKey('pkcs8', kp.privateKey));
  const seed = pkcs8.slice(pkcs8.length - 32); // PKCS#8 ends with the 32-byte seed
  const pubBlob = cat(str('ssh-ed25519'), str(pub));
  const check = crypto.getRandomValues(new Uint8Array(4));
  let priv = cat(check, check, str('ssh-ed25519'), str(pub), str(cat(seed, pub)), str(comment));
  const pad = (8 - (priv.length % 8)) % 8;
  priv = cat(priv, new Uint8Array(Array.from({ length: pad }, (_, i) => i + 1)));
  const blob = cat(new TextEncoder().encode('openssh-key-v1\0'), str('none'), str('none'), str(''), u32(1), str(pubBlob), str(priv));
  const body = b64(blob).replace(/.{1,70}/g, '$&\n');
  return {
    privateKey: `-----BEGIN OPENSSH PRIVATE KEY-----\n${body}-----END OPENSSH PRIVATE KEY-----\n`,
    publicKey: `ssh-ed25519 ${b64(pubBlob)} ${comment}`,
  };
}

/** Saves text as a file in the browser's downloads. */
export function saveFile(name: string, text: string) {
  const url = URL.createObjectURL(new Blob([text], { type: 'application/octet-stream' }));
  const a = document.createElement('a');
  a.href = url;
  a.download = name;
  document.body.appendChild(a);
  a.click();
  a.remove();
  setTimeout(() => URL.revokeObjectURL(url), 1000);
}
