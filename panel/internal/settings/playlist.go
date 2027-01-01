package settings

import (
	"net/url"
	"strings"
)

// PlaylistURL is the playlist address of a line as the panel hands it out
// (line page, mails, customer area, web player), in the form of Settings ›
// Playlist & API › playlist_url_style:
//
//	xui (default)  {base}/playlist/{username}/{password}/{type}?output=ts
//	legacy         {base}/get.php?username=…&password=…&type=…&output=ts
//
// The server answers both forms whatever the setting. output may be ""
// (no output parameter).
func (v *Values) PlaylistURL(base, username, password, typ, output string) string {
	base = strings.TrimRight(base, "/")
	if v.PlaylistURLStyle == "legacy" {
		q := url.Values{"username": {username}, "password": {password}, "type": {typ}}
		if output != "" {
			q.Set("output", output)
		}
		return base + "/get.php?" + q.Encode()
	}
	link := base + "/playlist/" + url.PathEscape(username) + "/" + url.PathEscape(password) + "/" + url.PathEscape(typ)
	if output != "" {
		link += "?" + url.Values{"output": {output}}.Encode()
	}
	return link
}

// LegacyAPIs names the addresses of older panels (xtream/legacy.go): each has
// the switch legacy_<name> and a count of its uses.
var LegacyAPIs = []string{"panel_api", "enigma2", "epg_path", "player_path"}

// LegacyOn tells whether the address of an older panel is answered.
func (v *Values) LegacyOn(name string) bool {
	switch name {
	case "panel_api":
		return v.LegacyPanelAPI
	case "enigma2":
		return v.LegacyEnigma2
	case "epg_path":
		return v.LegacyEPGPath
	case "player_path":
		return v.LegacyPlayerPath
	}
	return false
}

// LegacyCounter names the cache's counter of an address of an older panel.
func LegacyCounter(name string) string { return "legacy:" + name }
