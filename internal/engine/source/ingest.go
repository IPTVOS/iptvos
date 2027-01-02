package source

import (
	"fmt"
	"net/netip"
	"strings"
	"time"
)

// An own encoder's source (internal/engine/ingest): the operator's encoder
// sends the stream to this server, which only listens. The source itself
// says no more than the protocol, so a new key is not another source; what
// the encoder must show is the channel's (Ingest).
const (
	IngestSRT  = "ingest:srt"
	IngestRTMP = "ingest:rtmp"
)

// IsIngest tells whether a source URL is an own encoder's.
func IsIngest(rawURL string) bool {
	return len(rawURL) >= 7 && strings.EqualFold(rawURL[:7], "ingest:")
}

// IngestProto is the protocol of an own encoder's source, "srt" or "rtmp"
// ("": neither).
func IngestProto(rawURL string) string {
	switch strings.ToLower(rawURL) {
	case IngestSRT:
		return "srt"
	case IngestRTMP:
		return "rtmp"
	}
	return ""
}

// The limits of Ingest.
const (
	IngestKeyMin        = 16
	IngestKeyMax        = 64
	IngestPassphraseMin = 10 // SRT's own limits
	IngestPassphraseMax = 79
	IngestLatencyMax    = 8 * time.Second
	IngestAllowMax      = 32
)

// Ingest is what a channel's own encoder must show to be let in. Only the
// server the encoder sends to has it.
type Ingest struct {
	// Key names the channel on the server's shared port: SRT's streamid,
	// RTMP's stream key. Letters, digits, '-' and '_'.
	Key string `json:"key"`
	// Passphrase encrypts SRT (AES; "": not encrypted, and an encrypted
	// sender is refused). RTMP has none.
	Passphrase string `json:"passphrase,omitempty"`
	// LatencyMS is SRT's receive latency: how long a lost packet may take to
	// come again (0: 120 ms, or more when the sender asks for more).
	LatencyMS int `json:"latency_ms,omitempty"`
	// Allow: only senders from these addresses or networks (CIDR) are let
	// in (empty: from everywhere).
	Allow []string `json:"allow,omitempty"`
}

// Validate checks the settings.
func (g Ingest) Validate() error {
	if len(g.Key) < IngestKeyMin || len(g.Key) > IngestKeyMax || strings.ContainsFunc(g.Key, func(r rune) bool {
		return !(r >= 'a' && r <= 'z' || r >= 'A' && r <= 'Z' || r >= '0' && r <= '9' || r == '-' || r == '_')
	}) {
		return fmt.Errorf("an encoder's key has %d to %d letters, digits, '-' or '_'", IngestKeyMin, IngestKeyMax)
	}
	if n := len(g.Passphrase); n != 0 && (n < IngestPassphraseMin || n > IngestPassphraseMax) {
		return fmt.Errorf("an SRT passphrase has %d to %d characters", IngestPassphraseMin, IngestPassphraseMax)
	}
	if g.LatencyMS < 0 || time.Duration(g.LatencyMS)*time.Millisecond > IngestLatencyMax {
		return fmt.Errorf("latency_ms must be 0 to %d", IngestLatencyMax.Milliseconds())
	}
	if len(g.Allow) > IngestAllowMax {
		return fmt.Errorf("at most %d allowed addresses", IngestAllowMax)
	}
	for _, a := range g.Allow {
		if _, err := ParseAllow(a); err != nil {
			return err
		}
	}
	return nil
}

// ParseAllow reads an address or a network of Ingest.Allow.
func ParseAllow(s string) (netip.Prefix, error) {
	if p, err := netip.ParsePrefix(s); err == nil {
		return p.Masked(), nil
	}
	a, err := netip.ParseAddr(s)
	if err != nil || a.Zone() != "" {
		return netip.Prefix{}, fmt.Errorf("%q is not an IP address or network", s)
	}
	a = a.Unmap()
	return netip.PrefixFrom(a, a.BitLen()), nil
}
