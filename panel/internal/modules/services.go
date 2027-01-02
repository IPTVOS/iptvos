package modules

import (
	"context"
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/cache"
	"github.com/IPTVOS/iptvos/panel/internal/config"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Services: the panel's running services a module may use. Any of them can
// be nil in a test; a module checks what it needs. A module reads the panel's
// data through Store and its own tables through Store.Pool; it never writes
// the panel's tables except through Store's methods (credits: Store.BookFees).
type Services struct {
	Store  *store.Store
	Cache  *cache.Cache
	Config *config.Config
	Bundle *i18n.Bundle
	Log    *i18n.Logger
	// Auth: the lines' sign-in (Authenticate, CheckAccount, CheckClient).
	Auth *auth.Service
	// HQ: the module's own calls to IPTV OS (hqlink.Service.ModuleCall for this
	// panel): nothing is sent while the panel is not linked or the module is
	// not in its entitlement.
	HQ func(ctx context.Context, key, path string, body, out any) error
	// PanelID: this installation's ID at IPTV OS ("" before the first link).
	PanelID func() string
	// Quota: the module's quotas in the signed entitlement (nil when it does not run).
	Quota func(key string) map[string]int
	// MailAccount mails a panel account (a reseller) in its language; subject
	// and body are i18n keys (a module's own "m.<key>.…" too), link a path of
	// the panel. Nil without mail.
	MailAccount func(ctx context.Context, a *store.Admin, subjectKey, bodyKey string, args map[string]string, link string)
	// Content: a line's content as the player API serves it (internal/xtream),
	// for a module's own app after the module signed the line in. Nil in a
	// test without it.
	Content LineContent
}

// GuideProgrammes and LiveChannels are the panel's own data: a module limits
// what an app may ask (time window, channel count) and never hands
// LiveChannels (source addresses) to an app.
//
// LineContent is what the player API (internal/xtream, content.go) gives a module
// for a line it has authenticated itself (Auth.Authenticate, CheckClient):
// the same bouquets, order, adult setting, library and guide as in every
// other player. Entries have the player API's shapes; the play links are
// the panel's sealed /play/ links (no credentials in them), checked again
// when they are opened.
type LineContent interface {
	// LineCatalog: the line's live channels, films and series with their
	// categories ({live, vod, series, timezone}); live entries carry
	// archive_days and has_epg. No play links (the body stays the same while
	// the catalogue does).
	LineCatalog(r *http.Request, u *store.User) (map[string]any, error)
	// LineVODInfo / LineSeriesInfo write get_vod_info / get_series_info for the line.
	LineVODInfo(w http.ResponseWriter, r *http.Request, u *store.User, id int64)
	LineSeriesInfo(w http.ResponseWriter, r *http.Request, u *store.User, id int64)
	// LineAdultUnlock checks the line's adult PIN for the app's parental lock
	// (the line's adult mode "pin"), as the web player's, and writes the answer.
	LineAdultUnlock(w http.ResponseWriter, r *http.Request, u *store.User, pin string)
	// LineFormats: the formats the line may play live channels in ("m3u8", "ts"; empty: none).
	LineFormats(u *store.User) []string
	// LinePlayURL: a sealed play link of kind live | vod | series (ext ts | m3u8); false: not the line's.
	LinePlayURL(r *http.Request, u *store.User, kind string, id int64, ext string) (string, bool)
	// LineLiveStreams: the live channels the line sees.
	LineLiveStreams(ctx context.Context, userID int64) ([]store.Stream, error)
	// LiveChannels: the panel's enabled live channels.
	LiveChannels(ctx context.Context) ([]store.Stream, error)
	// GuideProgrammes: the guide's listings of guide keys (Stream.EPGKey) between from and to; perChannel 0 = all.
	GuideProgrammes(ctx context.Context, keys []string, from, to time.Time, perChannel int) ([]store.EPGProgramme, error)
	// ArchiveSince: from when a channel's catch-up archive can be watched (now: no archive).
	ArchiveSince(s *store.Stream, now time.Time) time.Time
	// CatchupURL: a sealed link to a range of a channel's archive (MPEG-TS); "" when links cannot be sealed.
	CatchupURL(r *http.Request, u *store.User, s *store.Stream, start time.Time, minutes int, format string) string
}
