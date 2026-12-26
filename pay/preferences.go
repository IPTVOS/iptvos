package main

import "net/http"

// Personal formatting never changes the currency, reporting window or invoice.
type displayPreferences struct {
	Locale string `json:"locale"`
	Zone   string `json:"zone"`
	Clock  string `json:"clock"`
}

func (p displayPreferences) valid() bool {
	switch p.Locale {
	case "en-GB", "en-US", "de-DE", "tr-TR", "fr-FR", "es-ES":
	default:
		return false
	}
	return (p.Zone == "device" || p.Zone == "UTC") && (p.Clock == "12" || p.Clock == "24")
}

func (p displayPreferences) display() displayPreferences {
	if !p.valid() {
		return displayPreferences{"en-GB", "device", "24"}
	}
	return p
}

func (c *console) saveDisplay(s *server, principal operator, r *http.Request) (any, error) {
	var in displayPreferences
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	if !in.valid() {
		return nil, bad("display", "Choose a date format, clock and time zone.")
	}
	if !c.authMu.TryLock() {
		return nil, busy
	}
	defer c.authMu.Unlock()
	c.mu.Lock()
	sess, ok := c.sessions[sessionID(r)]
	c.mu.Unlock()
	if !ok || sess.User != principal || !s.now().Before(sess.Expires) {
		return nil, denied
	}
	sec := s.security(principal)
	if sec.Binding != "" && sec.Binding != identityBinding(principal) {
		return nil, denied
	}
	sec.Display = in
	if err := s.j.put(securityKey(principal), sec); err != nil {
		return nil, err
	}
	return in, nil
}
