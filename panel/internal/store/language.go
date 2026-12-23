package store

import "github.com/IPTVOS/iptvos/panel/internal/vodparse"

// nameLanguage is the content language of a category made on the way (a
// stream's category by name, an XUI category): its name's language tag.
func nameLanguage(name, typ string) string {
	if typ == "live" {
		return ""
	}
	return vodparse.GroupLanguage(name)
}
