package xtream

import (
	"context"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/settings"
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
// server with a viewer token of its own – is not touched. Not covered: links
// with the user name and password in them, and Enigma2 bouquets, which a
// receiver keeps for months.
//
// Nobody who plays the playlist it loaded is refused:
//
//   - an IPv6 address counts as its /64 network;
//   - a device with IPv4 and IPv6 may load the playlist over one and open a
//     link over the other: the first address of the other kind that opens a
//     link of the playlist belongs to it from then on;
//   - what was opened in time may be opened again for reopenFor (seeking in
//     a film, a reconnect of a running channel).

// reopenFor is how long a link opened before it expired may be opened again.
const reopenFor = 12 * time.Hour

// linksExpire, linksBound: what the settings ask of a playlist's links.
func linksBound(v *settings.Values) bool  { return v.BindTokenIP && v.PlaylistLinks != "legacy" }
func linksExpire(v *settings.Values) bool { return v.PlaylistLinks == "token" || linksBound(v) }

// playlistToken is what the play tokens of a playlist handed out on r have in
// common; Kind and ID are the entry's.
func (h *Handler) playlistToken(r *http.Request, u *store.User) secure.PlayToken {
	t := secure.PlayToken{LineID: u.ID, PassFP: secure.PasswordFingerprint(u.PasswordHash)}
	v := h.set.Get()
	if linksExpire(v) {
		t.Issued = time.Now().Unix()
	}
	if linksBound(v) {
		t.Addr = secure.AddrKey(httpx.ClientIP(r))
	}
	return t
}

// linkOpens tells whether a playlist's link may be opened from ip now. What
// the operator switched off again no longer counts, for older links too.
func (h *Handler) linkOpens(ctx context.Context, t secure.PlayToken, ip string, now time.Time) bool {
	if t.Issued == 0 {
		return true
	}
	v := h.set.Get()
	if !linksExpire(v) {
		return true
	}
	addr := secure.AddrKey(ip)
	if t.Addr != "" && linksBound(v) && addr != t.Addr && !h.otherFamily(ctx, t, addr) {
		return false
	}
	key := "play:open:" + strconv.FormatInt(t.LineID, 10) + ":" + strconv.Itoa(int(t.Kind)) + ":" + strconv.FormatInt(t.ID, 10) +
		":" + strconv.FormatInt(t.Issued, 10) + ":" + addr
	if now.Before(time.Unix(t.Issued, 0).Add(v.TokenTTL())) {
		_, _ = h.c.KVSetNX(ctx, key, "1", v.TokenTTL()+reopenFor)
		return true
	}
	_, opened, _ := h.c.KVGet(ctx, key)
	return opened
}

// otherFamily: addr is of the other kind (IPv4, IPv6) than the address the
// playlist was handed to, and the first of that kind to open one of its links.
func (h *Handler) otherFamily(ctx context.Context, t secure.PlayToken, addr string) bool {
	if addr == "" || strings.Contains(addr, ":") == strings.Contains(t.Addr, ":") {
		return false
	}
	key := "play:pair:" + strconv.FormatInt(t.LineID, 10) + ":" + strconv.FormatInt(t.Issued, 10) + ":" + t.Addr
	ttl := h.set.Get().TokenTTL() + reopenFor
	if first, err := h.c.KVSetNX(ctx, key, addr, ttl); err != nil || first {
		return true // without the cache nobody is locked out
	}
	got, _, err := h.c.KVGet(ctx, key)
	return err != nil || got == addr
}
