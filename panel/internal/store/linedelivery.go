package store

import "slices"

// How a line is served. The three settings are rules a line follows its
// package for until it gets a value of its own (linerules.go).
//
// The stream server a line prefers: its viewers go there when the server can
// take them (it carries the channel or the title, is not away, drained or
// full, and its own rule lets the viewer in); otherwise the server is chosen
// as for any line (streamlink/prefer.go).
//
// The output formats a line's players may ask for (OutFormats), empty: all.
// A MAG line plays on its box whatever the list says.
//
// The rule when all connections of the line are in use (ConnRules). With
// every rule a viewer's own next channel or title takes the place of the one
// the same address played before, as it always did (streamlink/zap.go).

// The output formats.
const (
	FormatTS     = "ts"     // MPEG-TS links (apps, players, playlists)
	FormatHLS    = "hls"    // HLS links
	FormatPlayer = "player" // the portal of set-top boxes and the web player
)

// OutFormats are the formats a line can be limited to, in the order they
// are kept.
var OutFormats = []string{FormatTS, FormatHLS, FormatPlayer}

// The rules for a line whose connections are all in use.
const (
	ConnRefuse   = "refuse"    // the new connection is refused
	ConnNewest   = "newest"    // the new one plays, the connection opened first ends
	ConnLongest  = "longest"   // the new one plays, the address that watched longest ends
	ConnHome     = "home"      // connections from one address at a time; another address is refused
	ConnHomeMove = "home_move" // … another address plays, and the first one ends
)

// ConnRules are the values of conn_rule.
var ConnRules = []string{ConnRefuse, ConnNewest, ConnLongest, ConnHome, ConnHomeMove}

// CleanFormats puts a list of formats in order: nil when one is unknown;
// every format (or none) is the empty list, "all".
func CleanFormats(in []string) ([]string, bool) {
	out := []string{}
	for _, f := range OutFormats {
		if slices.Contains(in, f) {
			out = append(out, f)
		}
	}
	for _, f := range in {
		if !slices.Contains(OutFormats, f) {
			return nil, false
		}
	}
	if len(out) == len(OutFormats) {
		out = []string{}
	}
	return out, true
}

// Plays reports whether a line limited to formats may be played as format.
func Plays(formats []string, format string) bool {
	return len(formats) == 0 || slices.Contains(formats, format)
}
