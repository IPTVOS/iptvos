package streamlink

// Which viewers a stream server prefers: the operator names countries (ISO
// codes) and providers (network numbers, ASN, as GeoIP gives them) per
// server, and how strict that is:
//
//   - prefer: viewers from there go to it while it can take them, others
//     only when no better server can;
//   - only: it takes only viewers from there.
//
// Among the servers that can take a viewer now, those whose rule names the
// viewer's provider come first, then those whose rule names the country,
// then the servers without a rule, then the "prefer" servers of others.
// Within a group the distribution decides as without rules; the next group
// is for when every server of the one before is full.
//
// A viewer whose country or network is unknown (a private address) matches
// no rule. While the GeoIP database a rule needs is not loaded, nobody can
// be told to match it: an "only" server then comes last instead of taking
// nobody, so a missing download locks no one out.
//
// What was recorded (catch-up, Minute Delay) plays from the server that
// holds it whatever its rule; the rules only order servers that hold the
// same. Staff previews have no rules.
//
// A line can name the server its viewers go to first (store/linedelivery.go).
// It comes before all of the above, but only among the servers that can take
// the viewer now: it carries the channel or the title, is not away, drained
// or over its bandwidth, has a place left, and its own rule does not keep the
// viewer out. Otherwise the choice is as without it; a line's wish never
// starts a channel on a server or leaves a viewer without one.

import (
	"context"
	"errors"
	"math"
	"net/http"
	"net/netip"
	"slices"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/seed"
)

// Modes of Server.PreferMode ("": everybody).
const (
	PreferFirst = "prefer"
	PreferOnly  = "only"
)

// maxPreferASNs is how many networks one server's rule names at most.
const maxPreferASNs = 50

// The groups a server falls in for a viewer, in the order they are asked.
const (
	rankNetwork = iota // its rule names the viewer's network
	rankCountry        // … or country
	rankAny            // no rule
	rankOthers         // it prefers other viewers
	rankUnknown        // it takes only some viewers, and GeoIP cannot tell which
	rankNever          // it takes only other viewers
)

// viewerPlace is where a viewer comes from, as the rules see it.
type viewerPlace struct {
	country  string
	asn      int64
	noC, noN bool   // the country, the network database is not loaded
	free     bool   // the rules do not count: a staff preview, or only one server will do
	want     uint32 // the server the viewer's line prefers (0: none)
}

// geoReady tells which GeoIP databases can answer.
func (e *Engine) geoReady() (country, network bool) {
	if e.o.GeoReady != nil {
		return e.o.GeoReady()
	}
	return e.o.Country != nil, e.o.ASN != nil
}

// placeOfViewer looks a viewer up for the servers' rules; country is the one
// viewerOf found. The network is looked up only when a rule names one (e.mu
// held).
func (e *Engine) placeOfViewer(line int64, country string, ip netip.Addr) viewerPlace {
	p := viewerPlace{country: country, free: line == PreviewLine, want: e.snapshot[line].prefer}
	rules, networks := false, false
	for _, s := range e.servers {
		rules = rules || s.PreferMode != ""
		networks = networks || s.PreferMode != "" && len(s.PreferASNs) > 0
	}
	if p.free || !rules {
		return p
	}
	c, n := e.geoReady()
	p.noC, p.noN = !c, !n
	if networks && n && e.o.ASN != nil {
		p.asn, _ = e.o.ASN(ip.String())
	}
	return p
}

// rank is the group of server s for the viewer.
func (p viewerPlace) rank(s Server) int {
	switch {
	case p.free || s.PreferMode == "":
		return rankAny
	case p.asn > 0 && slices.Contains(s.PreferASNs, p.asn):
		return rankNetwork
	case p.country != "" && slices.Contains(s.PreferCountries, p.country):
		return rankCountry
	case s.PreferMode != PreferOnly:
		return rankOthers
	case p.noC && len(s.PreferCountries) > 0 || p.noN && len(s.PreferASNs) > 0:
		return rankUnknown
	}
	return rankNever
}

// takes: the rule of server id lets the viewer in (e.mu held).
func (e *Engine) takes(id uint32, p viewerPlace) bool { return p.rank(e.servers[id]) != rankNever }

