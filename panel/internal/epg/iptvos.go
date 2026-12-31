package epg

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"
)

// IPTV OS EPG (K-229 / plan 22 WP5, K-232): ready-made guide files, one per
// country, from IPTV OS. The client is part of the panel; the files come only
// with an address IPTV OS signs for a linked panel whose account runs the EPG
// module on it – the 14-day trial (K-165) or a paid subscription; one price,
// every country (K-177). A source of it is stored as "iptvos-epg:<country>"
// (iptvos-epg:de) or as a pack of several countries ("iptvos-epg:all",
// "iptvos-epg:europe", packs.go); the signed address is asked for when a
// guide is fetched. The Worker there serves <base>/<cc>.xml.gz and
// <base>/index.json.
//
// When the module ends (the trial, the subscription, or it moved to another
// panel) the sources stop updating: their import fails with ErrNotEntitled
// without any request, the guide already imported stays until its listings
// run out, and the EPG page says why. Sources with an address of the panel's
// own are never touched.
const Scheme = "iptvos-epg:"

// IPTVOSPriority is the priority an IPTV OS EPG source gets when none is
// given: after the operator's own sources (100), so it fills the channels
// they do not know and changes no guide that works.
const IPTVOSPriority = 200

var (
	// ErrNotEntitled: the panel has no EPG subscription or trial now.
	ErrNotEntitled = errors.New("IPTV OS EPG is off: this panel has no EPG subscription or trial")
	// ErrNotLinked: the panel is not linked to an IPTV OS account.
	ErrNotLinked = errors.New("IPTV OS EPG needs the panel linked to an IPTV OS account")
	// ErrIPTVOSOff: IPTV OS EPG cannot be asked for on this panel (no link
	// service, or IPTV OS has not set it up).
	ErrIPTVOSOff = errors.New("IPTV OS EPG is not available on this panel")
)

var countryRe = regexp.MustCompile(`^[a-z]{2}$`)

// Access is IPTV OS's answer: the panel's base address and signature.
type Access struct {
	Base      string    `json:"base"`
	Exp       int64     `json:"exp"`
	Sig       string    `json:"sig"`
	ExpiresAt time.Time `json:"expires_at"`
}

// IPTVOS is how the panel reaches IPTV OS EPG (cmd/iptv-core wires it to the
// account link, internal/hqlink).
type IPTVOS struct {
	// Active tells, without a request, whether the panel runs the EPG module
	// now (its entitlement document). Nothing is asked while it says no.
	Active func() bool
	// Resolve asks IPTV OS for the signed address (ErrNotEntitled,
	// ErrNotLinked, ErrIPTVOSOff or another error).
	Resolve func(ctx context.Context) (*Access, error)
	// AllowHTTP: a development HQ may hand out an http:// address.
	AllowHTTP bool
}

// Country: one country file of IPTV OS EPG (its index.json).
type Country struct {
	Code       string    `json:"code"` // de, tr, uk (the file's name)
	Channels   int       `json:"channels"`
	Programmes int       `json:"programmes"`
	Updated    time.Time `json:"updated"`
}

type iptvosState struct {
	mu        sync.Mutex
	conf      IPTVOS
	access    *Access
	askedAt   time.Time // when access (or refused) came
	refused   bool      // IPTV OS said no although the document lists the module (moved away since)
	failedAt  time.Time // IPTV OS or the guide files failed: not asked again before failBackoff
	failErr   error
	countries []Country
	listedAt  time.Time
	wasActive bool // the module ran at the last round of imports (Run)
}

// accessKeep: how long an answer of IPTV OS is used – an address (while it
// is good for more than accessMargin) or a refusal. IPTV OS's address lasts
// 6 hours and never past the module's end.
const (
	accessKeep   = time.Hour
	accessMargin = time.Minute
	// failBackoff: after a failure (IPTV OS unreachable, its limit, no EPG set up
	// there, the index not readable) nothing is asked again for this long, so
	// reloading the EPG page cannot use up IPTV OS's limit for the imports.
	failBackoff = 2 * time.Minute
)

// noRedirect: the panel's client for the signed address, never following a
// redirect – the signature goes to the address IPTV OS named and nowhere else.
func (s *Service) noRedirect() *http.Client {
	c := *s.client
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	return &c
}

// failed notes a failure for failBackoff and returns it.
func (s *Service) iptvosFailed(err error) error {
	s.iptvos.mu.Lock()
	s.iptvos.failedAt, s.iptvos.failErr = time.Now(), err
	s.iptvos.mu.Unlock()
	return err
}

// SetIPTVOS: how the panel gets its address (a zero IPTVOS: off).
func (s *Service) SetIPTVOS(c IPTVOS) {
	s.iptvos.mu.Lock()
	s.iptvos.conf, s.iptvos.access, s.iptvos.countries, s.iptvos.refused, s.iptvos.askedAt = c, nil, nil, false, time.Time{}
	s.iptvos.failErr, s.iptvos.failedAt = nil, time.Time{}
	s.iptvos.mu.Unlock()
}

// AllCountries: the pack of every country IPTV OS EPG has (iptvos-epg:all);
// the region packs are in packs.go.
const AllCountries = "all"

// IPTVOSCountry: the country or pack of an IPTV OS EPG source URL (de, uk;
// all, europe, …: IsPack).
func IPTVOSCountry(u string) (string, bool) {
	cc, ok := strings.CutPrefix(u, Scheme)
	return cc, ok && (countryRe.MatchString(cc) || IsPack(cc))
}

// IPTVOSActive: whether the panel runs the EPG module now (no request).
func (s *Service) IPTVOSActive() bool {
	s.iptvos.mu.Lock()
	active := s.iptvos.conf.Active
	s.iptvos.mu.Unlock()
	return active != nil && active()
}

