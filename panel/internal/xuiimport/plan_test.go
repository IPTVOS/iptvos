package xuiimport

import (
	"fmt"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func TestCatalog(t *testing.T) {
	p := loadFixture(t)
	c := Catalog(p, Options{Seal: func(s string) string { return "sealed:" + s }})

	if c.Source != "xui.one:192.0.2.10" {
		t.Fatalf("source %q", c.Source)
	}
	// every category of a known type (radio is live, movie is vod)
	var cats []string
	for _, x := range c.Categories {
		cats = append(cats, x.Name+"/"+x.Type)
	}
	if strings.Join(cats, ",") != "News/live,Films/vod,Shows/series,Radio/live,Kids/vod,news/live" {
		t.Fatalf("categories %v", cats)
	}
	// the complete provider only, its URL sealed, no credentials in the host
	if len(c.Providers) != 1 || c.Providers[0].Host != "https://up.example.com:443" ||
		c.Providers[0].URLEnc != "sealed:https://up.example.com:443/get.php?output=ts&password=p&type=m3u_plus&username=u" {
		t.Fatalf("providers %+v", c.Providers)
	}
	if len(c.EPGSources) != 1 || c.EPGSources[0].URL != "https://epg.example.com/guide.xml.gz" {
		t.Fatalf("epg %+v", c.EPGSources)
	}
	// the channels the analysis counts as moving: 1, 2 and the radio 5 (not 3: file:, not 4: created)
	if len(c.Channels) != 3 {
		t.Fatalf("%d channels", len(c.Channels))
	}
	a, b, r := c.Channels[0], c.Channels[1], c.Channels[2]
	if a.XUIID != 1 || len(a.Sources) != 2 || a.ProviderIDs[0] != 1 || a.ProviderIDs[1] != 0 || a.UserAgent != "Agent/1.0" {
		t.Fatalf("channel 1 %+v", a)
	}
	if b.XUIID != 2 || b.ArchiveDays != MaxArchiveDays {
		t.Fatalf("channel 2 %+v", b)
	}
	if r.XUIID != 5 || len(r.Categories) != 1 || r.Categories[0] != 4 {
		t.Fatalf("radio %+v", r)
	}
	// bouquet 1: its channels and radio that move; bouquet 2 holds only a movie
	if len(c.Bouquets) != 2 || len(c.Bouquets[0].Channels) != 3 || c.Bouquets[0].Channels[2] != 5 || len(c.Bouquets[1].Channels) != 0 {
		t.Fatalf("bouquets %+v", c.Bouquets)
	}

	// the numbers agree with the analysis
	an := Analyze(p, fixedNow)
	for _, s := range an.Sections {
		var got int
		switch s.Key {
		case SecLive:
			got = len(c.Channels)
		case SecProviders:
			got = len(c.Providers)
		case SecEPG:
			got = len(c.EPGSources)
		case SecMovies:
			got = len(c.Movies)
		case SecSeries:
			got = len(c.Series)
		default:
			continue
		}
		if got != s.Ready+s.Partial {
			t.Errorf("%s: %d in the catalog, %d ready or partial in the analysis", s.Key, got, s.Ready+s.Partial)
		}
	}
	if len(an.Servers) != 2 || an.Servers[0].Channels != 1 || !an.Servers[0].Main || an.Servers[1].Channels != 1 ||
		an.Servers[0].AlwaysOn != 0 || an.Servers[1].AlwaysOn != 1 || an.LiveAlwaysOn != 1 || an.LiveOnDemand != 2 {
		t.Fatalf("servers %+v, always on %d, on demand %d", an.Servers, an.LiveAlwaysOn, an.LiveOnDemand)
	}

	// movies with a URL (not 12: a file on the XUI server), their metadata
	if len(c.Movies) != 2 {
		t.Fatalf("%d movies", len(c.Movies))
	}
	ma, mb := c.Movies[0], c.Movies[1]
	if ma.XUIID != 10 || ma.Title.Title != "Movie A" || ma.Title.TMDB != 1 || ma.Title.Overview != "x" || ma.Title.Container != "mkv" ||
		ma.Title.URL != "https://up.example.com/movie/u/p/10.mkv" || len(ma.Categories) != 1 || ma.Categories[0] != 2 {
		t.Fatalf("movie A %+v", ma)
	}
	if mb.XUIID != 11 || len(mb.Categories) != 2 {
		t.Fatalf("movie B %+v", mb)
	}
	// series 1 with its one episode that has a URL; 2 (only a file) and 3 (none) stay
	if len(c.Series) != 1 || c.Series[0].XUIID != 1 || c.Series[0].Title.TMDB != 5 || len(c.Series[0].Title.Episodes) != 1 ||
		len(c.Series[0].EpisodeIDs) != 1 || c.Series[0].EpisodeIDs[0] != 20 || c.Series[0].Title.Episodes[0].Season != 1 {
		t.Fatalf("series %+v", c.Series)
	}
	if strings.Join(c.Sections, ",") != "categories,providers,epg,live,movies,series,bouquets,packages,resellers,lines" {
		t.Fatalf("sections %v", c.Sections)
	}
	// the official package (a month is 30 days) and the trial one; the add-on stays
	if len(c.Packages) != 2 || c.Packages[0].Name != "Month" || c.Packages[0].DurationDays != 30 || c.Packages[0].Trial ||
		len(c.Packages[0].Bouquets) != 1 || !c.Packages[1].Trial || c.Packages[1].TrialHours != 24 {
		t.Fatalf("packages %+v", c.Packages)
	}
	// lines: not the second line1 and not the one without a password
	var got []string
	for _, l := range c.Lines {
		got = append(got, l.Username+"/"+l.Kind+"/"+l.Status)
	}
	if strings.Join(got, ",") != "line1/line/active,line2/line/active,magline/mag/active,e2line/line/disabled" {
		t.Fatalf("lines %v", got)
	}
	l1, mag := c.Lines[0], c.Lines[2]
	if !l1.ResellerLine || l1.Password != "pass1" || l1.PasswordEnc != "" || l1.ExpDate == nil || len(l1.Bouquets) != 1 || l1.PackageXUIID != 0 ||
		l1.AdminNotes != "Imported from XUI (line 1)." || l1.Notes != "" {
		t.Fatalf("line1 %+v", l1)
	}
	if mag.MAC != "00:1A:79:00:00:01" || c.Lines[1].ResellerLine {
		t.Fatalf("mag %+v / line2 %+v", mag, c.Lines[1])
	}

	// movies only: their categories, no channels, providers or guides
	c = Catalog(p, Options{Parts: []string{SecMovies}})
	cats = nil
	for _, x := range c.Categories {
		cats = append(cats, x.Name)
	}
	if strings.Join(cats, ",") != "Films,Kids" || len(c.Channels) != 0 || len(c.Providers) != 0 || len(c.EPGSources) != 0 ||
		len(c.Series) != 0 || len(c.Movies) != 2 || c.MaxChannelID != 5 || len(c.Bouquets[1].Movies) == 0 || len(c.Bouquets[0].Series) != 0 ||
		strings.Join(c.Sections, ",") != "categories,movies,bouquets" {
		t.Fatalf("movies only %v %+v", cats, c)
	}

	// only the channels always on in XUI (2); bouquets keep only those
	c = Catalog(p, Options{Only: StartAlwaysOn, IDs: "new"})
	if len(c.Channels) != 1 || c.Channels[0].XUIID != 2 || c.IDs != "new" ||
		len(c.Bouquets[0].Channels) != 1 || c.Bouquets[0].Channels[0] != 2 {
		t.Fatalf("always-on only %+v %+v", c.Channels, c.Bouquets)
	}
	// the others (1 and the radio 5)
	c = Catalog(p, Options{Only: StartOnDemand})
	if len(c.Channels) != 2 || c.Channels[0].XUIID != 1 || c.Channels[1].XUIID != 5 {
		t.Fatalf("on-demand only %+v", c.Channels)
	}
}

func TestProviderOf(t *testing.T) {
	provs := []Provider{
		{ID: 1, Host: "up.example.com", Port: 80, Username: "alice"},
		{ID: 2, Host: "up.example.com", Port: 8080, Username: "bob", SSL: false},
	}
	for src, want := range map[string]int{
		"http://up.example.com/live/alice/pw/1.ts":    1,
		"http://UP.example.com:80/alice/pw/1":         1,
		"http://up.example.com:8080/live/bob/pw/2.ts": 2,
		"http://up.example.com:8080/live/alice/pw/2":  0, // alice is not on 8080
		"https://up.example.com/live/alice/pw/1.ts":   0, // 443
		"http://other.example.com/live/alice/pw/1.ts": 0,
		"http://up.example.com/live/alicex/pw/1.ts":   0,
	} {
		if got := providerOf(provs, src); got != want {
			t.Errorf("%s: provider %d, want %d", src, got, want)
		}
	}
	if u := ProviderURL(Provider{Host: "2001:db8::1", Port: 25461, Username: "u", Password: "p&q", HLS: true}); u != "http://[2001:db8::1]:25461/get.php?output=m3u8&password=p%26q&type=m3u_plus&username=u" {
		t.Fatalf("url %s", u)
	}
}

func TestLinesAndPackages(t *testing.T) {
	p := &Panel{
		Bouquets: []Bouquet{{ID: 1, Name: "Full"}},
		Packages: []Package{
			{ID: 1, Name: "Both", Official: true, Trial: true, OfficialDuration: 1, OfficialUnit: "years", TrialDuration: 2, TrialUnit: "days", OfficialCredits: 2.6},
			{ID: 2, Name: "Trial only", Trial: true, TrialDuration: 48, TrialUnit: "hours"},
		},
		Lines: []Line{
			{ID: 1, Username: "a", Password: "pass/word", Bouquets: []int{1}}, // the panel refuses / in a password
			{ID: 3, Username: "c", Password: "secret", Bouquets: []int{5}},    // no such bouquet
			{ID: 2, Username: "b", Password: "secret", Bouquets: []int{1}, AllowedIPs: []string{"192.0.2.1", "not an ip", "198.51.100.0/24"}, ASNumber: "AS64500",
				Restreamer: true, AdminEnabled: true, Enabled: true},
			{ID: 4, Username: "d", Password: "secret", Bouquets: []int{1}, MAG: true},                         // MAG without a box
			{ID: 5, Username: "e", Password: "secret", Bouquets: []int{1}, AllowedIPs: []string{"not an ip"}}, // every rule invalid
			{ID: 6, Username: "f", Password: "secret", Bouquets: []int{1}},                                    // box with the MAC of line 7's
			{ID: 7, Username: "g", Password: "secret", Bouquets: []int{1}, AdminEnabled: true, Enabled: true}, // its box
			{ID: 8, Username: "c", Password: "secret", Bouquets: []int{1}, AdminEnabled: true, Enabled: true}, // the name of a line that did not move
		},
		MagDevices: []MagDevice{{LineID: 1, MAC: "00:1A:79:00:00:07"}, {LineID: 7, MAC: "00:1a:79:00:00:07"}, {LineID: 6, MAC: "001A79000007"}, {LineID: 2, MAC: "00:1A:79:00:00:02"}},
	}
	pk := packages(p)
	if len(pk) != 3 || pk[0].DurationDays != 365 || pk[0].Credits != 26 || // 2.6 credits pk[1].Name != "Both Trial" || pk[1].TrialHours != 48 ||
		pk[2].Name != "Trial only" || pk[2].TrialHours != 48 || !pk[2].Trial {
		t.Fatalf("%+v", pk)
	}
	skips, _ := lineMoves(p)
	want := map[int]string{1: "lines.bad_login", 3: "lines.no_bouquets", 4: "lines.mag_no_box", 5: "lines.rules_invalid", 6: "lines.mag_no_box"}
	if fmt.Sprint(skips) != fmt.Sprint(want) {
		t.Fatalf("skips %v", skips)
	}
	// the catalog names the lines left out, and knows every line of the backup
	c := Catalog(p, Options{Parts: []string{SecLines}, SealPassword: func(s string) string { return "sealed" }})
	var skipped []string
	for _, it := range c.Skipped {
		skipped = append(skipped, fmt.Sprintf("%d:%s:%s", it.XUIID, it.What, it.Name))
	}
	if len(c.LineIDs) != 8 || strings.Join(skipped, " ") != "1:bad_login:a 3:no_bouquets:c 4:mag_no_box:d 5:rules_invalid:e 6:mag_no_box:f" {
		t.Fatalf("line ids %v, skipped %v", c.LineIDs, skipped)
	}
	ls := lines(p, func(s string) string { return "sealed" })
	if len(ls) != 3 || ls[1].Kind != "mag" || ls[1].MAC != "00:1A:79:00:00:07" || ls[2].Username != "c" {
		t.Fatalf("%+v", ls)
	}
	if _, n := notes(Line{ID: 9, AdminNotes: strings.Repeat("é", 3000)}, store.XUILine{RulesDropped: true}); len([]rune(n)) != 2000 || !strings.HasSuffix(n, "were left out.") {
		t.Fatalf("long admin notes: %d runes", len([]rune(n)))
	}
	// the reseller's notes and the contact stay the line's notes; XUI's admin notes go to the admin notes
	if n, a := notes(Line{ID: 3, AdminNotes: " owes 10 ", ResellerNotes: "shop A", Contact: "via chat"}, store.XUILine{}); n != "shop A\nContact: via chat" || a != "owes 10\nImported from XUI (line 3)." {
		t.Fatalf("notes %q / %q", n, a)
	}
	if n, _ := notes(Line{ID: 4, ResellerNotes: strings.Repeat("ü", 2500)}, store.XUILine{}); len([]rune(n)) != 2000 || !utf8.ValidString(n) {
		t.Fatalf("long notes: %d runes", len([]rune(n)))
	}
	if ls[0].Kind != "restream" || ls[0].MAC != "" { // a restream line with a box stays a restream line
		t.Fatalf("restream %+v", ls[0])
	}
	if !strings.HasSuffix(ls[0].AdminNotes, "were left out.") {
		t.Fatalf("admin notes %q", ls[0].AdminNotes)
	}
	if len(ls) != 3 || ls[0].Username != "b" || ls[0].Kind != "restream" || ls[0].PasswordEnc != "sealed" || ls[0].ISPASN != 64500 ||
		strings.Join(ls[0].AllowedIPs, ",") != "192.0.2.1,198.51.100.0/24" || !ls[0].RulesDropped || ls[0].Status != "active" {
		t.Fatalf("%+v", ls)
	}
}

func TestMovieTitle(t *testing.T) {
	// numbers as text, a backdrop list, a duration in seconds, a bad image link
	s := Stream{ID: 7, Type: TypeMovie, Name: " A\tmovie ", Sources: []string{"http://vod.example.com/7.mp4"},
		Properties: `{"tmdb_id":"42","rating":"7.5","backdrop_path":["","https://img.example.com/b.jpg"],"duration_secs":5400,
			"movie_image":"javascript:x","genre":"Action, Drama / Comedy","release_date":"2020-05-01","o_name":"Original"}`}
	x, ok := movieTitle(s)
	m := x.Title
	if !ok || m.Title != "A movie" || m.TMDB != 42 || m.Rating != 7.5 || m.Backdrop != "https://img.example.com/b.jpg" ||
		m.Runtime != 90 || m.Poster != "" || strings.Join(m.Genres, "|") != "Action|Drama|Comedy" || m.Year != 2020 ||
		m.OriginalTitle != "Original" {
		t.Fatalf("%+v", m)
	}
	if _, ok := movieTitle(Stream{ID: 8, Sources: []string{"s:1:/home/xui/a.mp4"}}); ok {
		t.Fatal("a file on the XUI server moved")
	}
	if x, _ := movieTitle(Stream{ID: 9, Sources: []string{"http://vod.example.com/9.mp4"}, Properties: "not json"}); x.Title.Title != "Movie 9" {
		t.Fatalf("%+v", x.Title)
	}
	if firstOf(`["https://img.example.com/a.jpg"]`) != "https://img.example.com/a.jpg" || firstOf("[]") != "" {
		t.Fatal("firstOf")
	}
}

func TestResellers(t *testing.T) {
	p := loadFixture(t)
	c := Catalog(p, Options{Parts: []string{SecResellers, SecLines}})
	var got []string
	for _, r := range c.Resellers {
		got = append(got, fmt.Sprintf("%d:%s d%d p%d e=%s c%s on=%v l%v", r.XUIID, r.Username, r.Depth, r.ParentXUIID, r.Email, r.Credits, r.Enabled, r.Lines))
	}
	// the admin (1) and "x" (a name the panel refuses) stay; parents first;
	// deep4 is a fourth level and stays one, under sub2;
	// sub2 has reseller.one's address in other case: the first keeps it
	want := []string{
		"2:reseller.one d1 p0 e=r1@example.com c100.5 on=true l[1 3 4 5 6 7]",
		"3:sub_one d2 p2 e= c20 on=false l[]",
		"4:sub2 d3 p3 e= c0 on=true l[]",
		"6:deep4 d4 p4 e=d4@example.com c0 on=true l[]",
	}
	if strings.Join(got, "\n") != strings.Join(want, "\n") {
		t.Fatalf("resellers\n%s", strings.Join(got, "\n"))
	}
	// the XUI reseller groups go along with their permissions; deep4's
	// group is no reseller group (it gets the preset of its level)
	var groups []string
	for _, r := range c.Resellers {
		groups = append(groups, fmt.Sprintf("%s:%d", r.Username, r.GroupXUIID))
	}
	if g := strings.Join(groups, " "); g != "reseller.one:2 sub_one:2 sub2:3 deep4:0" {
		t.Fatalf("reseller groups %s", g)
	}
	var rg []string
	for _, g := range c.ResellerGroups {
		trials := "nil"
		if g.TrialsPerDay != nil {
			trials = fmt.Sprint(*g.TrialsPerDay)
		}
		rg = append(rg, fmt.Sprintf("%d:%s subs=%v%v trials=%s del=%v brand=%v api=%v pk%v", g.XUIID, g.Name, g.CreateSubs, g.SubGroups, trials, g.DeleteLines, g.Brand, g.API, g.Packages))
	}
	if got, want := strings.Join(rg, "\n"), "2:Resellers subs=true[2 3] trials=10 del=true brand=true api=true pk[1 3]\n3:Sub resellers subs=false[] trials=2 del=false brand=false api=false pk[3]"; got != want {
		t.Fatalf("groups\n%s\nwant\n%s", got, want)
	}
	if n := c.Resellers[0].Notes; n != "Imported from XUI (reseller 2)." {
		t.Fatalf("notes %q", n)
	}
	// a line of a reseller names it; a line of the admin does not
	for _, l := range c.Lines {
		if want := map[int64]int{1: 2, 2: 0}[l.XUIID]; (l.XUIID == 1 || l.XUIID == 2) && l.MemberXUIID != want {
			t.Fatalf("line %d member %d", l.XUIID, l.MemberXUIID)
		}
	}
	// a reseller whose owner is an XUI admin is on top
	for i := range p.Members {
		if p.Members[i].ID == 3 { // sub_one
			p.Members[i].OwnerID = 1
		}
	}
	for _, r := range resellers(p) {
		if r.XUIID == 3 && (r.Depth != 1 || r.ParentXUIID != 0) {
			t.Fatalf("under an admin %+v", r)
		}
	}
}

func TestCredits(t *testing.T) {
	// XUI keeps decimals: one place stays (rounded), in tenths here
	for in, want := range map[float64]credit.Amount{-5: 0, 0: 0, 0.04: 0, 0.05: 1, 0.4: 4, 100.5: 1005, 2.49: 25, 2.44: 24, 1e12: credit.Max} {
		if got := credits(in); got != want {
			t.Errorf("credits(%v) = %s, want %s", in, got, want)
		}
	}
}

func TestDNSURL(t *testing.T) {
	for in, want := range map[string]string{
		"":                              "",
		"dns.example.com":               "http://dns.example.com",
		"HTTPS://Dns.Example.com:8443/": "https://dns.example.com:8443",
		"http://dns.example.com/path":   "",
		"ftp://dns.example.com":         "",
		"http://user:pw@example.com":    "",
		"http://":                       "",
	} {
		if got := dnsURL(in); got != want {
			t.Errorf("dnsURL(%q) = %q, want %q", in, got, want)
		}
	}
}

// TestLinesNamedInReport: what a line loses in the move – further MAG boxes,
// settings the panel does not have – is named line by line, in the analysis
// and for the report.
func TestLinesNamedInReport(t *testing.T) {
	p := &Panel{
		Bouquets: []Bouquet{{ID: 1, Name: "Main"}},
		Lines: []Line{
			{ID: 1, Username: "two-boxes", Password: "secret", Bouquets: []int{1}, MAG: true, AdminEnabled: true, Enabled: true},
			{ID: 2, Username: "forced", Password: "secret", Bouquets: []int{1}, ForcedCountry: "DE", ForceServerID: 3, AllowedOutputs: []int{1}, AdminEnabled: true, Enabled: true},
			{ID: 3, Username: "plain", Password: "secret", Bouquets: []int{1}, AllowedOutputs: []int{1, 2}, AdminEnabled: true, Enabled: true},
			{ID: 4, Username: "relay", Password: "secret", Bouquets: []int{1}, Restreamer: true, AdminEnabled: true, Enabled: true},
		},
		MagDevices: []MagDevice{{LineID: 1, MAC: "00:1A:79:00:00:01"}, {LineID: 1, MAC: "00:1A:79:00:00:02"}, {LineID: 4, MAC: "00:1A:79:00:00:04"}},
	}
	a := Analyze(p, time.Now().Unix())
	note := func(sec, code string) *Note {
		for _, s := range a.Sections {
			for i := range s.Notes {
				if s.Key == sec && s.Notes[i].Code == code {
					return &s.Notes[i]
				}
			}
		}
		return &Note{}
	}
	for _, c := range []struct{ sec, code, names string }{
		{SecDevices, "devices.extra_box", "two-boxes (00:1A:79:00:00:02)"},
		{SecDevices, "devices.restream", "relay"},
		{SecLines, "lines.unsupported_settings", "forced"},
		{SecLines, "lines.allowed_outputs", "forced"},
	} {
		if n := note(c.sec, c.code); n.Count != 1 || strings.Join(n.Names, " ") != c.names {
			t.Errorf("%s: %d, %v; want %s", c.code, n.Count, n.Names, c.names)
		}
	}
	if n := note(SecDevices, "devices.mag"); n.Count != 1 {
		t.Errorf("%d boxes move, want 1", n.Count)
	}
	ls := lines(p, nil)
	if strings.Join(ls[0].ExtraBoxes, " ") != "00:1A:79:00:00:02" || !strings.Contains(ls[0].AdminNotes, "Further MAG boxes not taken over: 00:1A:79:00:00:02.") {
		t.Errorf("boxes: %+v", ls[0])
	}
	if got := strings.Join(ls[1].SettingsDropped, ", "); got != "forced country DE, forced server 3, outputs only ts" || !strings.Contains(ls[1].AdminNotes, got) {
		t.Errorf("settings: %q, notes %q", got, ls[1].AdminNotes)
	}
	if len(ls[2].SettingsDropped) != 0 || len(ls[2].ExtraBoxes) != 0 || len(ls[3].ExtraBoxes) != 0 {
		t.Errorf("nothing left out, but: %+v %+v", ls[2], ls[3])
	}
}
