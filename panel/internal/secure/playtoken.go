package secure

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/binary"
	"errors"
	"net/netip"
)

// Play tokens are the encrypted stream links of playlists (XUI style
// /play/<token>/<ext>): the URL carries no username or password, cannot be
// guessed or altered (AES-GCM), and the panel can decode it again. A token
// names the line, the kind and id of the stream and a fingerprint of the
// line's password, so changing the password invalidates every link.

// PlayKind is what a play token points to.
type PlayKind byte

const (
	PlayLive   PlayKind = 1
	PlayMovie  PlayKind = 2 // VOD stream or library movie (ids as in the player API)
	PlaySeries PlayKind = 3 // series episode
	PlayGuide  PlayKind = 4 // the line's XMLTV guide (ID 0): the playlist's url-tvg without credentials
	// PlayCatchup: a range of a channel's catch-up archive (ID = stream id,
	// Start and Minutes set) – a module's app asks for one (modules.LineContent).
	PlayCatchup PlayKind = 5
	playVersion          = 1
	// Version 2 (app devices' links of the 1.x apps module, #39) is gone:
	// such tokens no longer open. Version 3 also names when the link was
	// handed out and to which address (Settings › Origin protection).
	playVersionBound = 3
)

// PlayToken is the content of a play token.
type PlayToken struct {
	Kind   PlayKind
	LineID int64
	ID     int64  // stream / movie / episode id as in the player API
	PassFP uint32 // fingerprint of the line's password hash
	// Catch-up (Kind PlayCatchup) only: the range of the archive.
	Start   int64 // unix seconds
	Minutes int
	// Issued (unix seconds; 0: the link never expires) and Addr (as AddrKey
	// writes it; "": any address): a playlist's links with the stream link
	// protection on.
	Issued int64
	Addr   string
}

// AddrKey is the form an address has in a play token: an IPv4 address, or
// the /64 network of an IPv6 one (a device changes the rest by itself). ""
// when ip is no address.
func AddrKey(ip string) string {
	a, err := netip.ParseAddr(ip)
	if err != nil {
		return ""
	}
	if a = a.Unmap().WithZone(""); a.Is4() {
		return a.String()
	}
	return netip.PrefixFrom(a, 64).Masked().Addr().String()
}

// VODLinkKey is the key of the links inside the playlists of relayed HLS
// titles, derived from SECRET_KEY.
func VODLinkKey(secret string) []byte {
	key := sha256.Sum256([]byte("iptvos-vodlink-v1:" + secret))
	return key[:]
}

// PlayBox seals and opens play tokens.
type PlayBox struct {
	aead     cipher.AEAD
	nonceKey []byte
}

// NewPlayBox derives its own key from SECRET_KEY (separate from Box).
func NewPlayBox(secret string) (*PlayBox, error) {
	key, err := PlayKey(secret)
	if err != nil {
		return nil, err
	}
	return NewPlayBoxKey(key)
}

// PlayKey is the key of the /play/ links derived from SECRET_KEY. A server
// that only serves players gets this key, not SECRET_KEY: the links it
// hands out keep working, the panel's other secrets stay with the panel.
func PlayKey(secret string) ([]byte, error) {
	if len(secret) < 16 {
		return nil, errors.New("SECRET_KEY must be at least 16 characters")
	}
	key := sha256.Sum256([]byte("iptvos-play-v1:" + secret))
	return key[:], nil
}

