package analytics

import (
	"fmt"
	"net"
	"regexp"
	"strings"
)

// What a user agent says about the browser and the system. Only these names
// are stored with a hit; the user agent itself is not.
const uaOther = "Other"

// botRe: user agents that are no person. One expression for the whole code
// base (the beacon, the hero tests' counters).
var botRe = regexp.MustCompile(`(?i)bot|crawl|spider|slurp|headless|lighthouse|pagespeed|python-requests|python-urllib|curl/|wget/|go-http-client|okhttp|axios|node-fetch|java/|libwww|httpclient|facebookexternalhit|preview|monitor|uptime|pingdom|statuscake|prerender|scrapy|phantomjs|ptst`)

// IsBot reports whether a user agent is none or a machine's.
func IsBot(ua string) bool { return ua == "" || botRe.MatchString(ua) }

// uaRule: the first rule whose marker is in the user agent names it (order
// matters: Edge and Opera say "Chrome" too, Chrome says "Safari" too).
type uaRule struct{ marker, name string }

var browserRules = []uaRule{
	{"Edg/", "Edge"}, {"EdgA/", "Edge"}, {"EdgiOS/", "Edge"}, {"Edge/", "Edge"},
	{"OPR/", "Opera"}, {"OPT/", "Opera"}, {"Opera", "Opera"},
	{"SamsungBrowser/", "Samsung Internet"},
	{"Firefox/", "Firefox"}, {"FxiOS/", "Firefox"},
	{"Chrome/", "Chrome"}, {"CriOS/", "Chrome"}, {"Chromium/", "Chrome"},
	{"Safari/", "Safari"},
}

var osRules = []uaRule{
	{"Windows", "Windows"},
	{"iPhone", "iOS"}, {"iPad", "iOS"}, {"iPod", "iOS"},
	{"CrOS", "ChromeOS"},
	{"Android", "Android"},
	{"Mac OS X", "macOS"}, {"Macintosh", "macOS"},
	{"Linux", "Linux"}, {"X11", "Linux"},
}

// ParseUA names the browser and the operating system of a user agent:
// Chrome, Safari, Firefox, Edge, Opera, Samsung Internet or Other, and
// Windows, macOS, iOS, Android, Linux, ChromeOS or Other.
func ParseUA(ua string) (browser, os string) {
	browser, os = uaOther, uaOther
	for _, r := range browserRules {
		if strings.Contains(ua, r.marker) {
			browser = r.name
			break
		}
	}
	for _, r := range osRules {
		if strings.Contains(ua, r.marker) {
			os = r.name
			break
		}
	}
	return browser, os
}

// MaskIP hides the end of an address: the last octet of an IPv4 address,
// everything after the first three groups of an IPv6 one. What a staff
// screen may show of a visitor.
func MaskIP(ip string) string {
	p := net.ParseIP(ip)
	if p == nil {
		return ""
	}
	if v4 := p.To4(); v4 != nil {
		return fmt.Sprintf("%d.%d.%d.x", v4[0], v4[1], v4[2])
	}
	masked := p.Mask(net.CIDRMask(48, 128))
	return strings.TrimSuffix(masked.String(), "::") + "::x"
}
