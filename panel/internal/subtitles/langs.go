package subtitles

import "strings"

// Languages are the languages subtitles can be wanted in: the service's code
// and the ISO 639-2 code the tracks of a film carry.
var Languages = func() [][2]string {
	var out [][2]string
	for _, f := range strings.Fields(`en:eng de:ger tr:tur fr:fre es:spa it:ita pt-pt:por pt-br:por nl:dut pl:pol ru:rus uk:ukr ar:ara fa:per ku:kur
		el:gre bg:bul ro:rum hu:hun cs:cze sk:slo sl:slv hr:hrv sr:srp bs:bos mk:mac sq:alb sv:swe no:nor da:dan fi:fin is:ice et:est lv:lav
		lt:lit he:heb hi:hin ur:urd bn:ben ta:tam te:tel pa:pan zh-cn:chi zh-tw:chi ja:jpn ko:kor vi:vie th:tha id:ind ms:may`) {
		a, b, _ := strings.Cut(f, ":")
		out = append(out, [2]string{a, b})
	}
	return out
}()

// other names of the same languages in files (ISO 639-2/T, two letters)
var sameLang = map[string]string{"deu": "ger", "fra": "fre", "nld": "dut", "fas": "per", "ell": "gre", "ron": "rum", "ces": "cze", "slk": "slo",
	"mkd": "mac", "sqi": "alb", "isl": "ice", "zho": "chi", "msa": "may", "pt": "por", "zh": "chi", "pob": "por"}

// Track is the ISO 639-2 code of one of the service's, "" when unknown.
func Track(code string) string {
	for _, l := range Languages {
		if l[0] == code {
			return l[1]
		}
	}
	return ""
}

// trackOf is the ISO 639-2 code a track's language stands for.
func trackOf(l string) string {
	l = strings.ToLower(l)
	if t := Track(l); t != "" {
		return t
	}
	if t := sameLang[l]; t != "" {
		return t
	}
	return l
}
