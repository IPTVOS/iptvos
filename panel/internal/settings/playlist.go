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
