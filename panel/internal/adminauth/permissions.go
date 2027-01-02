package adminauth

import (
	"strings"
)

// Staff accounts with the role "staff" get rights per area of the panel
// instead of all of them: none, read or write. The area of a request comes
// from its API path; paths without an area are refused (safe default).

// Areas lists the permission areas in display order.
var Areas = []string{"lines", "channels", "vod", "support", "connections", "servers", "accounts", "billing", "storefronts", "settings", "audit"}

// areaOfPrefix maps /api/admin/<prefix>/… to areas. "monitor" (dashboard,
// statistics) is readable by every staff account.
var areaOfPrefix = map[string][]string{
	"dashboard": {"monitor"}, "stats": {"monitor"}, "statistics": {"monitor"}, "health": {"monitor"}, "inbox": {"monitor"},
	"features": {"monitor"}, "docs": {"monitor"}, // the plan's features and the release notes: read by every page
	"lines": {"lines"}, "packages": {"lines"}, "addons": {"lines"}, "customers": {"lines"}, "restream": {"lines"},
	"newsletters": {"lines"}, "newsletter-templates": {"lines"}, // the newsletter goes to the customers
	"cards":   {"lines"}, // announcements and the renewal reminder over the picture: to the lines' viewers
	"streams": {"channels"}, "categories": {"channels"}, "bouquets": {"channels"}, "catalog": {"channels"}, "providers": {"channels"},
	"epg": {"channels"}, "logos": {"channels"}, "import": {"channels"}, "transcode-profiles": {"channels"},
	"adult": {"vod"}, "vod": {"vod"}, "titles": {"vod"}, "playout": {"vod"},
	"lookup":   {"vod", "support"}, // title search: answering requests
	"requests": {"support"}, "reports": {"support"}, "tickets": {"support"},
	"connections": {"connections"},
	"system":      {"servers"}, "servers": {"servers"}, "engine": {"servers"}, "ops-incidents": {"servers"},
	"accounts": {"accounts"}, "reseller-reports": {"accounts"}, "reseller-groups": {"accounts"}, "webhooks": {"settings"},
	"billing": {"billing"}, "shop": {"billing"},
	"storefronts": {"storefronts", "billing"}, "storefront-demo-images": {"storefronts", "billing"}, "storefront-settings": {"storefronts", "billing"}, // the shops: their own right, or the payments'
	"settings": {"settings"}, "apps": {"settings"}, "integrations": {"settings"}, "notify": {"settings"}, "logs": {"settings"}, "netguard": {"settings"}, "maintenance": {"settings", "servers"},
	"vpn": {"settings"}, "domains": {"settings"}, "security": {"settings"}, "origin": {"settings"}, "email-guard": {"settings"},
	"mail-settings": {"settings"}, "mail-templates": {"settings"}, "status-clips": {"settings"}, "tools": {"settings"},
	"modules": {"monitor"}, "move": {"monitor"}, "geo": {"monitor"}, "whmcs-module": {"monitor"}, // read by every page, or by the account's own page (Move to another server itself is the owner's)
	"trials": {"lines"}, "restream-packages": {"lines"}, "fingerprint": {"lines"},
	"start-passes": {"channels"}, // the progress of "start channels"
	"plans":        {"billing"}, "account-plans": {"billing"},
	"status-page": {"settings"},
	"access-text": {"settings"}, // the text "Copy access" gives for a line
	"audit":       {"audit"},
	// the events of all channels and servers: who may read either; the alert
	// thresholds belong to the notifications; the logs to the servers; the
	// support bundle is the owner's (its route says so)
	"events": {"channels", "servers"}, "alert-rules": {"settings"}, "server-logs": {"servers"}, "support-bundle": {"settings"},
}

// areaOfPart: a part of a prefix (<prefix>/<next>) that belongs to other areas.
var areaOfPart = map[string][]string{
	"tickets/mailbox":       {"settings"},           // Settings › E-mail
	"origin/upload":         {"monitor"},            // every page that sends a file asks whether Cloudflare in front takes it
	"status-page/incidents": {"support", "servers"}, // the public updates; servers: only of incidents the status watch opened (admin/statuspage.go)
	"status-page/notes":     {"servers"},            // for the customers of a network, from Monitor › Reach (admin/statusnotes.go)
}

// alsoReads: areas that may read (never change) a list of another area,
// because their own pages choose from it: a line and a package have bouquets,
// an account gets an unlimited plan, a maintenance window has components.
var alsoReads = map[string][]string{
	"bouquets": {"lines"}, "categories": {"lines", "vod"}, "plans": {"accounts"}, "status-page": {"servers"},
}

