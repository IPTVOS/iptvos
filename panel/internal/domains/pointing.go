package domains

import (
	"context"
	"net"
	"slices"
	"strings"
	"time"
)

// A reseller's own domain points at Main only (owner, 20 Dec 2026: "Bayi =>
// sadece Main domaine CNAME çakar.. MAİNDEN herşey çalışmalı"): a CNAME
// record to one of Main's names, or an A record to Main's address when Main
// has no name. CheckPointing tells whether it does.

// Pointing states.
const (
	PointOK      = "ok"      // it reaches Main (by its CNAME or its addresses)
	PointWrong   = "wrong"   // it resolves, but not to Main
	PointMissing = "missing" // no DNS record
	PointUnknown = "unknown" // Main's names and addresses are not known: nothing to compare with
)

// Pointing is where a domain points.
type Pointing struct {
	State string `json:"state"`
	// CNAME: the name its CNAME record leads to (the end of the chain); ""
	// when it has none (A/AAAA records of its own).
	CNAME string `json:"cname,omitempty"`
	// IPs: the addresses it resolves to.
	IPs []string `json:"ips"`
}

// Resolver looks names up (net.DefaultResolver; tests give their own).
type Resolver interface {
	LookupHost(ctx context.Context, host string) ([]string, error)
	LookupCNAME(ctx context.Context, host string) (string, error)
}

// CheckPointing tells whether host points at Main: its CNAME leads to one of
// targets (Main's names), or it resolves to one of ips (Main's addresses)
// or to an address of one of targets.
func CheckPointing(ctx context.Context, r Resolver, host string, targets, ips []string) Pointing {
	ctx, cancel := context.WithTimeout(ctx, 10*time.Second)
	defer cancel()
	host = HostOnly(host)
	addrs, err := r.LookupHost(ctx, host)
	if err != nil || len(addrs) == 0 {
		return Pointing{State: PointMissing, IPs: []string{}}
	}
	p := Pointing{IPs: addrs}
	if c, err := r.LookupCNAME(ctx, host); err == nil {
		if c = HostOnly(c); c != "" && c != host {
			p.CNAME = c
		}
	}
	if p.CNAME != "" && slices.Contains(targets, p.CNAME) {
		p.State = PointOK
		return p
	}
	want := slices.Clone(ips)
	for _, t := range targets {
		if t == host {
			continue
		}
		if a, err := r.LookupHost(ctx, t); err == nil {
			want = append(want, a...)
		}
	}
	switch {
	case len(want) == 0:
		p.State = PointUnknown
	case overlap(addrs, want):
		p.State = PointOK
	default:
		p.State = PointWrong
	}
	return p
}

// HostPort splits a DNS address (http://name[:port]) into its host and its
// port ("" when none is given).
func HostPort(dns string) (host, port string) {
	s := strings.TrimSpace(dns)
	if i := strings.Index(s, "://"); i >= 0 {
		s = s[i+3:]
	}
	if i := strings.IndexAny(s, "/?#"); i >= 0 {
		s = s[:i]
	}
	if h, p, err := net.SplitHostPort(s); err == nil {
		return HostOnly(h), p
	}
	return HostOnly(strings.Trim(s, "[]")), ""
}