// pickServer picks the server of a new viewer of ch among targets: group by
// group, in each by the distribution (e.mu held). Without a rule among
// them this is seed.Pick with the channel's cursor.
func (e *Engine) pickServer(d seed.Distribution, targets []seed.Target, ch uint64, p viewerPlace) (uint32, bool) {
	var groups [rankNever][]seed.Target
	ruled := false
	for _, t := range targets {
		s := e.servers[uint32(lbNum(t.ID))]
		if p.want != 0 && uint32(lbNum(t.ID)) == p.want && p.rank(s) != rankNever {
			// the line's server, when it has a place; the channel's turn stays as it is
			if _, ok := seed.Pick(d, []seed.Target{t}, &seed.Cursor{}); ok {
				return p.want, true
			}
		}
		ruled = ruled || !p.free && s.PreferMode != ""
		if r := p.rank(s); r < rankNever {
			groups[r] = append(groups[r], t)
		}
	}
	for _, g := range groups {
		if len(g) == 0 {
			continue
		}
		if pick, ok := seed.Pick(d, g, e.cursorOf(ch, g, ruled)); ok {
			return uint32(lbNum(pick)), true
		}
	}
	return 0, false
}

// groupKey names a group of servers of a channel.
type groupKey struct {
	ch      uint64
	servers string
}

// cursorOf is the distribution's state of a channel, with rules one per
// group of its servers: viewers of one country do not disturb the turn of
// the others (e.mu held).
func (e *Engine) cursorOf(ch uint64, g []seed.Target, ruled bool) *seed.Cursor {
	if !ruled {
		cur := e.cursors[ch]
		if cur == nil {
			cur = &seed.Cursor{}
			e.cursors[ch] = cur
		}
		return cur
	}
	ids := make([]string, len(g))
	for i, t := range g {
		ids[i] = t.ID
	}
	k := groupKey{ch, strings.Join(ids, ",")}
	cur := e.groupCursors[k]
	if cur == nil {
		if e.groupCursors == nil || len(e.groupCursors) >= maxGroupCursors {
			e.groupCursors = map[groupKey]*seed.Cursor{}
		}
		cur = &seed.Cursor{}
		e.groupCursors[k] = cur
	}
	return cur
}

// maxGroupCursors bounds the groups' states; past it the turns start again.
const maxGroupCursors = 100_000

// ---- the setting -------------------------------------------------------------

// preferIn is the body of PUT …/servers/{id}/prefer.
type preferIn struct {
	Mode      string   `json:"mode"`
	Countries []string `json:"countries"`
	ASNs      []int64  `json:"asns"`
}

// check normalises the rule: a mode needs a country or a network; everybody
// has neither.
func (in *preferIn) check() error {
	if in.Mode == "" {
		in.Countries, in.ASNs = []string{}, []int64{}
		return nil
	}
	if in.Mode != PreferFirst && in.Mode != PreferOnly {
		return errBadServer
	}
	c, err := normCountries(in.Countries)
	if err != nil {
		return errBadServer
	}
	asns := []int64{}
	for _, n := range in.ASNs {
		if n <= 0 || n > math.MaxUint32 {
			return errBadServer
		}
		if !slices.Contains(asns, n) {
			asns = append(asns, n)
		}
	}
	if len(asns) > maxPreferASNs || len(c)+len(asns) == 0 {
		return errBadServer
	}
	in.Countries, in.ASNs = c, asns
	return nil
}

var errProxyPrefers = errors.New("streamlink: a proxy server has no viewers of its own")

// setPrefer keeps which viewers a stream server prefers.
func (d db) setPrefer(ctx context.Context, id uint32, in preferIn) error {
	s, err := d.server(ctx, id)
	if err != nil {
		return err
	}
	if s.Role == RoleProxy {
		return errProxyPrefers
	}
	tag, err := d.pool.Exec(ctx, `UPDATE engine_servers SET prefer_mode = $2, prefer_countries = $3, prefer_asns = $4
		WHERE id = $1 AND status <> 'cancelled'`, int32(id), in.Mode, in.Countries, in.ASNs)
	if err == nil && tag.RowsAffected() == 0 {
		return errNotFound
	}
	return err
}

func (a api) prefer(w http.ResponseWriter, r *http.Request) {
	id, err := serverID(r)
	if err != nil {
		a.fail(w, r, err)
		return
	}
	var in preferIn
	if err := decode(r, &in); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := in.check(); err != nil {
		a.fail(w, r, err)
		return
	}
	if err := a.e.d.setPrefer(r.Context(), id, in); err != nil {
		if errors.Is(err, errProxyPrefers) {
			err = errBadServer
		}
		a.fail(w, r, err)
		return
	}
	_ = a.e.refresh(r.Context())
	w.WriteHeader(http.StatusNoContent)
}
