// Package alert is the shape of a notification: what happened, how bad, for
// whom. Delivering it (Telegram, e-mail, webhooks, the panel's bell) is
// package notify's job – code that only raises events (the player API, the
// streaming side) depends on this package, not on the delivery.
package alert

import "time"

// Event types a channel can subscribe to.
const (
	TypeHealth   = "health"   // server / service problems and recoveries
	TypeStream   = "stream"   // channel on a backup source, all sources failed
	TypeRequests = "requests" // new title request
	TypeReports  = "reports"  // new problem report
	TypeSecurity = "security" // IP banned after failed logins
	TypeLines    = "lines"    // daily list of lines that expire soon
	TypeTickets  = "tickets"  // new support ticket or reseller reply
	TypeBilling  = "billing"  // payment received, order failed
)

// Types lists every event type in display order.
var Types = []string{TypeHealth, TypeStream, TypeBilling, TypeTickets, TypeRequests, TypeReports, TypeSecurity, TypeLines}

// Levels of an event.
const (
	LevelInfo     = "info"
	LevelWarning  = "warning"
	LevelCritical = "critical"
	LevelResolved = "resolved"
)

// Event is one notification. Key and Args form the message (an i18n key in
// the panel's default language).
type Event struct {
	Type   string
	Level  string
	Key    string
	Args   map[string]string
	Link   string        // panel path, e.g. /servers
	Dedupe string        // same value within Window is sent once ("" = always)
	Window time.Duration // default 30 min

	// Incident: what a health or stream problem is about – one incident per
	// key stays open from the first warning or critical alert until a
	// resolved one with the same key, or until it was not raised again for
	// ResolveAfter (0: two hours, below 0: only when resolved). Empty: the
	// Dedupe key.
	Incident     string
	ResolveAfter time.Duration

	// Repeat: a problem alerted before is still there, or is over without
	// anyone waiting to hear it. It keeps its incident and the channel report
	// up to date and is not sent.
	Repeat bool

	// Only: the ids of the notification channels it goes to, of those that
	// take its Type (an alert threshold with channels of its own). Empty:
	// every channel that takes the Type.
	Only []int
}

// Notifier delivers events (notify.Service).
type Notifier interface{ Notify(Event) }

// Send delivers ev when n is set (no notifier: nothing happens).
func Send(n Notifier, ev Event) {
	if n != nil {
		n.Notify(ev)
	}
}
