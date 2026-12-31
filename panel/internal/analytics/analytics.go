// Package analytics is the first-party visitor statistics of the sales site
// (iptv-os.com) and of every panel's shops: no third party, no cookies, no
// consent banner. The definitions are those of analytics-spec.md.
//
// A visitor is a daily hash of IP, user agent and site: the salt changes
// every UTC day, so nobody can be followed from one day to the next, and
// neither the address nor the user agent is stored. A session is the hits
// of one visitor on one site with no gap longer than 30 minutes.
//
// The page sends a small beacon (POST /api/a) on every view, on the steps
// of the shop (package, checkout) and when it is left; orders and sign-ups
// come from the application's own tables, so the numbers end in money that
// really arrived.
package analytics

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/binary"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net"
	"net/http"
	"net/url"
	"strings"
	"sync"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
)

// SessionGap: a hit later than this after the session's last one starts a
// new session. LiveWindow: a session is live while its last hit is this young.
const (
	SessionGap = 30 * time.Minute
	LiveWindow = 5 * time.Minute
)

// Hit is one event of a visitor.
type Hit struct {
	At       time.Time
	Site     string // site (iptv-os.com), shop (a panel's shop) or sf:<slug> (a storefront)
	Visitor  string // the daily hash
	Path     string
	Event    string // view, notfound, package, checkout, signup, trial; leave ends a page, mark only carries Marks
	Ref      string // the referrer's host ("" when none or ourselves); kept from the session's first page view
	Source   string // utm_source … of the session's first tagged page view
	Medium   string
	Campaign string
	Term     string // utm_term: the keyword (or ad group) of a paid click
	Country  string // ISO 3166-1 alpha-2, "" unknown
	Device   string // desktop, mobile, tablet, "" when the page sent no width
	Browser  string
	OS       string
	Lang     string // the browser's first language
	Item     string // what the event is about (a package)
	DC       bool   // from a data-centre network
	Seconds  int    // leave: the seconds the page was visible since its last beacon
	Marks    []string
}

// Events the beacon may send. A view is a page shown to a person, notfound
// the 404 page (no page view), leave a page hidden or closed (it only moves
// the end of the session).
// mark only names something that is counted once per session (a hero
// test's button clicked): no hit, no change to the session's numbers.
var events = map[string]bool{"view": true, "notfound": true, "package": true, "checkout": true, "signup": true, "trial": true, "leave": true, "mark": true}

// Service stores hits and answers reports.
type Service struct {
	pool    *pgxpool.Pool
	site    string
	country func(ip string) string

	// SiteOf names the site a beacon belongs to when one panel serves several
	// (a storefront on its own domain: "sf:<slug>"); nil or "" = the service's
	// own site.
	SiteOf func(r *http.Request) string

	// OwnHosts: the hosts that are the site itself besides the request's own
	// (other names of the same site, the panels, the manual): a referrer from
	// one of them is no referrer. An entry that starts with a dot stands for
	// every name below it (".example.com").
	OwnHosts func(r *http.Request) []string

	// Hosting reports whether an address belongs to a data-centre network
	// (nil: nothing is flagged). Such hits are stored with the flag and left
	// out of the reports unless asked for.
	Hosting func(ip string) bool

	// OnMark is called when a mark arrives for the first time in a session
	// (the page names what it showed: a hero test's version). Never twice for
	// the same session and mark.
	OnMark func(site, mark string)

	// Extras: what the application counts for these sites in a window (paid
	// orders, revenue per currency); asked when a query brings none of its own.
	Extras func(ctx context.Context, sites []string, from, to time.Time) ([]Extra, error)

	// CampaignExtras: the host's money events by campaign (sign-ups, paid
	// orders …), shown beside a campaign's visitors.
	CampaignExtras []CampaignExtra

	mu    sync.Mutex
	day   string
	salt  []byte
	rates map[string]*rate // per IP: beacons per minute

	// live: the masked address behind a visitor id, in memory only and for
	// half an hour – the staff's live view shows it; nothing of it is written
	// down and the full address is not kept at all
	live sync.Map // visitor → liveIP

	now func() time.Time // the tests' clock
}

