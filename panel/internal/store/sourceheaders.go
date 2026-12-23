package store

import (
	"errors"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/internal/engine/source"
)

// Limits of streams.source_headers.
const (
	MaxSourceHeaders     = 16
	maxSourceHeaderName  = 64
	maxSourceHeaderValue = 1024
)

// ErrSourceHeaders: a header the stream servers would not send.
var ErrSourceHeaders = errors.New("source_headers: at most 16 headers, a token name (no Host, Connection or other hop header; User-Agent and Referer have their own fields), a value of at most 1024 characters without control characters")

// SourceHeaderAllowed checks one extra request header of a channel's sources
// by the stream engine's own rule (source.Spec.Validate: a token name, no hop
// or framing header, no control characters in the value). User-Agent and
// Referer are not taken here: the channel has its own fields for them.
func SourceHeaderAllowed(name, value string) bool {
	if name == "" || len(name) > maxSourceHeaderName || len(value) > maxSourceHeaderValue {
		return false
	}
	switch http.CanonicalHeaderKey(name) {
	case "User-Agent", "Referer":
		return false
	}
	return source.Spec{URL: "http://source.invalid/", Headers: map[string]string{name: value}}.Validate() == nil
}

// CleanSourceHeaders trims names and values and checks every header; it
// returns the headers with canonical names, or ErrSourceHeaders.
func CleanSourceHeaders(in map[string]string) (map[string]string, error) {
	if len(in) > MaxSourceHeaders {
		return nil, ErrSourceHeaders
	}
	out := make(map[string]string, len(in))
	for k, v := range in {
		k, v = strings.TrimSpace(k), strings.TrimSpace(v)
		if !SourceHeaderAllowed(k, v) {
			return nil, ErrSourceHeaders
		}
		out[http.CanonicalHeaderKey(k)] = v
	}
	return out, nil
}
