package xuiimport

import (
	"net"
	"net/url"
	"sort"
	"strconv"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Catalog sections the importer writes, in order.
var CatalogSections = []string{SecCategories, SecProviders, SecEPG, SecLive, SecMovies, SecSeries, SecBouquets, SecPackages, SecResellers, SecLines}

// CatalogParts are what an operator can import on its own (Options.Parts).
var CatalogParts = []string{SecLive, SecMovies, SecSeries, SecPackages, SecResellers, SecLines}

// Options are the operator's choices for an import.
type Options struct {
	// EngineServers maps an XUI server id to a 2.0 stream server
	// (engine_servers.id; 0 or missing: none): a channel's XUI server tree
	// becomes its stream server list there.
	EngineServers map[int]int
	// Only imports part of the channels: "" (all), StartAlwaysOn (those always on
	// in XUI) or StartOnDemand (those on demand in XUI). A later run takes the rest
	// and adds them to their bouquets.
	Only string
	// AlwaysOnDemand: channels always on in XUI start on demand here; without
	// it they are Live.
	AlwaysOnDemand bool
	// IDs: store.XUIIDsKeepFree (default), store.XUIIDsKeepAll or store.XUIIDsNew.
	IDs string
	// Parts: of CatalogParts, what this run imports (empty: all). Categories
	// and bouquets come along with each part.
	Parts []string
	// VODMode: how new movie and series libraries play, "direct" (default) or "relay".
	VODMode string
	// Seal encrypts a provider's playlist URL (the panel's secret key).
	Seal func(string) string
	// SealPassword keeps a line's password for its playlist links (guard.SealPassword).
	SealPassword func(string) string
}

// XUI's start modes, the channel filters of Options.Only.
const (
	StartOnDemand = "on_demand"
	StartAlwaysOn = "always_on"
)

// Source names the XUI panel a backup comes from: its main server. Two
// backups of one panel share it, so a second run skips what the first imported.
func Source(p *Panel) string {
	ids := make([]string, 0, 1)
	for _, s := range p.Servers {
		if s.Main {
			for _, id := range []string{s.IP, s.Domain, s.Name} { // the first one it has
				if id = strings.ToLower(strings.TrimSpace(id)); id != "" {
					ids = append(ids, id)
					break
				}
			}
		}
	}
	sort.Strings(ids)
	if len(ids) == 0 {
		return p.Schema
	}
	return p.Schema + ":" + ids[0]
}

// ProviderURL is the M3U playlist of an XUI provider (an Xtream account).
func ProviderURL(pr Provider) string {
	scheme := "http"
	if pr.SSL {
		scheme = "https"
	}
	host := strings.TrimSpace(pr.Host)
	if pr.Port > 0 {
		host = net.JoinHostPort(strings.Trim(host, "[]"), strconv.Itoa(pr.Port))
	}
	output := "ts"
	if pr.HLS {
		output = "m3u8"
	}
	q := url.Values{}
	q.Set("username", pr.Username)
	q.Set("password", pr.Password)
	q.Set("type", "m3u_plus")
	q.Set("output", output)
	return (&url.URL{Scheme: scheme, Host: host, Path: "/get.php", RawQuery: q.Encode()}).String()
}

// hostKey is host:port of a URL (default port filled in), lower case.
func hostKey(raw string) string {
	u, err := url.Parse(raw)
	if err != nil || u.Host == "" {
		return ""
	}
	port := u.Port()
	if port == "" {
		switch strings.ToLower(u.Scheme) {
		case "https":
			port = "443"
		default:
			port = "80"
		}
	}
	return strings.ToLower(net.JoinHostPort(u.Hostname(), port))
}

// providerOf finds the provider a source URL comes from: same host and port,
// and the account's user name in the path (an Xtream stream URL).
func providerOf(provs []Provider, src string) int {
	k := hostKey(src)
	if k == "" {
		return 0
	}
	u, _ := url.Parse(src)
	for _, pr := range provs {
		if pr.Host == "" || pr.Username == "" || hostKey(ProviderURL(pr)) != k {
			continue
		}
		for _, part := range strings.Split(u.Path, "/") {
			if part == pr.Username {
				return pr.ID
			}
		}
	}
	return 0
}

// Catalog turns the catalog of p into what store.ImportXUICatalog writes:
// the same records Analyze counts as ready or partial.
func Catalog(p *Panel, opt Options) store.XUICatalog {
	part := map[string]bool{}
	for _, x := range opt.Parts {
		part[x] = true
	}
	if len(part) == 0 {
		for _, x := range CatalogParts {
			part[x] = true
		}
	}
	c := store.XUICatalog{Source: Source(p), IDs: opt.IDs, VODMode: opt.VODMode}
	c.Sections = append(c.Sections, SecCategories)
	if part[SecLive] {
		c.Sections = append(c.Sections, SecProviders, SecEPG, SecLive)
	}
	for _, x := range []string{SecMovies, SecSeries} {
		if part[x] {
			c.Sections = append(c.Sections, x)
		}
	}
	c.Sections = append(c.Sections, SecBouquets)
	for _, x := range []string{SecPackages, SecResellers, SecLines} {
		if part[x] {
			c.Sections = append(c.Sections, x)
		}
	}
	if part[SecPackages] {
		c.Packages = packages(p)
	}
	if part[SecResellers] {
		c.Resellers = resellers(p)
		c.ResellerGroups = groupsOf(p, c.Resellers)
	}
	if part[SecLines] {
		c.Lines = lines(p, opt.SealPassword)
		skips, _ := lineMoves(p)
		for _, l := range p.Lines {
			c.LineIDs = append(c.LineIDs, int64(l.ID))
			if code, ok := skips[l.ID]; ok {
				// the report names them (the analysis counts them)
				c.Skipped = append(c.Skipped, store.XUIReportItem{Section: SecLines, What: strings.TrimPrefix(code, "lines."), XUIID: int64(l.ID), Name: l.Username})
			}
		}
	}
	catPart := map[string]string{"live": SecLive, "vod": SecMovies, "series": SecSeries}

	for _, cat := range p.Categories {
		if typ := categoryType(cat.Type); typ != "" && part[catPart[typ]] {
			c.Categories = append(c.Categories, store.XUICategory{
				XUIID: cat.ID, Name: name(cat.Name, "XUI category", cat.ID), Type: typ, Order: cat.Order, Adult: cat.Adult,
			})
		}
	}

	var provs []Provider
	for _, pr := range p.Providers {
		if !part[SecLive] || pr.Host == "" || pr.Username == "" {
			continue
		}
		provs = append(provs, pr)
		u := ProviderURL(pr)
		sealed := u
		if opt.Seal != nil {
			sealed = opt.Seal(u)
		}
		c.Providers = append(c.Providers, store.XUIProvider{
			XUIID: pr.ID, Name: name(pr.Name, "XUI provider", pr.ID), URLEnc: sealed, Host: hostOnly(u), Enabled: pr.Enabled,
			Notes: "Imported from XUI (provider " + strconv.Itoa(pr.ID) + "). Set its connection limit.",
		})
	}

	for _, e := range p.EPGs {
		if !part[SecLive] {
			break
		}
		if !strings.HasPrefix(e.URL, "http://") && !strings.HasPrefix(e.URL, "https://") {
			continue
		}
		c.EPGSources = append(c.EPGSources, store.XUIEPGSource{XUIID: e.ID, Name: name(e.Name, "XUI EPG", e.ID), URL: e.URL, Offset: e.Offset})
	}

	onDemand := onDemandStreams(p)
	opts := streamOptions(p)
	xuiServers := map[int]Server{}
	for _, sv := range p.Servers {
		xuiServers[sv.ID] = sv
	}
	rowsOf := map[int][]StreamServer{}
	for _, ss := range p.StreamServers {
		rowsOf[ss.StreamID] = append(rowsOf[ss.StreamID], ss)
	}

	moved := map[int]bool{}
	for _, s := range p.Streams {
		if s.Type != TypeLive && s.Type != TypeRadio {
			continue
		}
		ls := settingsOf(&s, opts[s.ID])
		ch := store.XUIChannel{
			XUIID: int64(s.ID), Name: name(s.Name, "Channel", s.ID), Categories: s.CategoryIDs, Order: s.Order,
			Logo: s.Icon, EPGID: s.EPGChannelID, EPGOffset: s.EPGOffset, ArchiveDays: min(s.ArchiveDays, MaxArchiveDays),
			UserAgent: ls.UA, Referer: ls.Referer, Headers: ls.Headers, Restart: ls.Restart, Notes: s.Notes,
			Options: &ls.Options,
		}
		for _, src := range s.Sources {
			if store.ValidSourceURL(src) {
				ch.Sources = append(ch.Sources, src)
				ch.ProviderIDs = append(ch.ProviderIDs, providerOf(provs, src))
			}
		}
		if len(ch.Sources) == 0 {
			continue
		}
		c.MaxChannelID = max(c.MaxChannelID, ch.XUIID)
		if !part[SecLive] {
			continue
		}
		if od := onDemand[s.ID]; opt.Only == StartAlwaysOn && od || opt.Only == StartOnDemand && !od {
			continue
		}
		ls.Options.KeepRunning = !onDemand[s.ID] && !opt.AlwaysOnDemand && !ls.Options.DirectStream
		if ch.ArchiveDays > 0 && s.ArchiveServerID > 0 {
			if ts := opt.EngineServers[s.ArchiveServerID]; ts > 0 {
				ch.TimeshiftServer = ts
			} else {
				// XUI's catch-up server is mapped to no stream server: the engine picks one
				ls.Unmapped = append(ls.Unmapped, field{codeArchiveServer, serverName(xuiServers, s.ArchiveServerID)})
			}
		}
		if ch.Tree = serverTree(s.ID, rowsOf[s.ID], xuiServers, opt.EngineServers); ch.Tree != nil {
			for _, sv := range ch.Tree.Servers {
				switch {
				case sv.Level == 0:
					ls.Unmapped = append(ls.Unmapped, field{"server_tree_unresolved", sv.Name})
				case sv.Level > MaxTreeLevels:
					ls.Unmapped = append(ls.Unmapped, field{"server_tree_deep", sv.Name + " (" + strconv.Itoa(sv.Level) + ")"})
				}
			}
		}
		for _, f := range ls.Unmapped {
			c.Unmapped = append(c.Unmapped, store.XUIReportItem{Section: SecLive, What: f.code, XUIID: ch.XUIID, Name: ch.Name, Detail: f.detail})
		}
		moved[s.ID] = true
		c.Channels = append(c.Channels, ch)
	}

	streams := make(map[int]*Stream, len(p.Streams))
	for i := range p.Streams {
		streams[p.Streams[i].ID] = &p.Streams[i]
	}
	for _, wf := range p.WatchFolders {
		sec := SecMovies
		if wf.Type == "series" {
			sec = SecSeries
		}
		if !part[sec] {
			continue
		}
		d := serverName(xuiServers, wf.ServerID)
		if n, ok := opt.EngineServers[wf.ServerID]; ok && n > 0 {
			d += " → stream server " + strconv.Itoa(n)
		}
		if !wf.Active {
			d += ", inactive"
		}
		c.Unmapped = append(c.Unmapped, store.XUIReportItem{Section: sec, What: "watch_folder", XUIID: int64(wf.ID), Name: wf.Directory, Detail: d})
	}
	if part[SecMovies] {
		for _, s := range p.Streams {
			if s.Type != TypeMovie {
				continue
			}
			if t, ok := movieTitle(s); ok {
				c.Movies = append(c.Movies, t)
			}
		}
	}
	if part[SecSeries] {
		eps := map[int][]Episode{}
		for _, e := range p.Episodes {
			eps[e.SeriesID] = append(eps[e.SeriesID], e)
		}
		for _, se := range p.Series {
			if t, ok := seriesTitle(se, eps[se.ID], streams); ok {
				c.Series = append(c.Series, t)
			}
		}
	}

	for _, b := range p.Bouquets {
		bq := store.XUIBouquet{XUIID: b.ID, Name: name(b.Name, "XUI bouquet", b.ID), Order: b.Order}
		if part[SecMovies] {
			bq.Movies = int64s(b.Movies)
		}
		if part[SecSeries] {
			bq.Series = int64s(b.Series)
		}
		seen := map[int]bool{}
		for _, ids := range [][]int{b.Channels, b.Radios} {
			for _, id := range ids {
				if moved[id] && !seen[id] {
					seen[id] = true
					bq.Channels = append(bq.Channels, int64(id))
				}
			}
		}
		c.Bouquets = append(c.Bouquets, bq)
	}
	return c
}

// MaxTreeLevels is how deep a channel's server tree may be here (K-219: a
// parent pin reaches level 4).
const MaxTreeLevels = 4

// serverName is an XUI server's name for the report.
func serverName(servers map[int]Server, id int) string {
	if s, ok := servers[id]; ok && s.Name != "" {
		return s.Name
	}
	return "Server " + strconv.Itoa(id)
}

// name is s trimmed and at most 100 characters (the panel's limit for names),
// or "<fallback> <id>" when empty.
func name(s, fallback string, id int) string {
	s = strings.Join(strings.Fields(s), " ")
	if r := []rune(s); len(r) > 100 {
		s = strings.TrimSpace(string(r[:100]))
	}
	if s == "" {
		return fallback + " " + strconv.Itoa(id)
	}
	return s
}

// hostOnly is scheme://host[:port] of a URL (no credentials).
func hostOnly(raw string) string {
	u, err := url.Parse(raw)
	if err != nil {
		return ""
	}
	return u.Scheme + "://" + u.Host
}

func int64s(s []int) []int64 {
	out := make([]int64, len(s))
	for i, v := range s {
		out[i] = int64(v)
	}
	return out
}

// onDemandStreams: the XUI streams that start on demand in XUI, on every
// server that carries them (a stream on no server counts as on demand;
// missing from the map: always on somewhere).
func onDemandStreams(p *Panel) map[int]bool {
	always := map[int]bool{}
	for _, ss := range p.StreamServers {
		if !ss.OnDemand {
			always[ss.StreamID] = true
		}
	}
	out := map[int]bool{}
	for _, s := range p.Streams {
		if !always[s.ID] {
			out[s.ID] = true
		}
	}
	return out
}