type rate struct {
	n     int
	since time.Time
}

// New makes the service of one site. country may be nil (no GeoIP);
// behind Cloudflare the CF-IPCountry header is used first.
func New(pool *pgxpool.Pool, site string, country func(ip string) string) *Service {
	return &Service{pool: pool, site: site, country: country, rates: map[string]*rate{}, now: time.Now}
}

// Site is the service's own site.
func (s *Service) Site() string { return s.site }

// beacon is what a page sends: POST /api/a.
type beacon struct {
	Path     string   `json:"p"`
	Event    string   `json:"e"`
	Ref      string   `json:"r"` // document.referrer, on the first view of a page load only
	Item     string   `json:"i"`
	Source   string   `json:"s"`
	Medium   string   `json:"m"`
	Campaign string   `json:"c"`
	Term     string   `json:"t"`
	Width    int      `json:"w"`
	Seconds  int      `json:"d"` // leave: visible seconds since the last beacon
	Marks    []string `json:"x"` // view: what the page showed that is counted once per session
}

// Handler ingests the beacon: POST /api/a {p, e, r, i, s, m, c, t, w, d, x}.
// Not counted: no user agent or a machine's, a navigation to the address
// itself, more than 120 beacons a minute from one address.
func (s *Service) Handler() http.HandlerFunc {
	return func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		ua := r.UserAgent()
		if IsBot(ua) || r.Header.Get("Sec-Fetch-Mode") == "navigate" {
			w.WriteHeader(http.StatusNoContent)
			return
		}
		ip := httpx.ClientIP(r)
		if !s.allow(ip) {
			w.WriteHeader(http.StatusTooManyRequests)
			return
		}
		var in beacon
		if err := json.NewDecoder(io.LimitReader(r.Body, 2048)).Decode(&in); err != nil {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		if in.Event == "" {
			in.Event = "view"
		}
		if !events[in.Event] || !strings.HasPrefix(in.Path, "/") || len(in.Path) > 200 || len(in.Marks) > 8 {
			w.WriteHeader(http.StatusBadRequest)
			return
		}
		site := s.siteOf(r)
		browser, os := ParseUA(ua)
		h := Hit{
			At: s.now(), Site: site, Visitor: s.visitor(ip, ua, site), Path: cleanPath(in.Path), Event: in.Event,
			Country: s.countryOf(r, ip), Device: device(in.Width), Browser: browser, OS: os, Lang: lang(r.Header.Get("Accept-Language")),
			Item: short(in.Item, 80), DC: s.Hosting != nil && s.Hosting(ip), Seconds: in.Seconds,
		}
		if in.Event == "view" { // the referrer and the campaign tags belong to page views
			h.Ref = refHost(in.Ref, s.ownHosts(r))
			h.Source, h.Medium, h.Campaign, h.Term = short(in.Source, 80), short(in.Medium, 80), short(in.Campaign, 80), short(in.Term, 120)
		}
		if in.Event == "view" || in.Event == "mark" {
			for _, m := range in.Marks {
				if m = short(m, 80); m != "" {
					h.Marks = append(h.Marks, m)
				}
			}
		}
		if _, err := s.Record(r.Context(), h); err != nil {
			w.WriteHeader(http.StatusInternalServerError)
			return
		}
		s.noteLive(h.Visitor, ip)
		w.WriteHeader(http.StatusNoContent)
	}
}

type liveIP struct {
	ip string
	at time.Time
}

const liveIPKeep = 30 * time.Minute

// noteLive remembers the masked address behind a visitor for the live view (memory only).
func (s *Service) noteLive(visitor, ip string) {
	now := time.Now()
	s.live.Store(visitor, liveIP{ip: MaskIP(ip), at: now})
	if now.Second()%20 == 0 { // now and then: the old ones go
		s.live.Range(func(k, v any) bool {
			if now.Sub(v.(liveIP).at) > liveIPKeep {
				s.live.Delete(k)
			}
			return true
		})
	}
}

