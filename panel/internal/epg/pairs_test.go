package epg

import (
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/names"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The pairs of a review: a channel as playlists write it, a guide channel,
// and whether a person would call them the same. All names are invented.
// The rules may find nothing, and may suggest what is wrong, but may never
// be sure of a wrong pair: a wrong guide is worse than none.
type pair struct {
	stream, tvg string // tvg: the stream's own EPG id ("" none)
	gid, gname  string
	same        bool
}

// exactOld: would the exact keys (before the rules) link them?
func exactOld(p pair) bool {
	c := store.EPGChannel{ChannelID: p.gid, Name: p.gname}
	keys := map[string]bool{}
	for _, k := range channelKeys(c) {
		keys[k] = true
	}
	lookup, country := streamKeys(p.stream), tvgCountry(p.tvg)
	if prefix, _ := names.Split(p.stream); prefix == "" && country != "" && lookup[0] != "" {
		var with []string
		for _, k := range lookup {
			with = append(with, country+":"+k)
		}
		lookup = append(with, lookup...)
	}
	for _, k := range lookup {
		if k != "" && keys[k] {
			return true
		}
	}
	return false
}

var pairs = []pair{
	// --- sports numbers
	{"DE: Veltro Sport 1 HD", "", "Veltro.Sport.2.de", "Veltro Sport 2", false},
	{"DE: Veltro Sport 1 HD", "", "Veltro.Sport.1.de", "Veltro Sport 1", true},
	{"DE: VeltroSport1 FHD", "", "Veltro.Sport.1.de", "Veltro Sport 1 HD", true},
	{"DE: Veltro Sport 11", "", "Veltro.Sport.1.de", "Veltro Sport 1", false},
	{"DE: Veltro Sport 1 2", "", "Veltro.Sport.12.de", "Veltro Sport 12", false},
	{"DE: Veltro Sport", "", "Veltro.Sport.1.de", "Veltro Sport 1", false},
	{"DE: Veltro Sport Eins", "", "Veltro.Sport.1.de", "Veltro Sport 1", true},
	{"DE: Veltro Sport1+", "", "Veltro.Sport.1.de", "Veltro Sport1", false},
	{"DE: Veltro Sport 1+ HD", "", "Veltro.Sport.1.de", "Veltro Sport 1", false},
	{"DE: Veltro Sport Top Event", "", "Veltro.Sport.de", "Veltro Sport", false},
	{"DE: Veltro Sport Bundesliga 3", "", "Veltro.Sport.Bundesliga.de", "Veltro Sport Bundesliga", false},
	{"UK: Kestrel Sports Main Event", "", "Kestrel.Sports.uk", "Kestrel Sports", false},
	{"UK: Kestrel Sports F1", "", "Kestrel.Sports.1.uk", "Kestrel Sports 1", false},
	{"UK: Kestrel Sports One", "", "Kestrel.Sports.1.uk", "Kestrel Sports 1", true},
	{"UK: Kestrel Sports 1 50fps", "", "Kestrel.Sports.1.uk", "Kestrel Sports 1", true},
	{"ES: Orbita Deportes 2", "", "Orbita.Deportes.es", "Orbita Deportes", false},
	{"ES: Orbita Deportes Uno", "", "Orbita.Deportes.1.es", "Orbita Deportes 1", true},
	{"ES: Orbita Deportes Dos", "", "Orbita.Deportes.1.es", "Orbita Deportes 1", false},
	{"IT: Halo Sport Uno", "", "Halo.Sport.24.it", "Halo Sport 24", false},
	{"IT: Halo Sport 24", "", "Halo.Sport.it", "Halo Sport", false},
	{"IT: Halo Sport 251", "", "Halo.Sport.25.it", "Halo Sport 25 1", false},
	{"FR: Mira Sport 1", "", "Mira.Sport.1.fr", "Mira Sport 1 UHD", false},
	{"FR: Mira Sport 360", "", "Mira.Sport.fr", "Mira Sport", false},
	{"TR: Zenit Sports 1", "", "Zenit.Sports.1.tr", "Zenit Sports 1 Max", false},
	{"TR: Zenit Sports Max 1", "", "Zenit.Sports.Max.2.tr", "Zenit Sports Max 2", false},
	{"TR: Zenit Sports Haber", "", "Zenit.Sports.tr", "Zenit Sports", false},
	{"TR: Zenit Spor 2", "", "Zenit.Spor.tr", "Zenit Spor", false},
	// --- brand/section prefixes that are no country
	{"ZORB: 1 HD", "", "One", "One", false},
	{"VEXO: Sport 1", "", "Sport1", "Sport 1", false},
	{"PPV: Event 1", "", "Event.1", "Event 1", false},
	{"QUUX | 2", "", "Two", "Channel Two", false},
	{"LUMA: Sports 1", "", "Sports.1", "Sports 1", false},
	{"VIP: Arvo 1", "", "Arvo.One", "Arvo One", true},
	{"HOOP: TV", "", "TV", "TV", false},
	{"TRIX: Sports 2", "", "Sports2", "Sports 2", false},
	{"KIDS: Lumo", "", "Lumo", "Lumo", false},
	{"24/7: Lumo Show", "", "Lumo.Show", "Lumo Show", false},
	{"XXX: Nova 1", "", "Nova.1", "Nova 1", false},
	{"BOUT: Fight 300", "", "Fight.300", "Fight 300", false},
	{"4K: Arvo Sport", "", "Arvo.Sport", "Arvo Sport", false},
	{"AR: Nile Drama", "", "Nile.Drama.ar", "Nile Drama", false},             // AR: as "Arabic", the guide is Argentina's
	{"AF: Savane Sport 1", "", "Savane.Sport.1.af", "Savane Sport 1", false}, // AF: as "Africa"
	{"LA: Orbita Cine", "", "Orbita.Cine.la", "Orbita Cine", false},
	{"TV: Lumo", "", "Lumo.tv", "Lumo", false},
	// --- only a number, or three letters
	{"DE: 1", "", "Kanal.Eins.de", "TV 1", false},
	{"One HD", "", "Channel1", "Channel 1", false},
	{"TV1", "", "ONE", "The One", false},
	{"UK: 5", "", "Five.uk", "Five", true},
	{"UK: Channel 5", "", "5.uk", "5", true},
	{"AU: 9two", "", "92.au", "Channel 92", false},
	{"TR: TV 8", "", "8.tr", "8", true},
	{"TR: TV 8 5", "", "TV85.tr", "TV 85", false},
	{"TR: 24", "", "Kanal24.tr", "TV 24", true},
	{"TR: 360", "", "TV360.tr", "TV 360", true},
	{"DK: TV 2", "", "Channel2.dk", "Channel 2", false},
	{"NZ: Three", "", "TV3.nz", "TV3", true},
	{"HU: TV2", "", "Ketto.hu", "Two", false},
	{"US: ABQ", "", "ABD.us", "ABD", false},
	{"US: QVX", "", "QVX.us", "QVX Network", true},
	{"DE: ZDX", "", "ZDX.Info.de", "ZDX Info", false},
	{"DE: ZDX 2", "", "ZDX.de", "ZDX", false},
	{"PL: TVX", "", "TVX.24.pl", "TVX 24", false},
	{"PL: TVX 1", "", "TVX.pl", "TVX", false},
	{"RU: 3x3", "", "33.ru", "33", false},
	{"UA: 4+4", "", "4.ua", "4", false},
	{"UA: 5+5", "", "TV5.ua", "TV 5", false},
	{"UA: 4+4", "", "4plus4.ua", "4+4", true},
	{"Q6", "", "Q.6.fr", "Q6", true},
	{"FR: 6bis", "", "6.fr", "6", false},
	{"FR: Y9", "", "Y.fr", "Y", false},
	{"FR: J8", "", "J.8.fr", "J8", true},
	{"Q4", "", "Q", "Q", false},
	{"DE: 3zet", "", "Zet.3.de", "Zet 3", false},
	// --- +1, timeshift, feeds, regional windows
	{"UK: Kestrel One +1", "", "Kestrel.One.uk", "Kestrel One", false},
	{"UK: Kestrel One+1", "", "Kestrel.One.Plus1.uk", "Kestrel One +1", true},
	{"UK: Kestrel One ja1", "", "Kestrel.One.uk", "Kestrel One", false},
	{"UK: Kestrel One +1", "", "Kestrel.One.2.uk", "Kestrel One +2", false},
	{"UK: Kestrel One London", "", "Kestrel.One.uk", "Kestrel One", false},
	{"UK: Kestrel One North West", "", "Kestrel.One.North.uk", "Kestrel One North", false},
	{"UK: Kestrel One Scotland HD", "", "Kestrel.One.Wales.uk", "Kestrel One Wales", false},
	{"UK: Kestrel 1 Timeshift", "", "Kestrel.1.uk", "Kestrel 1", false},
	{"US: Lumen East", "", "Lumen.West.us", "Lumen West", false},
	{"US: Lumen Pacific", "", "Lumen.West.us", "Lumen West", true},
	{"US: Lumen", "", "Lumen.East.us", "Lumen East", false},
	{"US: Lumen Middle East", "", "Lumen.Middle.us", "Lumen Middle", false},
	{"US: Lumen South", "", "Lumen.us", "Lumen", false},
	{"US: Lumen Central", "", "Lumen.Mountain.us", "Lumen Mountain", false},
	{"CA: Arvo Atlantic", "", "Arvo.ca", "Arvo", false},
	{"CA: Arvo West", "", "Arvo.Pacific.ca", "Arvo Pacific", true},
	{"FR: Mira+ 1", "", "Mira.fr", "Mira", false},
	{"FR: Mira+ 2", "", "Mira.Plus.1.fr", "Mira+ 1", false},
	{"FR: Mira 3 Alsace", "", "Mira.3.fr", "Mira 3", false},
	{"IT: Halo Uno +1", "", "Halo.Uno.it", "Halo Uno", false},
	{"RU: Орбита 1 +2", "", "Orbita1.ru", "Орбита 1", false},
	{"RU: Орбита 1 +2", "", "Orbita1p4.ru", "Орбита 1 +4", false},
	{"RU: Орбита 1 (+2)", "", "Orbita1p2.ru", "Орбита 1 +2", true},
	{"ES: Orbita 1 Canarias", "", "Orbita.1.es", "Orbita 1", false},
	{"DE: Veltro 3 Nord", "", "Veltro.3.de", "Veltro 3", false},
	{"DE: Veltro Fernsehen Bayern Sued", "", "Veltro.Fernsehen.Bayern.Nord.de", "Veltro Fernsehen Bayern Nord", false},
	// --- Plus / Extra / Gold
	{"DE: Veltro.1 Gold", "", "Veltro.1.de", "Veltro.1", false},
	{"DE: Veltro Plus", "", "Veltro.de", "Veltro", false},
	{"DE: Veltro+", "", "Veltro.de", "Veltro", false},
	{"DK: Nordlys 3+", "", "Nordlys.3.dk", "Nordlys 3", false},
	{"DE: Veltro Extra", "", "Veltro.de", "Veltro", false},
	{"TR: Zenit Plus", "", "Zenit.Gold.tr", "Zenit Gold", false},
	{"TR: Zenit Gold", "", "Zenit.Gold.2.tr", "Zenit Gold 2", false},
	{"AR: Nile Drama +", "", "Nile.Drama.ae", "Nile Drama", false},
	{"AE: Nile Drama+", "", "Nile.Drama.ae", "Nile Drama", false},
	{"UK: Kestrel Gold +1", "", "Kestrel.Gold.uk", "Kestrel Gold", false},
	{"ES: Orbita Plus 1", "", "Orbita.es", "Orbita +1", false},
	{"NL: Duin Extra 1", "", "Duin.1.nl", "Duin 1", false},
	{"NL: Duin 1 Extra", "", "Duin.Extra.1.nl", "Duin Extra 1", false},
	{"PL: Wisla Premium 2", "", "Wisla.Premium.pl", "Wisla Premium", false},
	// --- HD / UHD / 4K / codecs
	{"DE: Veltro UHD", "", "Veltro.de", "Veltro HD", false},
	{"DE: Veltro 4K", "", "Veltro.UHD.de", "Veltro UHD", true},
	{"DE: Veltro UHD 1", "", "Veltro.UHD.2.de", "Veltro UHD 2", false},
	{"DE: Veltro HD 2", "", "Veltro.2.de", "Veltro 2 HD", true},
	{"DE: Veltro 1080p HEVC", "", "Veltro.de", "Veltro", true},
	{"DE: Veltro 720", "", "Veltro.de", "Veltro", false},
	{"US: Wrestle RAW", "", "Wrestle.us", "Wrestle", false},
	{"US: Wrestle Raw HD", "", "Wrestle.Network.us", "Wrestle Network", false},
	{"FR: Mira Multi Sports", "", "Mira.Sports.fr", "Mira Sports", false},
	{"FR: Mira HQ", "", "Mira.fr", "Mira", true},
	{"FR: Mira Backup", "", "Mira.fr", "Mira", true},
	{"FR: Mira (2)", "", "Mira.2.fr", "Mira 2", false},
	{"FR: Mira (2)", "", "Mira.fr", "Mira", true},
	{"IT: Halo SD", "", "Halo.it", "Halo HD", true},
	{"IT: Halo 8K", "", "Halo.it", "Halo", false},
	// --- "24", kids/junior, movies/cinema
	{"TR: Zenit 24", "", "Zenit.tr", "Zenit", false},
	{"TR: Zenit 24", "", "Zenit.24.tr", "Zenit24 HD", true},
	{"FR: Mira 2", "", "Mira.24.fr", "Mira 24", false},
	{"FR: Mira 24/7", "", "Mira.24.fr", "Mira 24", false},
	{"RU: Орбита 24", "", "Orbita.1.ru", "Орбита 1", false},
	{"DE: Veltro Kids", "", "Veltro.Junior.de", "Veltro Junior", false},
	{"DE: Veltro Junior", "", "Veltro.de", "Veltro", false},
	{"DE: Veltro Kids TV", "", "Veltro.Kids.de", "Veltro Kids", true},
	{"UK: Kestrel Kids Channel", "", "Kestrel.Kids.uk", "Kestrel Kids", true},
	{"UK: Kestrel Movies", "", "Kestrel.Cinema.uk", "Kestrel Cinema", false},
	{"UK: Kestrel Movies Action", "", "Kestrel.Movies.uk", "Kestrel Movies", false},
	{"UK: Kestrel Cinema 1", "", "Kestrel.Cinema.2.uk", "Kestrel Cinema 2", false},
	{"IT: Halo Cinema Uno", "", "Halo.Cinema.Due.it", "Halo Cinema Due", false},
	{"ES: Orbita Cine", "", "Orbita.Cine.es", "Orbita Cine TV", true},
	{"ES: Orbita Cine", "", "Orbita.Cinema.es", "Orbita Cinema", false},
	{"PL: Wisla Film", "", "Wisla.Film.2.pl", "Wisla Film 2", false},
	{"NL: Duin Junior", "", "Duin.Jr.nl", "Duin Jr", false},
	{"US: Lumen Movies & More", "", "Lumen.Movies.us", "Lumen Movies", false},
	{"US: Lumen Jr.", "", "Lumen.us", "Lumen", false},
	// --- 1 / One / Uno, & / and / und
	{"UK: Kestrel One", "", "Kestrel.1.uk", "Kestrel 1", true},
	{"UK: Kestrel Two", "", "Kestrel.1.uk", "Kestrel One", false},
	{"IT: Halo Uno", "", "Halo.1.it", "Halo 1", true},
	{"DE: Veltro Eins Doku", "", "Veltro.1.de", "Veltro Eins", false},
	{"DE: Veltro Zwei", "", "Veltro.2.de", "Veltro II", true},
	{"DE: Tier & Natur", "", "Tier.und.Natur.de", "Tier und Natur", true},
	{"US: A&B", "", "AB.us", "AB", false},
	{"US: A&B", "", "A.and.B.us", "A and B", true},
	{"UK: Someone TV", "", "Some.1.uk", "Some 1", false},
	{"AU: Ten Sport", "", "10.Sport.au", "10 Sport", true},
	{"AU: Ten", "", "One.au", "One", false},
	{"AE: ON E", "", "One.ae", "One", false},
	{"AE: Dune One", "", "Dune.1.ae", "Dune 1", true},
	{"AE: Dune One", "", "Dune.2.ae", "Dune 2", false},
	// --- Turkish
	{"TR: Zenit TV", "", "Zenit.tr", "Zenit", true},
	{"TR: Kanal Z", "", "Kanal.6.tr", "Kanal 6", false},
	{"TR: q Haber Z", "", "Q.Haber.tr", "Q Haber", false},
	{"TR: Zenit Türk", "", "Zenit.Turk.tr", "Zenit Turk", true},
	{"TR: Zenit Spor Yıldız", "", "Zenit.Spor.tr", "Zenit Spor", false},
	{"TR: Zenit Çocuk", "", "Zenit.tr", "Zenit", false},
	{"TR: Zenit Belgesel HD", "", "Zenit.Belgesel.tr", "ZENİT BELGESEL", true},
	{"TR: Zenit 1 Int", "", "Zenit.1.tr", "Zenit 1", false},
	{"TR: Zenit Avrupa", "", "Zenit.tr", "Zenit", false},
	{"TR: NZV", "", "N.tr", "N TV", false},
	{"TR: Number One Zurk", "", "Number1.Zurk.tr", "Number1 Zurk", true},
	{"TR: Ülke TV", "", "Ulke.tr", "Ulke", true},
	// --- German
	{"DE: Veltro Zwei", "", "Veltro.2.de", "Veltro 2", true},
	{"DE: Veltro neo", "", "Veltro.de", "Veltro", false},
	{"DE: Veltroneo HD", "", "Veltro.neo.de", "Veltro neo", true},
	{"DE: Veltro Fernsehen", "", "Veltro.de", "Veltro", false},
	{"DE: Veltro Nachrichten", "", "Veltro.News.de", "Veltro News", false},
	{"AT: Veltro 2", "", "Veltro.2.de", "Veltro 2", false},
	{"DE: Veltro 2", "Veltro2.at", "Veltro.2.de", "Veltro 2", true},
	{"Veltro 2", "veltro2.at", "Veltro.2.de", "Veltro 2", false},
	{"CH: Veltro Zwei", "", "Veltro.2.de", "Veltro 2", false},
	{"DE: Veltro CH", "", "Veltro.de", "Veltro", false},
	{"DE: Veltro Österreich", "", "Veltro.de", "Veltro", false},
	// --- French
	{"FR: Mira Séries", "", "Mira.Series.fr", "Mira Series", true},
	{"FR: L'Mira", "", "LMira.fr", "LMira", true},
	{"FR: Mira Ciné+ Premier", "", "Mira.Cine.fr", "Mira Ciné", false},
	{"FR: Mira+ Sport", "", "Mira.Sport.fr", "Mira Sport", false},
	{"FR: Mira+ Cinéma", "", "Mira.Cinema.fr", "Mira Cinéma", false},
	{"FR: Mira 5 Monde", "", "Mira.5.fr", "Mira 5", false},
	{"FR: Mira Deux", "", "Mira.2.fr", "Mira 2", true},
	{"BE: Mira Une", "", "Mira.1.fr", "Mira 1", false},
	// --- Arabic in Latin letters
	{"AR: Dune Masr 2", "", "Dune.Masr.ae", "Dune Masr", false},
	{"AE: Al Dune", "", "Aldune.ae", "Aldune", true},
	{"AE: Al Dune Al Hadath", "", "Al.Dune.ae", "Al Dune", false},
	{"AE: Dune Aflam 1", "", "Dune.Aflam.2.ae", "Dune Aflam 2", false},
	{"AE: Dune Cinema KSA", "", "Dune.Cinema.Masr.ae", "Dune Cinema Masr", false},
	{"AE: Dune Sports 1 HD", "", "Dune.Sports.HD.1.ae", "Dune Sports HD 1", true},
	{"AE: Dune Sports 1 Premium", "", "Dune.Sports.1.ae", "Dune Sports 1", false},
	{"EG: Dune Drama", "", "Dune.Drama.ae", "Dune Drama", false},
	{"AE: El Dune", "", "Al.Dune.ae", "Al Dune", true},
	// --- Cyrillic
	{"RU: Орбита 1", "", "Orbita24.ru", "Орбита 24", false},
	{"RU: Орбита К", "", "Orbita.ru", "Орбита", false},
	{"RU: ОРБИТА HD", "", "Orbita.ru", "Орбита", true},
	{"RU: Орбита ТВ", "", "Orbita.ru", "Орбита", true},
	{"RU: Орбита Плюс", "", "Orbita.ru", "Орбита", false},
	{"RU: Первый Орбитальный", "", "Orbita1.ru", "Орбита 1", false},
	{"RU: Орбита Кино", "", "Orbita.Kino.Premium.ru", "Орбита Кино Премиум", false},
	{"UA: Орбіта 1", "", "Orbita1.ru", "Орбита 1", false},
	{"RU: Мой Орбит", "", "Moi.Orbit.ru", "Мои Орбит", false},
	{"RU: ТВ3", "", "3.ru", "3", false},
	// --- call signs (USA, Canada)
	{"US: Net 7 (WZZQ) Sampletown", "", "WZZQ.us", "WZZQ-DT", true},
	{"US: Net 7 (WZZQ) Sampletown", "", "WZZQDT2.us", "WZZQ-DT2", false},
	{"US: Comedy Net (WZZQ-DT3)", "", "WZZQ.us", "WZZQ-DT", false},
	{"US: WZZQ-DT2", "", "WZZQ.us", "WZZQ-DT", false},
	{"US: WILD", "", "WildTV.us", "WILD-TV", false},
	{"US: Nat Net (WILD)", "", "Wild.us", "WILD", false},
	{"US: KQQX-TV", "", "KQQY.us", "KQQY-TV", false},
	{"CA: Net (CFQX)", "", "CFQX.us", "CFQX-DT", false},
	{"US: Net (KQQ)", "", "KQQX.us", "KQQX", false},
	{"US: WOW", "", "WOWTV.us", "WOW-TV", false},
}

// TestRulePairs: where the exact keys find nothing, the rules are never sure
// of a wrong pair, and still sure of the right ones they were sure of.
func TestRulePairs(t *testing.T) {
	none := func(string) bool { return false }
	var wrong, right, suggested, missed int
	for _, p := range pairs {
		if exactOld(p) {
			continue // linked before the rules are asked
		}
		m := newMatcher([]store.EPGChannel{{ChannelID: p.gid, Name: p.gname}})
		got, ok := m.match(p.stream, tvgCountry(p.tvg), none)
		switch {
		case ok && got.Sure && !p.same:
			wrong++
			t.Errorf("sure of a wrong pair: %q -> %q (%s), reason %s", p.stream, p.gname, p.gid, got.Why)
		case ok && got.Sure:
			right++
		case ok:
			suggested++
		case p.same:
			missed++
		}
	}
	t.Logf("%d pairs: sure and right %d, sure and wrong %d, suggested %d, the same but not found %d", len(pairs), right, wrong, suggested, missed)
	if right < 19 {
		t.Errorf("sure of %d right pairs, 19 before", right)
	}
}
