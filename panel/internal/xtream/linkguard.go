package xtream

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The stream links of an M3U playlist (get.php, /playlist/…) can expire and
// can be bound to the viewer the playlist was handed to:
//
//   - Settings › Playlist & API › links "token": they expire after
//     token_ttl_hours;
//   - Settings › Origin protection, bind_token_ip: they expire, and they
//     open only from the address that loaded the playlist.
//
// Both are off unless the operator switches them on. The check runs where
// the player opens the link (/play/…); what it is sent on to – a stream
// server with a viewer token of its own – is not touched. The link of a remote
// title the panel passes on itself (vodrelay.go) counts the same. Not covered: links
// with the user name and password in them, and the lists of receivers
// (Enigma2 bouquets and every other format that is not M3U), which a
// receiver keeps for months.
//
// Nobody who plays the playlist it loaded is refused:
//
//   - an IPv6 address counts as its /64 network;
//   - a device with IPv4 and IPv6 may load the playlist over one and open a
//     link over the other: the first address of the other kind that opens a
//     link of the playlist belongs to it from then on;
//   - behind Cloudflare without Cloudflare mode the panel sees Cloudflare's
//     address, which changes: such a playlist is not bound (viaProxy);
//   - what was opened in time may be opened again for reopenFor after the end
//     (seeking in a film, a reconnect of a running channel), also when the
//     operator shortens the lifetime and the end comes at once.

const (
	// reopenFor is how long a link opened before it expired may be opened again.
	reopenFor = 12 * time.Hour
	// noteWithin: what was opened is remembered until the end only this long
	// before it; earlier just for reopenFor, as a playlist may live for weeks.
	noteWithin = 24 * time.Hour
)

// playlistToken is what the play tokens of a playlist handed out on r have in
// common; Kind and ID are the entry's.
func (h *Handler) playlistToken(r *http.Request, u *store.User) secure.PlayToken {
	return h.playlistTokenAt(r, u, time.Now())
}

func (h *Handler) playlistTokenAt(r *http.Request, u *store.User, now time.Time) secure.PlayToken {
	t := secure.PlayToken{LineID: u.ID, PassFP: secure.PasswordFingerprint(u.PasswordHash)}
	v := h.set.Get()
	if v.LinksExpire() {
		t.Issued = now.Unix()
	}
	if ip := httpx.ClientIP(r); v.LinksBound() && !h.viaProxy(ip) {
		t.Addr = secure.AddrKey(ip)
	}
	return t
}

// viaProxy: ip is one of Cloudflare's servers, not the viewer, because
// Cloudflare mode is off. The next request may come from another one.
func (h *Handler) viaProxy(ip string) bool {
	return !h.set.Get().CFMode && h.doms != nil && h.doms.Proxied(ip)
}

// linkOpens tells whether a playlist's link may be opened from ip now. What
// the operator switched off again no longer counts, for older links too.
func (h *Handler) linkOpens(ctx context.Context, t secure.PlayToken, ip string, now time.Time) bool {
	if t.Issued == 0 {
		return true
	}
	v := h.set.Get()
	if !v.LinksExpire() {
		return true
	}
	// what was opened, not from where: the address of a bound link is checked
	// below, and that of any other viewer may change
	field := strconv.Itoa(int(t.Kind)) + ":" + strconv.FormatInt(t.ID, 10)
	left := time.Unix(t.Issued, 0).Add(v.TokenTTL()).Sub(now)
	expired := v.LinkExpired(t.Issued, now)
	if expired {
		if _, opened, _ := h.c.HashGet(ctx, loadKey("load", t), field); !opened {
			return false
		}
	}
	if addr := secure.AddrKey(ip); t.Addr != "" && v.LinksBound() && addr != t.Addr && !h.viaProxy(ip) && !h.otherFamily(ctx, t, addr, max(left, 0)+reopenFor) {
		return false
	}
	if !expired {
		keep := reopenFor
		if left <= noteWithin {
			keep += left
		}
		_, _ = h.c.HashSetNX(ctx, loadKey("load", t), field, "1", keep)
	}
	return true
}

// loadKey names the two cache entries of a playlist that was handed out:
// "load", what was opened, and "pair", which address of the other kind belongs to it.
func loadKey(what string, t secure.PlayToken) string {
	return "play:" + what + ":" + strconv.FormatInt(t.LineID, 10) + ":" + strconv.FormatInt(t.Issued, 10) + ":" + t.Addr
}

// otherFamily: addr is of the other kind (IPv4, IPv6) than the address the
// playlist was handed to, and the first of that kind to open one of its
// links. That is remembered for keep.
func (h *Handler) otherFamily(ctx context.Context, t secure.PlayToken, addr string, keep time.Duration) bool {
	if addr == "" || strings.Contains(addr, ":") == strings.Contains(t.Addr, ":") {
		return false
	}
	if first, err := h.c.KVSetNX(ctx, loadKey("pair", t), addr, keep); err != nil || first {
		return true // without the cache nobody is locked out
	}
	got, _, err := h.c.KVGet(ctx, loadKey("pair", t))
	return err != nil || got == addr
}