// iptvosAccess: the address. The module is checked first, every time and
// without a request: a module that ended drops the kept address at once. An
// address is asked again after accessKeep (or shortly before it expires);
// IPTV OS's refusal is kept as long.
func (s *Service) iptvosAccess(ctx context.Context) (*Access, error) {
	st := &s.iptvos
	st.mu.Lock()
	c, a, at, refused, failedAt, failErr := st.conf, st.access, st.askedAt, st.refused, st.failedAt, st.failErr
	st.mu.Unlock()
	if c.Resolve == nil || c.Active == nil {
		return nil, ErrIPTVOSOff
	}
	if !c.Active() {
		st.mu.Lock()
		st.access, st.refused, st.countries, st.failErr = nil, false, nil, nil
		st.mu.Unlock()
		return nil, ErrNotEntitled
	}
	fresh := time.Since(at) < accessKeep
	if refused && fresh {
		return nil, ErrNotEntitled
	}
	if a != nil && fresh && time.Until(a.ExpiresAt) > accessMargin {
		return a, nil
	}
	if failErr != nil && time.Since(failedAt) < failBackoff {
		return nil, failErr
	}
	a, err := c.Resolve(ctx)
	if errors.Is(err, ErrNotEntitled) {
		st.mu.Lock()
		st.access, st.refused, st.askedAt, st.countries = nil, true, time.Now(), nil
		st.mu.Unlock()
		return nil, err
	}
	if errors.Is(err, ErrNotLinked) { // the panel's own answer, nothing to wait for: linked again it works at once
		return nil, err
	}
	if err != nil {
		return nil, s.iptvosFailed(err)
	}
	if a == nil || a.Sig == "" || !(strings.HasPrefix(a.Base, "https://") || (c.AllowHTTP && strings.HasPrefix(a.Base, "http://"))) {
		return nil, s.iptvosFailed(ErrIPTVOSOff)
	}
	st.mu.Lock()
	st.access, st.refused, st.askedAt, st.failErr = a, false, time.Now(), nil
	st.mu.Unlock()
	return a, nil
}

func (s *Service) forgetIPTVOSAccess() {
	s.iptvos.mu.Lock()
	s.iptvos.access, s.iptvos.askedAt = nil, time.Time{}
	s.iptvos.mu.Unlock()
}

// iptvosURL: the signed address of one file.
func (s *Service) iptvosURL(ctx context.Context, file string) (string, error) {
	a, err := s.iptvosAccess(ctx)
	if err != nil {
		return "", err
	}
	q := url.Values{"exp": {strconv.FormatInt(a.Exp, 10)}, "sig": {a.Sig}}
	return strings.TrimRight(a.Base, "/") + "/" + file + "?" + q.Encode(), nil
}

// withoutAddress: an error of a request to the signed address, without the
// address (the error is stored with the source and shown).
func withoutAddress(err error) error {
	var ue *url.Error
	if errors.As(err, &ue) && ue.Err != nil {
		return ue.Err
	}
	return err
}

// IPTVOSCountries: the countries IPTV OS EPG has now (kept 10 minutes).
func (s *Service) IPTVOSCountries(ctx context.Context) ([]Country, error) {
	st := &s.iptvos
	if _, err := s.iptvosAccess(ctx); err != nil { // no module: no list, whatever was kept
		return nil, err
	}
	st.mu.Lock()
	if st.countries != nil && time.Since(st.listedAt) < 10*time.Minute {
		c := st.countries
		st.mu.Unlock()
		return c, nil
	}
	st.mu.Unlock()
	u, err := s.iptvosURL(ctx, "index.json")
	if err != nil {
		return nil, err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "IPTVOS-EPG/1.0")
	resp, err := s.noRedirect().Do(req)
	if err != nil {
		return nil, s.iptvosFailed(withoutAddress(err))
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		if resp.StatusCode == http.StatusForbidden { // a signature the Worker no longer takes: ask again next time
			s.forgetIPTVOSAccess()
			return nil, errors.New(downloadFailed + resp.Status)
		}
		return nil, s.iptvosFailed(errors.New(downloadFailed + resp.Status))
	}
	var idx struct {
		Countries map[string]struct {
			Channels   int       `json:"channels"`
			Programmes int       `json:"programmes"`
			Updated    time.Time `json:"updated"`
		} `json:"countries"`
	}
	if err := json.NewDecoder(io.LimitReader(resp.Body, 1<<20)).Decode(&idx); err != nil {
		return nil, s.iptvosFailed(fmt.Errorf("index.json: %w", err))
	}
	out := []Country{}
	for cc, c := range idx.Countries {
		if countryRe.MatchString(cc) {
			out = append(out, Country{Code: cc, Channels: c.Channels, Programmes: c.Programmes, Updated: c.Updated})
		}
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Code < out[j].Code })
	st.mu.Lock()
	st.countries, st.listedAt = out, time.Now()
	st.mu.Unlock()
	return out, nil
}

// resumeIPTVOS: when the module starts (a trial, a purchase, the module moved
// here), the IPTV OS EPG sources that stopped for want of it are due at once
// instead of an hour after their last try. Called with every round (Run).
func (s *Service) resumeIPTVOS(ctx context.Context) {
	active := s.IPTVOSActive()
	s.iptvos.mu.Lock()
	was := s.iptvos.wasActive
	s.iptvos.wasActive = active
	s.iptvos.mu.Unlock()
	if !active || was {
		return
	}
	list, err := s.st.ListEPGSources(ctx)
	if err != nil {
		return
	}
	for _, src := range list {
		if _, ok := IPTVOSCountry(src.URL); ok && src.Enabled && src.LastError != "" {
			_ = s.st.EPGSourceDue(ctx, src.ID)
		}
	}
}
