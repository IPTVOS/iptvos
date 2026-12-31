package epg

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Packs of IPTV OS EPG: several countries' guides in one source. A pack is
// stored like a country, "iptvos-epg:<pack>": iptvos-epg:all is every
// country IPTV OS EPG has, iptvos-epg:europe the European ones, and so on.
// What a pack holds follows the countries IPTV OS EPG has at each import: a
// country added there later comes into its pack by itself.

// packOrder: the packs by region, as the EPG page shows them (AllCountries first there).
var packOrder = []string{"europe", "north-america", "latin-america", "asia-pacific", "middle-east-africa"}

// packMembers: the countries of each region (ISO 3166-1 alpha-2, lower case;
// uk for the United Kingdom, as the files are named). Every country is in one
// pack only; one that is in none is part of AllCountries alone.
var packMembers = map[string][]string{
	"europe": {"ad", "al", "am", "at", "ax", "az", "ba", "be", "bg", "by", "ch", "cy", "cz", "de", "dk", "ee", "es", "fi", "fo", "fr", "ge", "gg", "gi",
		"gr", "hr", "hu", "ie", "im", "is", "it", "je", "li", "lt", "lu", "lv", "mc", "md", "me", "mk", "mt", "nl", "no", "pl", "pt", "ro", "rs", "ru",
		"se", "si", "sj", "sk", "sm", "tr", "ua", "uk", "va", "xk"},
	"north-america": {"ca", "gl", "pm", "us"},
	"latin-america": {"ag", "ai", "ar", "aw", "bb", "bl", "bm", "bo", "bq", "br", "bs", "bz", "cl", "co", "cr", "cu", "cw", "dm", "do", "ec", "fk",
		"gd", "gf", "gp", "gt", "gy", "hn", "ht", "jm", "kn", "ky", "lc", "mf", "mq", "ms", "mx", "ni", "pa", "pe", "pr", "py", "sr", "sv", "sx", "tc",
		"tt", "uy", "vc", "ve", "vg", "vi"},
	"asia-pacific": {"af", "as", "au", "bd", "bn", "bt", "ck", "cn", "fj", "fm", "gu", "hk", "id", "in", "jp", "kg", "kh", "ki", "kp", "kr", "kz", "la",
		"lk", "mh", "mm", "mn", "mo", "mp", "mv", "my", "nc", "np", "nr", "nu", "nz", "pf", "pg", "ph", "pk", "pw", "sb", "sg", "th", "tj", "tk", "tl",
		"tm", "to", "tv", "tw", "uz", "vn", "vu", "wf", "ws"},
	"middle-east-africa": {"ae", "ao", "bf", "bh", "bi", "bj", "bw", "cd", "cf", "cg", "ci", "cm", "cv", "dj", "dz", "eg", "eh", "er", "et", "ga", "gh",
		"gm", "gn", "gq", "gw", "il", "iq", "ir", "jo", "ke", "km", "kw", "lb", "lr", "ls", "ly", "ma", "mg", "ml", "mr", "mu", "mw", "mz", "na", "ne",
		"ng", "om", "ps", "qa", "re", "rw", "sa", "sc", "sd", "sh", "sl", "sn", "so", "ss", "st", "sy", "sz", "td", "tg", "tn", "tz", "ug", "ye", "yt",
		"za", "zm", "zw"},
}

// packOf: a country's region pack ("" when it is in none).
var packOf = func() map[string]string {
	m := map[string]string{}
	for pack, ccs := range packMembers {
		for _, cc := range ccs {
			m[cc] = pack
		}
	}
	return m
}()

// IsPack: whether an IPTV OS EPG code names several countries (all, or a region).
func IsPack(code string) bool {
	_, ok := packMembers[code]
	return ok || code == AllCountries
}

// PackCountries: the countries of a pack among those IPTV OS EPG has.
func PackCountries(code string, have []Country) []Country {
	out := []Country{}
	for _, c := range have {
		if code == AllCountries || packOf[c.Code] == code {
			out = append(out, c)
		}
	}
	return out
}

// Pack as the EPG page shows it: a region and what it holds now.
type Pack struct {
	Code       string   `json:"code"`
	Countries  []string `json:"countries"`
	Channels   int      `json:"channels"`
	Programmes int      `json:"programmes"`
}

