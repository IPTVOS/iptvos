package secure

import (
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"strconv"
	"strings"
	"time"
)

// PreviewPrefix marks admin preview tokens (the stream hook tells them apart).
const PreviewPrefix = "pv"

// Previews signs the short-lived tokens with which the panel's team watches
// a channel (preview, stream control). They carry the channel and expiry
// themselves: whoever holds the key checks them without asking the panel's
// Redis – a server that only serves players gets the derived key.
type Previews struct{ key []byte }

// PreviewKey derives the preview key from SECRET_KEY.
func PreviewKey(secret string) ([]byte, error) {
	if len(secret) < 16 {
		return nil, errors.New("SECRET_KEY must be at least 16 characters")
	}
	k := sha256.Sum256([]byte("iptvos-preview-v1:" + secret))
	return k[:], nil
}

// NewPreviews uses a key from PreviewKey.
func NewPreviews(key []byte) (*Previews, error) {
	if len(key) != 32 {
		return nil, errors.New("preview key: 32 bytes expected")
	}
	return &Previews{key: key}, nil
}

var b64 = base64.RawURLEncoding

// Issue mints a token for slug, valid for ttl.
func (p *Previews) Issue(slug string, adminID int64, ttl time.Duration) string {
	payload := strconv.FormatInt(time.Now().Add(ttl).Unix(), 10) + "|" + strconv.FormatInt(adminID, 10) + "|" + slug
	body := b64.EncodeToString([]byte(payload))
	return PreviewPrefix + body + "." + p.mac(body)
}

// Resolve returns the slug a valid, unexpired token is for.
func (p *Previews) Resolve(tok string) (slug string, ok bool) {
	if p == nil || !strings.HasPrefix(tok, PreviewPrefix) || len(tok) > 1024 {
		return "", false
	}
	body, sig, found := strings.Cut(tok[len(PreviewPrefix):], ".")
	if !found || !hmac.Equal([]byte(sig), []byte(p.mac(body))) {
		return "", false
	}
	raw, err := b64.DecodeString(body)
	if err != nil {
		return "", false
	}
	parts := strings.SplitN(string(raw), "|", 3)
	if len(parts) != 3 {
		return "", false
	}
	exp, err := strconv.ParseInt(parts[0], 10, 64)
	if err != nil || time.Now().Unix() > exp {
		return "", false
	}
	return parts[2], true
}

func (p *Previews) mac(body string) string {
	m := hmac.New(sha256.New, p.key)
	m.Write([]byte("preview:" + body))
	return b64.EncodeToString(m.Sum(nil)[:16])
}
