package listformat

import (
	"encoding/json"
	"strings"
)

const (
	textPlain = "text/plain; charset=utf-8"
	shell     = "text/x-shellscript; charset=utf-8"
	crlf      = "\r\n" // the receivers' lists are written on Windows and read with its line ends
)

// The bouquet of an Enigma2 receiver: categories are markers (1:64), a channel
// is a GStreamer service (4097) with the address where a DVB service has its
// path. Current images read the name behind the address; older ones (OE 1.6)
// take everything behind the tenth colon as the address, so they get the
// name in #DESCRIPTION only.
const (
	e2Header  = "#NAME {server}"
	e2Marker  = "#SERVICE 1:64:{n}:0:0:0:0:0:0:0::{group}\n#DESCRIPTION {group}"
	e2Entry   = "#SERVICE 4097:{ref}:{url}:{name}\n#DESCRIPTION {name}"
	e2Entry16 = "#SERVICE 4097:{ref}:{url}\n#DESCRIPTION {name}"
	e2File    = "userbouquet.{server}.tv"
)

// formats is the table, in the order the devices are offered. A key is never
// renamed or reused (see the package comment).
var formats = []Format{
	// players
	{Key: "m3u_plus", Devices: "M3U Plus", File: "playlist.m3u", Mime: "audio/x-mpegurl; charset=utf-8",
		Header: `#EXTM3U url-tvg="{guide}" x-tvg-url="{guide}"`, // players pick the guide up from the header
		Entry:  `#EXTINF:-1 tvg-chno="{num}" tvg-id="{epg}" tvg-name="{name}" tvg-logo="{logo}" group-title="{group}"{extra},{title}` + "\n{url}",
		Text:   Quoted, Link: Quoted},
	{Key: "m3u", Devices: "M3U", File: "playlist.m3u", Mime: "audio/x-mpegurl; charset=utf-8",
		Header: "#EXTM3U", Entry: "#EXTINF:-1,{title}\n{url}"},

	// Enigma2 receivers
	{Key: "enigma2", Devices: "Enigma2", Hint: "bouquet", File: e2File, Mime: textPlain,
		Header: e2Header, Group: e2Marker, Entry: e2Entry, Text: e2Name, Link: e2Link, LiveOnly: true},
	{Key: "dreambox", Devices: "Dreambox", Hint: "bouquet", File: e2File, Mime: textPlain,
		Header: e2Header, Group: e2Marker, Entry: e2Entry, Text: e2Name, Link: e2Link, LiveOnly: true},
	{Key: "enigma22_script", Devices: "Enigma2, install script", Hint: "script", File: "iptvos-enigma2.sh", Mime: shell,
		Of: "enigma2", Script: enigmaScript},
	{Key: "enigma16", Devices: "Enigma2, older images (OE 1.6)", Hint: "bouquet", File: e2File, Mime: textPlain, Offered: true,
		Header: e2Header, Group: e2Marker, Entry: e2Entry16, Text: e2Name, Link: e2Link, LiveOnly: true},
	{Key: "enigma216_script", Devices: "Enigma2, older images (OE 1.6), install script", Hint: "script", File: "iptvos-enigma2.sh", Mime: shell, Offered: true,
		Of: "enigma16", Script: enigmaScript},
	{Key: "gigablue", Devices: "GigaBlue", Hint: "bouquet", File: e2File, Mime: textPlain, Offered: true,
		Header: e2Header, Group: e2Marker, Entry: e2Entry16, Text: e2Name, Link: e2Link, LiveOnly: true},

	// other receivers, by name: one file, loaded from a USB stick or over the
	// network. The label names the brands the file is for.
	{Key: "ariva", Devices: "Ariva", Hint: "file", File: "ariva_{user}.txt", Mime: textPlain, Offered: true,
		Entry: "{name},{url}", Text: noComma, EOL: crlf},
	{Key: "fps", Devices: "Fortec, Prifix, Starport", Hint: "file", File: "Royal.cfg", Mime: textPlain, Offered: true,
		Entry: "IPTV: { {name} } { {url} }", Text: noBraces, EOL: crlf},
	{Key: "gst", Devices: "Geant, Hyper, Qmax, Royal, Starsat, Tiger", Hint: "file", File: "{user}_list.txt", Mime: textPlain, Offered: true,
		Entry: "I: {url} {name}", EOL: crlf},
	{Key: "mediastar", Devices: "MediaStar, StarLive 4", Hint: "file", File: "tvlist.txt", Mime: textPlain, Offered: true,
		Entry: "{name} {url}", EOL: crlf},
	{Key: "octagon", Devices: "Octagon", Hint: "file", File: "internettv.feed", Mime: textPlain, Offered: true,
		Entry: "[TITLE]\n{name}\n[URL]\n{url}\n[DESCRIPTION]\nIPTV\n[TYPE]\nLive", Text: noBrackets, EOL: crlf},
	{Key: "octagon_script", Devices: "Octagon, install script", Hint: "script", File: "iptvos-octagon.sh", Mime: shell, Offered: true,
		Of: "octagon", Script: octagonScript},
	{Key: "revosun", Devices: "Revolution, Sunplus", Hint: "file", File: "network_iptv.cfg", Mime: textPlain, Offered: true,
		Entry: "IPTV: { {name} } { {url} }", Text: noBraces, EOL: crlf},
	// Spark: the attributes are those of the receiver's own file. Its pictures
	// are files on the receiver, so an entry names none.
	{Key: "spark", Devices: "Spark", Hint: "file", File: "webtv_usr.xml", Mime: "text/xml; charset=utf-8", Offered: true,
		Header: `<?xml version="1.0"?>` + "\n<webtvs>",
		Entry:  `<webtv title="{name}" urlkey="0" url="{url}" description="" iconsrc="" iconsrc_b="" group="0" type="0" />`,
		Footer: "</webtvs>", Text: xmlAttr, Link: xmlAttr, EOL: crlf},
	{Key: "starlivev3", Devices: "StarLive 3, AZclass", Hint: "file", File: "iptvlist.txt", Mime: textPlain, Offered: true,
		Entry: "{name},{url}", Text: noComma, EOL: crlf},
	{Key: "starlivev5", Devices: "StarLive 5", Hint: "file", File: "channel.jason", Mime: "application/json", Offered: true, // the receiver asks for this spelling
		Header: `{"iptvstreams_list":{"@version":1,"group":{"name":"IPTV","channel":[`,
		Entry:  `{"name":{name},"icon":{logo},"stream_url":{url},"stream_type":0}`,
		Footer: "]}}}", Sep: ",", Text: jsonString, Link: jsonString},
	{Key: "zorro", Devices: "Zorro", Hint: "file", File: "iptv.cfg", Mime: textPlain, Offered: true,
		Header: "<NETDBS_TXT_VER_1>", Entry: "IPTV: { {name} } { {url} } -HIDE_URL", Text: noBraces, EOL: crlf},

	// for receivers that are not named above
	{Key: "webtvlist", Devices: "Web TV list (name and address on two lines)", Hint: "file", File: "webtv list.txt", Mime: textPlain, Offered: true,
		Entry: "Channel name:{name}\nURL:{url}", Footer: "[Webtv channel END]", EOL: crlf},
	{Key: "simple", Devices: "Plain list (address, then name)", Hint: "file", File: "simple_{user}.txt", Mime: textPlain, Offered: true,
		Entry: "{url} #Name: {name}", EOL: crlf},
}

