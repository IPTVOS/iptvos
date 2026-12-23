package xtream

import (
	"fmt"
	"regexp"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Enigma2 (Dreambox, Vu+, Gigablue …) output of get.php:
//
//	type=enigma2          userbouquet file (one bouquet, categories as markers)
//	type=enigma22_script  shell script for the receiver: installs the bouquet,
//	                      registers it in bouquets.tv and reloads the lists
//	                      (wget -qO- "<url>" | sh)
//
// Channel URLs are permanent links – encrypted /play/<token>/m3u8 links, or
// with the legacy link format /live/<user>/<pass>/<id>.m3u8 – which redirect
// to a fresh stream token on every start: bouquets stay on a receiver for
// months, longer than any stream token.

// e2Escape escapes a URL for a #SERVICE line (":" separates its fields).
func e2Escape(u string) string { return strings.ReplaceAll(u, ":", "%3a") }

// e2Name keeps names on one line and free of the field separator.
func e2Name(s string) string {
	s = strings.NewReplacer("\n", " ", "\r", " ", ":", " ").Replace(s)
	return strings.TrimSpace(s)
}

var e2FileRe = regexp.MustCompile(`[^a-z0-9]+`)

// e2File is the bouquet file name for a server name ("My IPTV" -> userbouquet.my_iptv.tv).
func e2File(server string) string {
	n := strings.Trim(e2FileRe.ReplaceAllString(strings.ToLower(server), "_"), "_")
	if n == "" {
		n = "iptvos"
	}
	return "userbouquet." + n + ".tv"
}

// enigmaBouquet renders the userbouquet: 4097 = GStreamer service type,
// understood by every current Enigma2 image (ServiceApp may map it).
func enigmaBouquet(name string, link func(store.Stream) string, placed []placement) string {
	var sb strings.Builder
	fmt.Fprintf(&sb, "#NAME %s\n", e2Name(name))
	lastCat, marker := "", 0
	for _, p := range placed {
		if p.catName != lastCat {
			lastCat = p.catName
			marker++
			fmt.Fprintf(&sb, "#SERVICE 1:64:%x:0:0:0:0:0:0:0::%s\n#DESCRIPTION %s\n", marker, e2Name(p.catName), e2Name(p.catName))
		}
		n := e2Name(p.s.Name)
		fmt.Fprintf(&sb, "#SERVICE 4097:%s:%s:%s\n#DESCRIPTION %s\n", e2Ref(*p.s), e2Escape(link(*p.s)), n, n)
	}
	return sb.String()
}

// e2Ref is a channel's service reference after the service type (nine
// fields): its Custom Channel SID (#102) when that is a service reference
// ("1:0:19:2B66:3F3:1:C00000:0:0:0", the receiver then shows the guide of
// that satellite service) or a hex service id; else the channel id as the
// service id.
func e2Ref(s store.Stream) string {
	sid := strings.TrimSuffix(strings.TrimSpace(s.EngineOptions.CustomSID), ":")
	if f := strings.Split(sid, ":"); len(f) == 10 && allHex(f) {
		return strings.ToUpper(strings.Join(f[1:], ":"))
	}
	if sid != "" && len(sid) <= 8 && allHex([]string{sid}) {
		return "0:1:" + strings.ToUpper(sid) + ":0:0:0:0:0:0"
	}
	return fmt.Sprintf("0:1:%X:0:0:0:0:0:0", s.ID)
}

func allHex(fields []string) bool {
	for _, f := range fields {
		if f == "" {
			return false
		}
		for _, c := range f {
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
	}
	return true
}

// enigmaScript wraps the bouquet in an installer for the receiver.
func enigmaScript(file, bouquet string) string {
	// The bouquet is a quoted heredoc: nothing in channel names is expanded.
	return "#!/bin/sh\n" +
		"# IPTVOS channel list for Enigma2. Run on the receiver (telnet / SSH):\n" +
		"#   wget -qO- \"<this URL>\" | sh\n" +
		"set -e\n" +
		"cat > /etc/enigma2/" + file + " <<'IPTVOS_BOUQUET_END'\n" +
		bouquet +
		"IPTVOS_BOUQUET_END\n" +
		"grep -q '\"" + file + "\"' /etc/enigma2/bouquets.tv 2>/dev/null || " +
		"echo '#SERVICE 1:7:1:0:0:0:0:0:0:0:FROM BOUQUET \"" + file + "\" ORDER BY bouquet' >> /etc/enigma2/bouquets.tv\n" +
		"wget -qO- 'http://127.0.0.1/web/servicelistreload?mode=2' >/dev/null 2>&1 || true\n" +
		"echo 'IPTVOS: channel list installed – " + file + "'\n"
}
