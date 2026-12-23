package site

import "html/template"

// The icons of the pages, drawn as lines on a 24 px grid (no icon font, no
// request): the icons a feature point can carry (storefront.Icons), the
// kinds of device and the few the layouts need.
var iconPaths = map[string]string{
	"tv":       `<rect x="2" y="5" width="20" height="13" rx="2"/><path d="M8 21h8M12 18v3"/>`,
	"film":     `<rect x="3" y="3" width="18" height="18" rx="2"/><path d="M7 3v18M17 3v18M3 8h4M3 12h18M3 16h4M17 8h4M17 16h4"/>`,
	"bolt":     `<path d="M13 2 4 14h7l-1 8 9-12h-7l1-8z"/>`,
	"shield":   `<path d="M12 2 4 5v6c0 5 3.4 9.3 8 11 4.6-1.7 8-6 8-11V5l-8-3z"/><path d="m9 12 2 2 4-4"/>`,
	"globe":    `<circle cx="12" cy="12" r="10"/><path d="M2 12h20M12 2a15 15 0 0 1 0 20M12 2a15 15 0 0 0 0 20"/>`,
	"devices":  `<rect x="2" y="4" width="14" height="10" rx="1.5"/><path d="M6 18h6M9 14v4"/><rect x="17" y="9" width="5" height="11" rx="1"/>`,
	"clock":    `<circle cx="12" cy="12" r="10"/><path d="M12 6v6l4 2"/>`,
	"headset":  `<path d="M4 14v-2a8 8 0 0 1 16 0v2"/><rect x="2" y="14" width="4" height="6" rx="1.5"/><rect x="18" y="14" width="4" height="6" rx="1.5"/><path d="M20 20c0 1.5-2 2-5 2"/>`,
	"star":     `<path d="m12 2 3.1 6.3 6.9 1-5 4.9 1.2 6.8L12 17.8 5.8 21 7 14.2 2 9.3l6.9-1L12 2z"/>`,
	"wallet":   `<path d="M3 7a2 2 0 0 1 2-2h12v4"/><rect x="3" y="7" width="18" height="13" rx="2"/><path d="M16 13.5h2"/>`,
	"signal":   `<path d="M4 20v-3M9 20v-7M14 20V9M19 20V4"/>`,
	"download": `<path d="M12 3v12M7 10l5 5 5-5M4 21h16"/>`,
	"calendar": `<rect x="3" y="5" width="18" height="16" rx="2"/><path d="M3 10h18M8 3v4M16 3v4"/>`,
	"trophy":   `<path d="M8 4h8v5a4 4 0 0 1-8 0V4z"/><path d="M8 6H4c0 3 1.5 5 4 5M16 6h4c0 3-1.5 5-4 5M12 13v4M8 21h8"/>`,
	"heart":    `<path d="M12 21s-8-5-8-11a4.5 4.5 0 0 1 8-2.8A4.5 4.5 0 0 1 20 10c0 6-8 11-8 11z"/>`,
	"lock":     `<rect x="4" y="11" width="16" height="10" rx="2"/><path d="M8 11V7a4 4 0 0 1 8 0v4"/>`,

	"dev-smarttv":   `<rect x="2" y="4" width="20" height="13" rx="2"/><path d="M7 21h10M12 17v4"/>`,
	"dev-android":   `<rect x="6" y="2" width="12" height="20" rx="2.5"/><path d="M11 18h2"/>`,
	"dev-ios":       `<rect x="4" y="2" width="16" height="20" rx="2.5"/><path d="M10 18h4"/>`,
	"dev-mag":       `<rect x="2" y="9" width="20" height="8" rx="2"/><path d="M6 13h.01M10 13h4M5 20h14"/>`,
	"dev-pc":        `<rect x="3" y="4" width="18" height="12" rx="1.5"/><path d="M2 20h20"/>`,
	"dev-firestick": `<rect x="9" y="2" width="6" height="16" rx="1.5"/><path d="M12 18v4M11 6h2"/>`,

	"menu":    `<path d="M3 6h18M3 12h18M3 18h18"/>`,
	"check":   `<path d="m4 12 5 5L20 6"/>`,
	"arrow":   `<path d="M5 12h14M13 6l6 6-6 6"/>`,
	"chevron": `<path d="m6 9 6 6 6-6"/>`,
	"mail":    `<rect x="2" y="4" width="20" height="16" rx="2"/><path d="m2 7 10 7 10-7"/>`,
	"send":    `<path d="M22 2 11 13M22 2l-7 20-4-9-9-4 20-7z"/>`,
	"chat":    `<path d="M21 12a9 9 0 0 1-13.5 7.8L3 21l1.2-4.5A9 9 0 1 1 21 12z"/>`,
	"coin":    `<circle cx="12" cy="12" r="10"/><path d="M9.5 8h4a2 2 0 0 1 0 4h-4zM9.5 12h4.5a2 2 0 0 1 0 4H9.5zM9.5 8v8M11 6v2M13 6v2M11 16v2M13 16v2"/>`,
	"bank":    `<path d="M3 10 12 4l9 6M5 10v8M9.5 10v8M14.5 10v8M19 10v8M3 21h18"/>`,
	"users":   `<path d="M16 21v-2a4 4 0 0 0-4-4H6a4 4 0 0 0-4 4v2"/><circle cx="9" cy="7" r="4"/><path d="M22 21v-2a4 4 0 0 0-3-3.9M16 3.1a4 4 0 0 1 0 7.8"/>`,
}

// icon draws an icon (a star for a name it does not know).
func icon(name string) template.HTML {
	p, ok := iconPaths[name]
	if !ok {
		p = iconPaths["star"]
	}
	return template.HTML(`<svg class="sf-ico" viewBox="0 0 24 24" width="24" height="24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true" focusable="false">` + p + `</svg>`)
}

// stars writes n of five stars as text.
func stars(n int) string {
	if n < 0 {
		n = 0
	}
	if n > 5 {
		n = 5
	}
	return "★★★★★"[:3*n] + "☆☆☆☆☆"[:3*(5-n)]
}