// NewPlayBoxKey opens and seals with a key from PlayKey.
func NewPlayBoxKey(key []byte) (*PlayBox, error) {
	if len(key) != 32 {
		return nil, errors.New("play key: 32 bytes expected")
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	aead, err := cipher.NewGCM(block)
	if err != nil {
		return nil, err
	}
	sub := hmac.New(sha256.New, key)
	sub.Write([]byte("iptvos-play-nonce-v1"))
	return &PlayBox{aead: aead, nonceKey: sub.Sum(nil)}, nil
}

// PasswordFingerprint is a short value that changes with the password hash.
func PasswordFingerprint(passwordHash string) uint32 {
	sum := sha256.Sum256([]byte("play-fp:" + passwordHash))
	return binary.BigEndian.Uint32(sum[:4])
}

// Seal returns the URL-safe token. The nonce is a keyed hash of the content:
// the same content gives the same token, so a channel keeps its address when
// a player loads the list again (some tell channels apart by it), and two
// contents never share a nonce but by a collision of the hash.
func (b *PlayBox) Seal(t PlayToken) string {
	plain := make([]byte, 0, 2+4*binary.MaxVarintLen64+4)
	version := byte(playVersion)
	if t.Issued > 0 {
		version = playVersionBound
	}
	plain = append(plain, version, byte(t.Kind))
	plain = binary.AppendUvarint(plain, uint64(t.LineID))
	plain = binary.AppendUvarint(plain, uint64(t.ID))
	plain = binary.BigEndian.AppendUint32(plain, t.PassFP)
	if t.Kind == PlayCatchup {
		plain = binary.AppendUvarint(plain, uint64(max(t.Start, 0)))
		plain = binary.AppendUvarint(plain, uint64(max(t.Minutes, 0)))
	}
	if t.Issued > 0 {
		plain = binary.AppendUvarint(plain, uint64(t.Issued))
		if a, err := netip.ParseAddr(t.Addr); err == nil {
			plain = append(plain, a.AsSlice()...)
		}
	}
	mac := hmac.New(sha256.New, b.nonceKey)
	mac.Write(plain)
	nonce := mac.Sum(nil)[:b.aead.NonceSize()]
	return base64.RawURLEncoding.EncodeToString(b.aead.Seal(nonce, nonce, plain, nil))
}

var errPlayToken = errors.New("invalid play token")

// Open checks and decodes a token.
func (b *PlayBox) Open(token string) (PlayToken, error) {
	raw, err := base64.RawURLEncoding.DecodeString(token)
	n := b.aead.NonceSize()
	if err != nil || len(raw) < n+b.aead.Overhead()+2 {
		return PlayToken{}, errPlayToken
	}
	plain, err := b.aead.Open(nil, raw[:n], raw[n:], nil)
	if err != nil || len(plain) < 2 || (plain[0] != playVersion && plain[0] != playVersionBound) {
		return PlayToken{}, errPlayToken
	}
	t := PlayToken{Kind: PlayKind(plain[1])}
	rest := plain[2:]
	line, k := binary.Uvarint(rest)
	if k <= 0 {
		return PlayToken{}, errPlayToken
	}
	rest = rest[k:]
	id, k := binary.Uvarint(rest)
	if k <= 0 || len(rest[k:]) < 4 {
		return PlayToken{}, errPlayToken
	}
	rest = rest[k:]
	t.LineID, t.ID, t.PassFP = int64(line), int64(id), binary.BigEndian.Uint32(rest[:4])
	rest = rest[4:]
	if t.Kind == PlayCatchup {
		start, k := binary.Uvarint(rest)
		if k <= 0 || start > 1<<40 {
			return PlayToken{}, errPlayToken
		}
		rest = rest[k:]
		minutes, k := binary.Uvarint(rest)
		if k <= 0 || minutes == 0 || minutes > 24*60 {
			return PlayToken{}, errPlayToken
		}
		rest = rest[k:]
		t.Start, t.Minutes = int64(start), int(minutes)
	}
	if plain[0] == playVersionBound {
		issued, k := binary.Uvarint(rest)
		if k <= 0 || issued == 0 || issued > 1<<40 {
			return PlayToken{}, errPlayToken
		}
		t.Issued, rest = int64(issued), rest[k:]
		if a, ok := netip.AddrFromSlice(rest); ok {
			t.Addr, rest = a.String(), nil
		}
	}
	if len(rest) != 0 || t.Kind < PlayLive || t.Kind > PlayCatchup {
		return PlayToken{}, errPlayToken
	}
	return t, nil
}