// ---- what a name may not do --------------------------------------------------

// bad: the characters that end a line or hide text on a device.
func bad(c rune) bool { return c < 0x20 || c == 0x7f || c == 0x2028 || c == 0x2029 || c == 0x85 }

// OneLine keeps a name on one line, free of control characters: a name could
// otherwise add entries to a list.
func OneLine(s string) string {
	if strings.IndexFunc(s, bad) < 0 {
		return s
	}
	return strings.Map(func(c rune) rune {
		if bad(c) {
			return ' '
		}
		return c
	}, s)
}

// Quoted is a value inside the double quotes of an #EXTINF attribute.
func Quoted(s string) string { return strings.ReplaceAll(OneLine(s), `"`, "'") }

// swap is OneLine with some characters replaced: those that separate the
// fields of a format.
func swap(oldnew ...string) func(string) string {
	r := strings.NewReplacer(oldnew...)
	return func(s string) string { return strings.TrimSpace(r.Replace(OneLine(s))) }
}

var (
	noComma    = swap(",", " ")
	noBraces   = swap("{", "(", "}", ")")
	noBrackets = swap("[", "(", "]", ")") // a line that starts with "[" is a tag of the feed
	e2Name     = swap(":", " ")           // ":" separates the fields of a service line
)

// e2Link escapes an address for a #SERVICE line.
func e2Link(u string) string { return strings.ReplaceAll(OneLine(u), ":", "%3a") }

