package store

import (
	"time"
)

// StartAttempt is a start of a channel on one stream server (IPT-152, #82):
// how it ended, and why not (streamlink keeps them in engine_start_attempts).
// The panel shows the newest failure of each server of a channel that is down.
type StartAttempt struct {
	StreamID int64 `json:"stream_id"`
	Server   int   `json:"server"` // 0: the main server, -1: a server the panel does not know
	// ServerName names the stream server (#82).
	ServerName string    `json:"server_name,omitempty"`
	At         time.Time `json:"at"`
	Since      time.Time `json:"since"`             // the first of the same outcome in a row (At: the last)
	Repeats    int       `json:"repeats,omitempty"` // how many in a row
	OK         bool      `json:"ok"`
	Reason     string    `json:"reason,omitempty"`  // Start* (the panel translates it); "" when it worked
	Detail     string    `json:"detail,omitempty"`  // the server's own words (FFmpeg's last line, an HTTP status …)
	Cleared    bool      `json:"cleared,omitempty"` // the path sync reached the server again: no longer why it is down
}

// Reasons of a failed start (StartAttempt.Reason).
const (
	StartWarmTimeout   = "warmup_timeout"     // the channel did not answer within the warm-up's 30 s
	StartUnreachable   = "server_unreachable" // no connection to the server
	StartNoServer      = "no_server"          // no server address known
	StartProviderLimit = "provider_limit"     // the provider has no free connection (409)
	StartProviderOff   = "provider_disabled"  // every source is a disabled provider's
	StartRestartFailed = "restart_failed"     // the server refused the restart (Detail)

	// FFmpeg could not use the source (Detail: its last line) – sorted by
	// what it said (streamlink/starts.go).
	StartIngestFailed      = "ingest_failed"       // something else, or it said nothing
	StartProviderAuth      = "provider_auth"       // HTTP 401: the login was refused
	StartProviderForbidden = "provider_forbidden"  // HTTP 403: blocked (the server's IP, its country) or the line expired
	StartProviderRateLimit = "provider_rate_limit" // HTTP 429: too many requests
	StartSourceGone        = "source_gone"         // HTTP 404 / 410: no such channel at the provider
	StartSourceHTTP        = "source_http"         // another HTTP 4xx
	StartSourceServerError = "source_server_error" // HTTP 5xx: the provider's server failed
	StartSourceRefused     = "source_refused"      // connection refused / reset / no route: down, or blocking the server
	StartSourceTimeout     = "source_timeout"      // no answer in time: down, or blocking the server
	StartSourceDNS         = "source_dns"          // the provider's host name does not resolve
	StartDemuxFailed       = "demux_failed"        // it answered, but not with a stream FFmpeg could read
)

// startsKept is how many start attempts a channel keeps (and the newest of
// each server).
const startsKept = 10
