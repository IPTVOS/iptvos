package admin

import (
	"errors"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// POST /api/admin/lines/decode-link {link}
//
// Tells whom a stream link belongs to: encrypted /play/<token>/… links and
// the legacy /live|movie|series/<user>/<pass>/<id>.<ext> and /<user>/<pass>/<id>
// forms. Shows the line, the stream and whether the link still works (a
// password change invalidates encrypted links). Resellers decode links of
// their own lines only.

var (
	playLinkRe   = regexp.MustCompile(`/play/([A-Za-z0-9_-]{20,})`)
	legacyLinkRe = regexp.MustCompile(`^/(?:(live|movie|series)/)?([^/]+)/([^/]+)/(\d+)(?:\.[a-z0-9]+)?$`)
)

type linkInfo struct {
	Format     string `json:"format"` // play | legacy
	Valid      bool   `json:"valid"`
	Reason     string `json:"reason,omitempty"` // password_changed | expired | wrong_password | line_deleted | stream_missing
	LineID     int64  `json:"line_id,omitempty"`
	Username   string `json:"username,omitempty"`
	Kind       string `json:"kind,omitempty"` // live | movie | series
	StreamID   int64  `json:"stream_id,omitempty"`
	StreamName string `json:"stream_name,omitempty"`
}

func (h *Handler) decodeLink(w http.ResponseWriter, r *http.Request) {
	var in struct {
		Link string `json:"link"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	raw := strings.TrimSpace(in.Link)
	ctx := r.Context()
	info := linkInfo{}
	var u *store.User
	var err error
	if m := playLinkRe.FindStringSubmatch(raw); m != nil || (!strings.Contains(raw, "/") && len(raw) >= 20) {
		tok := raw
		if m != nil {
			tok = m[1]
		}
		if h.links == nil {
			h.badRequest(w, r, "encrypted links are not available (SECRET_KEY)")
			return
		}
		t, terr := h.links.Open(tok)
		if terr != nil {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.link_invalid")
			return
		}
		info.Format, info.LineID, info.StreamID = "play", t.LineID, t.ID
		info.Kind = map[secure.PlayKind]string{secure.PlayLive: "live", secure.PlayMovie: "movie", secure.PlaySeries: "series"}[t.Kind]
		u, err = h.st.UserByID(ctx, t.LineID)
		if err == nil {
			info.Valid = secure.PasswordFingerprint(u.PasswordHash) == t.PassFP
			if !info.Valid {
				info.Reason = "password_changed"
			} else if v := h.set.Get(); t.Issued > 0 && (v.BindTokenIP || v.PlaylistLinks == "token") && time.Since(time.Unix(t.Issued, 0)) > v.TokenTTL() {
				info.Valid, info.Reason = false, "expired"
			}
		}
	} else {
		p := raw
		if pu, perr := url.Parse(raw); perr == nil && pu.Path != "" {
			p = pu.Path
		}
		m := legacyLinkRe.FindStringSubmatch(p)
		if m == nil {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.link_invalid")
			return
		}
		info.Format, info.Kind = "legacy", m[1]
		if info.Kind == "" {
			info.Kind = "live"
		}
		info.StreamID, _ = strconv.ParseInt(m[4], 10, 64)
		user, _ := url.PathUnescape(m[2])
		pass, _ := url.PathUnescape(m[3])
		u, err = h.st.UserByUsername(ctx, user)
		if err == nil {
			info.LineID = u.ID
			info.Valid = bcrypt.CompareHashAndPassword([]byte(u.PasswordHash), []byte(pass)) == nil
			if !info.Valid {
				info.Reason = "wrong_password"
			}
		}
	}
	if errors.Is(err, store.ErrNotFound) { // the same answer as for another reseller's line: no username lookup
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	// Resellers see links of their own lines only.
	scope, err := h.guard.Scope(ctx, principal(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if !inScope(scope, u) {
		httpx.Error(w, r, h.b, http.StatusNotFound, "error.not_found")
		return
	}
	info.Username = u.Username
	if info.Kind == "live" || (info.Kind == "movie" && info.StreamID < 100_000_000) {
		if s, err := h.st.StreamByID(ctx, info.StreamID); err == nil {
			info.StreamName = s.Name
		} else if info.Valid {
			info.Valid, info.Reason = false, "stream_missing"
		}
	}
	httpx.JSON(w, http.StatusOK, info)
}
