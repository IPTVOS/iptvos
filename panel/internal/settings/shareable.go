package settings

import "strconv"

// shareableText are the text settings whose value says how the panel is set
// up and nothing about who runs it: no name, no address, no path, no text
// the operator wrote.
var shareableText = map[string]bool{"default_lang": true, "timezone": true, "update_channel": true, "playlist_links": true, "playlist_url_style": true,
	"country_mode": true, "country_list": true, "share_action": true, "default_adult_mode": true, "default_content_language": true, "vod_listing": true,
	"vpn_detection": true, "stream_ts_output": true, "stream_hls_mode": true}

// Shareable tells whether a stored setting may leave the panel in a support
// bundle as it is: switches and numbers, and the text settings named above.
// Of a key this package does not know only a number or a switch passes.
// Everything else (names, addresses, paths, keys, texts) does not.
func Shareable(key, value string) bool {
	if f, ok := fields[key]; ok {
		return f.k != kText || shareableText[key]
	}
	switch value {
	case "", "on", "off", "true", "false", "1", "0":
		return true
	}
	if len(value) > 12 {
		return false
	}
	_, err := strconv.ParseFloat(value, 64)
	return err == nil
}
