import { polyfillCountryFlagEmojis } from 'country-flag-emoji-polyfill';
import flagFont from 'country-flag-emoji-polyfill/dist/TwemojiCountryFlags.woff2?url';

/**
 * Country flags everywhere: Windows browsers draw a flag emoji as two letters ("DE"). There – and only
 * there – a small font with the flags (Twemoji, CC-BY 4.0) is loaded from our own build; it covers the
 * flag characters only (--font-sans lists it first).
 */
export function enableFlagEmojis() {
  try { polyfillCountryFlagEmojis('Twemoji Country Flags', flagFont); } catch { /* no canvas: no flags */ }
}