// LiveIP is the masked address (MaskIP) behind a visitor seen in the last
// half hour ("" after that, or after a restart).
func (s *Service) LiveIP(visitor string) string {
	v, ok := s.live.Load(visitor)
	if !ok || time.Since(v.(liveIP).at) > liveIPKeep {
		return ""
	}
	return v.(liveIP).ip
}

// Record files a hit under its session and stores it: the visitor's session
// on the site whose last hit is no older than SessionGap, or a new one. The
// session's row is updated in the same transaction. A leave stores no hit:
// it moves the session's end forward by the seconds the page was visible
// (at most SessionGap, never past now). A mark stores none either and only
// adds its marks. It returns the session's id (0 for a leave or a mark that
// belongs to no session).
func (s *Service) Record(ctx context.Context, h Hit) (int64, error) {
	if h.At.IsZero() {
		h.At = s.now()
	}
	if h.Site == "" {
		h.Site = s.site
	}
	if h.Event == "" {
		h.Event = "view"
	}
	secs := min(max(h.Seconds, 0), int(SessionGap/time.Second))
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return 0, err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	// one hit of a visitor at a time: two first hits must not open two sessions
	if _, err := tx.Exec(ctx, `SELECT pg_advisory_xact_lock(hashtextextended($1, 0))`, h.Visitor); err != nil {
		return 0, err
	}
	gap := SessionGap
	if h.Event == "leave" {
		gap += time.Duration(secs) * time.Second
	}
	var id int64
	// hits of one moment may arrive out of order (two tabs, a view and an
	// event back to back): a session that started up to a gap after this hit
	// is still its session, and then starts with it
	err = tx.QueryRow(ctx, `SELECT id FROM hit_sessions WHERE visitor = $1 AND site = $2 AND last_at >= $3 AND started_at <= $4
		ORDER BY last_at DESC LIMIT 1`, h.Visitor, h.Site, h.At.Add(-gap), h.At.Add(SessionGap)).Scan(&id)
	switch {
	case errors.Is(err, pgx.ErrNoRows):
		if h.Event == "leave" || h.Event == "mark" {
			return 0, nil
		}
		id = randomID()
		if _, err := tx.Exec(ctx, `INSERT INTO hit_sessions (id, site, visitor, started_at, last_at, country, device, browser, os, lang, dc)
			VALUES ($1, $2, $3, $4, $4, $5, $6, $7, $8, $9, $10)`, id, h.Site, h.Visitor, h.At, h.Country, h.Device, h.Browser, h.OS, h.Lang, h.DC); err != nil {
			return 0, err
		}
	case err != nil:
		return 0, err
	}
	if h.Event == "leave" {
		if _, err := tx.Exec(ctx, `UPDATE hit_sessions SET last_at = GREATEST(last_at, LEAST(last_at + $2::int * interval '1 second', $3)) WHERE id = $1`,
			id, secs, h.At); err != nil {
			return 0, err
		}
		return id, tx.Commit(ctx)
	}
	if h.Event == "mark" {
		fresh, err := addMarks(ctx, tx, id, h.Marks)
		if err != nil {
			return 0, err
		}
		if err := tx.Commit(ctx); err != nil {
			return 0, err
		}
		s.marked(h.Site, fresh)
		return id, nil
	}
	// what the session knows goes on the hit: the first page view's referrer,
	// the first tagged page view's campaign tags
	const returning = ` RETURNING referrer, source, medium, campaign, term, country, device, browser, os, lang, dc`
	var row pgx.Row
	if h.Event == "view" {
		row = tx.QueryRow(ctx, `UPDATE hit_sessions SET views = views + 1, last_at = GREATEST(last_at, $2), started_at = LEAST(started_at, $2), exit_path = $3,
				entry_path = CASE WHEN views = 0 THEN $3 ELSE entry_path END,
				referrer = CASE WHEN views = 0 THEN $4 ELSE referrer END,
				source   = CASE WHEN source = '' AND campaign = '' THEN $5 ELSE source END,
				medium   = CASE WHEN source = '' AND campaign = '' THEN $6 ELSE medium END,
				campaign = CASE WHEN source = '' AND campaign = '' THEN $7 ELSE campaign END,
				term     = CASE WHEN source = '' AND campaign = '' THEN $8 ELSE term END,
				device   = CASE WHEN device = '' THEN $9 ELSE device END
			WHERE id = $1`+returning, id, h.At, h.Path, h.Ref, h.Source, h.Medium, h.Campaign, h.Term, h.Device)
	} else {
		row = tx.QueryRow(ctx, `UPDATE hit_sessions SET events = events + 1, last_at = GREATEST(last_at, $2), started_at = LEAST(started_at, $2) WHERE id = $1`+returning, id, h.At)
	}
	if err := row.Scan(&h.Ref, &h.Source, &h.Medium, &h.Campaign, &h.Term, &h.Country, &h.Device, &h.Browser, &h.OS, &h.Lang, &h.DC); err != nil {
		return 0, err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO hits (at, site, visitor, session, path, event, ref, source, medium, campaign, term, country, device, browser, os, lang, item, dc)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12, $13, $14, $15, $16, $17, $18)`,
		h.At, h.Site, h.Visitor, id, h.Path, h.Event, h.Ref, h.Source, h.Medium, h.Campaign, h.Term, h.Country, h.Device, h.Browser, h.OS, h.Lang, h.Item, h.DC); err != nil {
		return 0, err
	}
	fresh, err := addMarks(ctx, tx, id, h.Marks)
	if err != nil {
		return 0, err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, err
	}
	s.marked(h.Site, fresh)
	return id, nil
}

// addMarks puts marks on a session and returns those it had not seen.
func addMarks(ctx context.Context, tx pgx.Tx, id int64, marks []string) ([]string, error) {
	var fresh []string
	for _, m := range marks {
		tag, err := tx.Exec(ctx, `UPDATE hit_sessions SET marks = array_append(marks, $2) WHERE id = $1 AND NOT ($2 = ANY(marks)) AND cardinality(marks) < 32`, id, m)
		if err != nil {
			return nil, err
		}
		if tag.RowsAffected() == 1 {
			fresh = append(fresh, m)
		}
	}
	return fresh, nil
}

func (s *Service) marked(site string, fresh []string) {
	if s.OnMark == nil {
		return
	}
	for _, m := range fresh {
		s.OnMark(site, m)
	}
}

func randomID() int64 {
	var b [8]byte
	_, _ = rand.Read(b[:])
	return int64(binary.BigEndian.Uint64(b[:]) >> 1) // positive
}

// Sweep drops hits and sessions older than 400 days and old salts (call daily).
func (s *Service) Sweep(ctx context.Context) {
	_, _ = s.pool.Exec(ctx, `DELETE FROM hits WHERE at < now() - interval '400 days'`)
	_, _ = s.pool.Exec(ctx, `DELETE FROM hit_sessions WHERE last_at < now() - interval '400 days'`)
	_, _ = s.pool.Exec(ctx, `DELETE FROM hit_salts WHERE day < current_date - 2`)
}

// allow: at most 120 beacons a minute per address.
func (s *Service) allow(ip string) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	now := time.Now()
	if len(s.rates) > 50_000 {
		s.rates = map[string]*rate{}
	}
	r := s.rates[ip]
	if r == nil || now.Sub(r.since) > time.Minute {
		s.rates[ip] = &rate{n: 1, since: now}
		return true
	}
	r.n++
	return r.n <= 120
}

// siteOf is the site a beacon is filed under.
func (s *Service) siteOf(r *http.Request) string {
	if s.SiteOf != nil {
		if v := s.SiteOf(r); v != "" && len(v) <= 60 {
			return v
		}
	}
	return s.site
}

// visitor: sha256(daily salt, ip, user agent, site), 16 bytes.
func (s *Service) visitor(ip, ua, site string) string {
	salt := s.todaySalt()
	h := sha256.New()
	h.Write(salt)
	io.WriteString(h, ip)
	h.Write([]byte{0})
	io.WriteString(h, ua)
	h.Write([]byte{0})
	io.WriteString(h, site)
	return hex.EncodeToString(h.Sum(nil)[:16])
}

// todaySalt: random per UTC day and kept in the database, so a restart does
// not change it.
func (s *Service) todaySalt() []byte {
	day := s.now().UTC().Format("2006-01-02")
	s.mu.Lock()
	if s.day == day && s.salt != nil {
		salt := s.salt
		s.mu.Unlock()
		return salt
	}
	s.mu.Unlock()
	fresh := make([]byte, 16)
	_, _ = rand.Read(fresh)
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	_, _ = s.pool.Exec(ctx, `INSERT INTO hit_salts (day, salt) VALUES ($1, $2) ON CONFLICT (day) DO NOTHING`, day, fresh)
	var salt []byte
	if err := s.pool.QueryRow(ctx, `SELECT salt FROM hit_salts WHERE day = $1`, day).Scan(&salt); err != nil || len(salt) == 0 {
		salt = fresh
	}
	s.mu.Lock()
	s.day, s.salt = day, salt
	s.mu.Unlock()
	return salt
}

func (s *Service) countryOf(r *http.Request, ip string) string {
	if c := strings.ToUpper(r.Header.Get("CF-IPCountry")); len(c) == 2 && c != "XX" && c != "T1" && httpx.FromTrustedProxy(r) {
		return c
	}
	if s.country != nil && net.ParseIP(ip) != nil {
		return strings.ToUpper(s.country(ip))
	}
	return ""
}

// cleanPath drops the query and secrets in the path (order refs, tokens).
func cleanPath(p string) string {
	if i := strings.IndexAny(p, "?#"); i >= 0 {
		p = p[:i]
	}
	parts := strings.Split(p, "/")
	for i, x := range parts {
		if i > 1 && len(x) >= 12 && !strings.ContainsAny(x, " ") && strings.ContainsAny(x, "0123456789") {
			parts[i] = ":id" // /shop/order/AB12…, /admin/panels/42
		}
	}
	return strings.Join(parts, "/")
}

// ownHosts: the hosts a referrer does not count from – the request's own
// and those of the OwnHosts hook.
func (s *Service) ownHosts(r *http.Request) []string {
	own := []string{r.Host}
	if s.OwnHosts != nil {
		own = append(own, s.OwnHosts(r)...)
	}
	return own
}

// refHost: the referrer's host without www., "" for none or one of our own
// hosts (an entry ".example.com" stands for every name below example.com).
func refHost(ref string, own []string) string {
	if ref == "" {
		return ""
	}
	u, err := url.Parse(ref)
	if err != nil || u.Host == "" || (u.Scheme != "http" && u.Scheme != "https") {
		return ""
	}
	h := strings.TrimPrefix(strings.ToLower(u.Hostname()), "www.")
	for _, o := range own {
		o = strings.ToLower(strings.TrimSpace(o))
		if host, _, err := net.SplitHostPort(o); err == nil {
			o = host
		}
		if strings.HasPrefix(o, ".") {
			if strings.HasSuffix(h, o) || h == o[1:] {
				return ""
			}
			continue
		}
		if o != "" && h == strings.TrimPrefix(o, "www.") {
			return ""
		}
	}
	return short(h, 120)
}

// device: from the viewport's width; "" when the page sent none.
func device(width int) string {
	switch {
	case width <= 0:
		return ""
	case width < 768:
		return "mobile"
	case width < 1100:
		return "tablet"
	}
	return "desktop"
}

func lang(al string) string {
	if al == "" {
		return ""
	}
	first := strings.Split(al, ",")[0]
	first = strings.Split(strings.TrimSpace(first), ";")[0]
	if i := strings.IndexAny(first, "-_"); i > 0 {
		first = first[:i]
	}
	return strings.ToLower(short(first, 8))
}

// short keeps at most n bytes of whole characters the database can store.
func short(s string, n int) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\x00", ""))
	if len(s) > n {
		return strings.ToValidUTF8(s[:n], "")
	}
	return s
}