var xmlEsc = strings.NewReplacer("&", "&amp;", "<", "&lt;", ">", "&gt;", `"`, "&quot;", "'", "&apos;")

func xmlAttr(s string) string { return xmlEsc.Replace(OneLine(s)) }

// jsonString is the whole JSON string, quotes included.
func jsonString(s string) string {
	b, _ := json.Marshal(s)
	return string(b)
}

// ---- scripts ----------------------------------------------------------------

// heredoc writes body to path on the device. The body is quoted, so the shell
// expands nothing in it, and it cannot end early: the word that ends it is
// one no line of the body is.
func heredoc(path, body string) string {
	end := "IPTVOS_LIST_END"
	for hasLine(body, end) {
		end += "_"
	}
	if body != "" && !strings.HasSuffix(body, "\n") {
		body += "\n"
	}
	return "cat > " + path + " <<'" + end + "'\n" + body + end + "\n"
}

func hasLine(body, line string) bool {
	for l := range strings.SplitSeq(body, "\n") {
		if strings.TrimRight(l, "\r") == line {
			return true
		}
	}
	return false
}

// enigmaScript installs the bouquet on an Enigma2 receiver: the file, its
// entry in bouquets.tv, and a reload of the lists. file is made of a-z, 0-9,
// "_" and "." only (FileName).
func enigmaScript(file, bouquet string) string {
	return "#!/bin/sh\n" +
		"# IPTVOS channel list for Enigma2. Run on the receiver (telnet / SSH):\n" +
		"#   wget -qO- '<this URL>' | sh\n" +
		"set -e\n" +
		heredoc("/etc/enigma2/"+file, bouquet) +
		"grep -q '\"" + file + "\"' /etc/enigma2/bouquets.tv 2>/dev/null || " +
		"echo '#SERVICE 1:7:1:0:0:0:0:0:0:0:FROM BOUQUET \"" + file + "\" ORDER BY bouquet' >> /etc/enigma2/bouquets.tv\n" +
		"wget -qO- 'http://127.0.0.1/web/servicelistreload?mode=2' >/dev/null 2>&1 || true\n" +
		"echo 'IPTVOS: channel list installed – " + file + "'\n"
}

// octagonScript writes the feed where an Octagon receiver reads it, with the
// line ends of the receiver.
func octagonScript(_, feed string) string {
	return "#!/bin/sh\n" +
		"# IPTVOS channel list for Octagon receivers. Run on the receiver (telnet):\n" +
		"#   wget -qO- '<this URL>' | sh\n" +
		"set -e\n" +
		heredoc("/var/freetvplus/internettv.feed", strings.ReplaceAll(feed, "\r\n", "\n")) +
		"echo 'IPTVOS: channel list installed'\n"
}