// areaOfV1 maps /api/v1/<prefix>/… (Reseller API v1) to areas.
var areaOfV1 = map[string][]string{
	"ping": {"monitor"}, "credits": {"monitor"}, "lines": {"lines"}, "packages": {"lines"}, "addons": {"lines"},
	"whmcs-module": {"lines"}, "storefront": {"storefronts", "billing"}, "sso": {"lines"},
	"resellers": {"accounts"}, "connections": {"connections"},
	"channels": {"channels"}, "bouquets": {"channels", "lines"}, "categories": {"channels", "vod", "lines"},
	"titles": {"vod"}, "stats": {"monitor"}, "servers": {"servers"},
}

// AreasOf returns the areas an admin API path belongs to (nil = none).
func AreasOf(path string) []string {
	if rest, ok := strings.CutPrefix(path, "/api/v1/"); ok {
		prefix, _, _ := strings.Cut(rest, "/")
		return areaOfV1[prefix]
	}
	rest, ok := strings.CutPrefix(path, "/api/admin/")
	if !ok {
		return nil
	}
	if titleFile(rest) {
		return []string{"servers", "vod"}
	}
	if channelEncoder(rest) {
		return []string{"channels"}
	}
	prefix, rest, _ := strings.Cut(rest, "/")
	part, _, _ := strings.Cut(rest, "/")
	if areas, ok := areaOfPart[prefix+"/"+part]; ok {
		return areas
	}
	return areaOfPrefix[prefix]
}

// titleFile: what the page of a movie or series does with one file of it:
// engine/vod/<id> (delete), …/check and …/use. Importing, moving and the
// settings of the stream servers' library stay with the servers.
func titleFile(path string) bool {
	id, ok := strings.CutPrefix(path, "engine/vod/")
	if !ok {
		return false
	}
	id, action, _ := strings.Cut(id, "/")
	return id != "" && strings.Trim(id, "0123456789") == "" && (action == "" || action == "check" || action == "use")
}

// channelEncoder: a channel's own encoder (engine/channels/<id>/ingest and
// below): its state, its settings and its key are the channel's, like its
// sources, and not the stream servers'.
func channelEncoder(path string) bool {
	id, ok := strings.CutPrefix(path, "engine/channels/")
	if !ok {
		return false
	}
	id, rest, _ := strings.Cut(id, "/")
	action, _, _ := strings.Cut(rest, "/")
	return id != "" && strings.Trim(id, "0123456789") == "" && action == "ingest"
}

// ValidPermission reports whether a permission value is known.
func ValidPermission(v string) bool { return v == "" || v == "none" || v == "read" || v == "write" }

// staffAllows checks a staff account's permissions for a request.
func staffAllows(perms map[string]string, path string, write bool) bool {
	for _, area := range AreasOf(path) {
		if area == "monitor" {
			if !write {
				return true
			}
			continue
		}
		switch perms[area] {
		case "write":
			return true
		case "read":
			if !write {
				return true
			}
		}
	}
	if rest, ok := strings.CutPrefix(path, "/api/admin/"); ok && !write {
		list, rest, _ := strings.Cut(rest, "/")
		if part, _, _ := strings.Cut(rest, "/"); areaOfPart[list+"/"+part] != nil {
			return false
		}
		for _, area := range alsoReads[list] {
			if perms[area] == "read" || perms[area] == "write" {
				return true
			}
		}
	}
	return false
}

// Sees reports whether the account may read an area (staff with custom rights:
// its own right; every other role: yes). For what a response may include, such
// as a menu count; the routes themselves are checked by area in the middleware.
func (p *Principal) Sees(area string) bool {
	if p == nil {
		return false
	}
	if p.Role != "staff" || p.Admin == nil {
		return true
	}
	v := p.Admin.Permissions[area]
	return v == "read" || v == "write"
}

// Writes reports whether the account's area rights let it change an area. Only
// for telling areas apart where a route is open to several; whether the role
// may write at all is checked in the middleware.
func (p *Principal) Writes(area string) bool {
	return p != nil && (p.Role != "staff" || p.Admin == nil || p.Admin.Permissions[area] == "write")
}

// cleanPermissions validates area rights and drops "none" entries.
func cleanPermissions(in map[string]string) (map[string]string, string) {
	known := map[string]bool{}
	for _, a := range Areas {
		known[a] = true
	}
	out := map[string]string{}
	for area, v := range in {
		if !known[area] {
			return nil, "unknown area " + area
		}
		if !ValidPermission(v) {
			return nil, "permission must be none, read or write"
		}
		if v == "read" || v == "write" {
			out[area] = v
		}
	}
	return out, ""
}
