// Package secure holds small, dependency-free security primitives:
// random tokens, AES-GCM sealing for secrets at rest, TOTP (RFC 6238) and
// one-time recovery codes.
package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/rand"
	"crypto/sha1"
	"crypto/sha256"
	"crypto/subtle"
	"encoding/base32"
	"encoding/base64"
	"encoding/binary"
	"encoding/hex"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"
)

// RandomToken returns n random bytes, base64url-encoded without padding.
func RandomToken(n int) string {
	b := make([]byte, n)
	if _, err := rand.Read(b); err != nil {
		panic(err) // the OS CSPRNG never fails on supported platforms
	}
	return base64.RawURLEncoding.EncodeToString(b)
}

// HashToken is used to store tokens server-side so a leaked store does not
// leak usable tokens.
func HashToken(t string) string {
	sum := sha256.Sum256([]byte(t))
	return hex.EncodeToString(sum[:])
}

// MaskURLs shortens every URL in a text to its scheme and host:
// sources carry provider logins in the user info ("http://user:pass@host")
// or the path ("/live/USER/PASS/1.ts"). A URL with user info keeps only its
// scheme.
func MaskURLs(v string) string {
	return urlPart.ReplaceAllStringFunc(v, func(u string) string {
		tail := ""
		if t := strings.TrimRight(u, `:,;.)]'"`); t != u {
			u, tail = t, u[len(t):]
		}
		i := strings.Index(u, "://") + 3
		if strings.Contains(u[i:], "@") {
			return u[:i] + "…" + tail
		}
		host, rest := u[i:], ""
		if j := strings.IndexAny(host, "/?#"); j >= 0 {
			host, rest = host[:j], host[j:]
		}
		if rest != "" {
			rest = "/…"
		}
		return u[:i] + host + rest + tail
	})
}

var urlPart = regexp.MustCompile(`[A-Za-z][A-Za-z0-9+.-]*://[^\s'"<>]+`)

// Equal compares secrets in constant time.
func Equal(a, b string) bool { return subtle.ConstantTimeCompare([]byte(a), []byte(b)) == 1 }

// ---- AES-GCM box -------------------------------------------------------------

type Box struct{ aead cipher.AEAD }

// NewBox derives a 256-bit key from secret (SECRET_KEY).
func NewBox(secret string) (*Box, error) {
	if len(secret) < 16 {
		return nil, errors.New("SECRET_KEY must be at least 16 characters")
	}
	key := sha256.Sum256([]byte("iptvos-box-v1:" + secret))
	block, err := aes.NewCipher(key[:])
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	return &Box{aead: aead}, nil
}

func (b *Box) Seal(plain string) string {
	nonce := make([]byte, b.aead.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		panic(err)
	}
	return base64.RawStdEncoding.EncodeToString(b.aead.Seal(nonce, nonce, []byte(plain), nil))
}

func (b *Box) Open(sealed string) (string, error) {
	raw, err := base64.RawStdEncoding.DecodeString(sealed)
	if err != nil || len(raw) < b.aead.NonceSize() {
		return "", errors.New("malformed sealed value")
	}
	n := b.aead.NonceSize()
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil {
		return "", errors.New("cannot decrypt (wrong SECRET_KEY?)")
	}
	return string(plain), nil
}

// ---- TOTP (RFC 6238: HMAC-SHA1, 30 s, 6 digits) ---------------------------

const totpPeriod = 30

var b32 = base32.StdEncoding.WithPadding(base32.NoPadding)

// NewTOTPSecret returns a random 160-bit secret in base32 (as authenticator apps expect).
func NewTOTPSecret() string {
	b := make([]byte, 20)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return b32.EncodeToString(b)
}

func totpAt(key []byte, step int64) string {
	var msg [8]byte
	binary.BigEndian.PutUint64(msg[:], uint64(step))
	mac := hmac.New(sha1.New, key)
	mac.Write(msg[:])
	sum := mac.Sum(nil)
	off := sum[len(sum)-1] & 0x0f
	code := (binary.BigEndian.Uint32(sum[off:off+4]) & 0x7fffffff) % 1_000_000
	return fmt.Sprintf("%06d", code)
}

// VerifyTOTP checks code against the current step ±1 (clock drift) and
// returns the matching step so callers can reject replays.
func VerifyTOTP(secret, code string, now time.Time) (int64, bool) {
	code = strings.ReplaceAll(strings.TrimSpace(code), " ", "")
	if len(code) != 6 {
		return 0, false
	}
	key, err := b32.DecodeString(strings.ToUpper(secret))
	if err != nil {
		return 0, false
	}
	cur := now.Unix() / totpPeriod
	for _, step := range []int64{cur, cur - 1, cur + 1} {
		if Equal(totpAt(key, step), code) {
			return step, true
		}
	}
	return 0, false
}

// OTPAuthURL builds the otpauth:// URI encoded in the enrollment QR code.
func OTPAuthURL(issuer, account, secret string) string {
	label := url.PathEscape(issuer + ":" + account)
	q := url.Values{"secret": {secret}, "issuer": {issuer}, "algorithm": {"SHA1"}, "digits": {"6"}, "period": {"30"}}
	return "otpauth://totp/" + label + "?" + q.Encode()
}

// ---- recovery codes ----------------------------------------------------------

// NormalizeRecoveryCode lowercases and strips separators so users can type
// codes with or without the dash.
func NormalizeRecoveryCode(c string) string {
	return strings.ToLower(strings.NewReplacer("-", "", " ", "").Replace(strings.TrimSpace(c)))
}

// RecoveryCodes returns n codes formatted "xxxxx-xxxxx" and their hashes.
func RecoveryCodes(n int) (codes, hashes []string) {
	const alphabet = "abcdefghjkmnpqrstuvwxyz23456789"
	for i := 0; i < n; i++ {
		buf := make([]byte, 10)
		if _, err := rand.Read(buf); err != nil {
			panic(err)
		}
		for j := range buf {
			buf[j] = alphabet[int(buf[j])%len(alphabet)]
		}
		code := string(buf[:5]) + "-" + string(buf[5:])
		codes = append(codes, code)
		hashes = append(hashes, HashToken(NormalizeRecoveryCode(code)))
	}
	return codes, hashes
}
