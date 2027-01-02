package supportbundle

import (
	"regexp"
	"strings"

	"golang.org/x/net/publicsuffix"
)

// A host name in a text: words with dots between them, the last of them a
// domain's ending.
var (
	hostRe    = regexp.MustCompile(`(?:\b(?i:lookup|host|server name)\s+|://|@)?[\pL\pN_](?:[\pL\pN_-]*[\pL\pN_])?(?:\.[\pL\pN_](?:[\pL\pN_-]*[\pL\pN_])?)*(?:\.?:\d{2,5}\b)?`)
	hostHead  = regexp.MustCompile(`^(?i:lookup\s+|host\s+|server name\s+|://|@)`)
	hostPort  = regexp.MustCompile(`\.?:\d{2,5}$`)
	letterRe  = regexp.MustCompile(`\pL`)
	fileEnds  = map[string]bool{"sh": true, "py": true, "md": true, "zip": true, "so": true, "mov": true, "pl": true, "ps": true, "app": true}
	localEnds = map[string]bool{"local": true, "lan": true, "internal": true, "home": true, "corp": true, "intranet": true, "localdomain": true, "private": true,
		"example": true, "test": true, "invalid": true, "onion": true}
)

// PublicHosts are the services every panel talks to. Their names stay in a
// bundle: they say what failed, and nothing of the operator.
var PublicHosts = []string{"iptv-os.com", "github.com", "githubusercontent.com", "ghcr.io", "docker.io", "letsencrypt.org", "cloudflare.com", "telegram.org", "discord.com",
	"themoviedb.org", "tmdb.org", "opensubtitles.com", "opensubtitles.org", "stripe.com", "paypal.com", "11pay.co", "google.com", "googleapis.com"}

func publicHost(h string) bool {
	h = strings.ToLower(strings.TrimSuffix(h, "."))
	for _, p := range PublicHosts {
		if h == p || strings.HasSuffix(h, "."+p) {
			return true
		}
	}
	return false
}

// hosts replaces every host name in a text by what hide returns for it. In
// an address (://, @) any name is one; elsewhere a name with dots is one when
// its ending is a domain's, and not a file's.
func hosts(text string, hide func(host string) string) string {
	if !strings.ContainsAny(text, ".@:") {
		return text
	}
	return hostRe.ReplaceAllStringFunc(text, func(m string) string {
		head, port := hostHead.FindString(m), hostPort.FindString(m)
		h := strings.TrimSuffix(m[len(head):], port)
		if h == "" || placeRe.MatchString(h) || !letterRe.MatchString(h) || strings.EqualFold(h, "localhost") || publicHost(h) {
			return m
		}
		dot := strings.LastIndexByte(h, '.')
		if strings.HasPrefix(head, "://") || head == "@" {
			return head + hide(h) + port
		}
		if dot < 0 {
			return m
		}
		end := strings.ToLower(h[dot+1:])
		_, icann := publicsuffix.PublicSuffix(strings.ToLower(h))
		known := localEnds[end] || icann || (!isASCII(end) && len(end) > 2)
		if !known || (fileEnds[end] && port == "" && head == "" && strings.Count(h, ".") == 1) {
			return m
		}
		return head + hide(h) + port
	})
}

func isASCII(s string) bool {
	for _, r := range s {
		if r > 127 {
			return false
		}
	}
	return true
}