// Packs: the region packs with at least one country now, in packOrder.
func Packs(have []Country) []Pack {
	out := []Pack{}
	for _, code := range packOrder {
		p := Pack{Code: code, Countries: []string{}}
		for _, c := range PackCountries(code, have) {
			p.Countries = append(p.Countries, c.Code)
			p.Channels += c.Channels
			p.Programmes += c.Programmes
		}
		if len(p.Countries) > 0 {
			out = append(out, p)
		}
	}
	return out
}

// packRetryAfter: a country whose download failed is tried once more after
// this long before the pack goes on without it.
var packRetryAfter = 5 * time.Second

// packGiveUp: after this many countries failed in a row the rest are tried once only.
const packGiveUp = 3

// gone: a download failed because the file is not there or not for us (404, 403, 410): trying again changes nothing.
func gone(err error) bool {
	m := err.Error()
	for _, code := range []string{"404", "403", "410"} {
		if strings.HasPrefix(m, downloadFailed+code) {
			return true
		}
	}
	return false
}

// eachPackCountry reads a pack country by country, the largest guide first,
// and hands each one's channels and programmes to add, part by part as they
// are read (fetch). A channel id several countries have comes from the first
// of them (the one with the most channels). Each country runs in group (the
// store's: what a country added goes again when its guide fails half way). A
// country that fails is tried once more and then left out – it comes back as
// skipped, and the log names it; of one that is damaged both times what could
// be read is taken. The pack fails only when every country does (or add does).
func (s *Service) eachPackCountry(ctx context.Context, code string, add func([]store.EPGChannel, []store.EPGProgramme) error, group func(func() error) error) (skipped []string, err error) {
	all, err := s.IPTVOSCountries(ctx)
	if err != nil {
		return nil, err
	}
	countries := PackCountries(code, all)
	if len(countries) == 0 {
		return nil, errors.New("IPTV OS EPG lists no countries")
	}
	sort.SliceStable(countries, func(i, j int) bool { return countries[i].Channels > countries[j].Channels })
	seen := map[string]bool{} // channel ids of the countries so far
	var firstErr error
	ok, inARow := 0, 0
	for _, c := range countries {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		var mine map[string]bool // this country's own among them
		var addErr error
		part := func(cs []store.EPGChannel, ps []store.EPGProgramme) error {
			chans := cs[:0]
			for _, ch := range cs {
				if mine[ch.ChannelID] || !seen[ch.ChannelID] { // new, or this country's own again (ParseEach)
					seen[ch.ChannelID], mine[ch.ChannelID] = true, true
					chans = append(chans, ch)
				}
			}
			progs := ps[:0]
			for _, p := range ps {
				if mine[p.ChannelID] {
					progs = append(progs, p)
				}
			}
			if len(chans) == 0 && len(progs) == 0 {
				return nil
			}
			addErr = add(chans, progs)
			return addErr
		}
		try := func(last bool) error {
			mine = map[string]bool{}
			err := group(func() error {
				read, err := s.fetch(ctx, Scheme+c.Code, part)
				if err == nil && read.Damage != nil {
					if !last {
						return read.Damage
					}
					s.log.Warn("log.epg_damaged_used", "source", "IPTV OS EPG "+strings.ToUpper(c.Code), "error", read.Damage.Error())
				}
				return err
			})
			if err != nil { // what it added is gone: its channels are free for the countries after it
				for id := range mine {
					delete(seen, id)
				}
			}
			return err
		}
		err := try(inARow >= packGiveUp)
		// once more for a failure that may pass – not for a file that is not there or too
		// large, and not when the service is plainly down (packGiveUp failures in a row):
		// then every country would wait twice
		if err != nil && addErr == nil && ctx.Err() == nil && inARow < packGiveUp && !gone(err) && !errors.Is(err, ErrTooLarge) {
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(packRetryAfter):
			}
			err = try(true)
		}
		switch {
		case addErr != nil:
			return nil, addErr
		case ctx.Err() != nil:
			return nil, ctx.Err()
		case err != nil:
			if firstErr == nil {
				firstErr = fmt.Errorf("%s: %w", c.Code, err)
			}
			skipped = append(skipped, c.Code)
			inARow++
			continue
		}
		inARow = 0
		ok++
	}
	if ok == 0 {
		return nil, firstErr
	}
	return skipped, nil
}
