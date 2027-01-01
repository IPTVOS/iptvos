package streamlink

import (
	"context"
	"math"
	"net/netip"
	"time"

	"golang.org/x/crypto/ssh"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The server page and the Servers list's addresses, countries and disks
// (#145, K-228). A server's addresses are the one its control stream comes
// from and its network interfaces' (protocol 18), public ones first, each
// public one with its country from the panel's GeoIP database (the one the
// connection list uses; Options.Country).

// maxServerIPs is how many addresses a server shows.
const maxServerIPs = 8

// ServerIP is one of a server's addresses.
type ServerIP struct {
	IP      string `json:"ip"`
	Country string `json:"country,omitempty"` // ISO code (GeoIP); "" for a private address or unknown
	Private bool   `json:"private,omitempty"` // private, shared (CGNAT) or loopback: reachable only inside its network
}

// privateAddr tells an address that is not reachable from the internet.
func privateAddr(a netip.Addr) bool {
	return a.IsPrivate() || a.IsLoopback() || a.IsLinkLocalUnicast() || a.IsUnspecified() ||
		netip.MustParsePrefix("100.64.0.0/10").Contains(a) // shared address space (CGNAT)
}

// serverIPs lists a server's addresses: where its control stream comes
// from first, then its interfaces', then the SSH host when it is an
// address; public ones before private ones, each once. country maps a
// public address to its country (nil: none).
func serverIPs(control string, addrs []string, sshHost string, country func(string) string) []ServerIP {
	var pub, priv []ServerIP
	seen := map[netip.Addr]bool{}
	for _, s := range append(append([]string{control}, addrs...), sshHost) {
		a, err := netip.ParseAddr(s)
		if err != nil {
			continue
		}
		a = a.Unmap().WithZone("")
		if seen[a] || a.IsLoopback() || a.IsUnspecified() || a.IsMulticast() || a.IsLinkLocalUnicast() {
			continue
		}
		seen[a] = true
		ip := ServerIP{IP: a.String(), Private: privateAddr(a)}
		if ip.Private {
			priv = append(priv, ip)
			continue
		}
		if country != nil {
			ip.Country = country(ip.IP)
		}
		pub = append(pub, ip)
	}
	out := append(pub, priv...)
	if len(out) > maxServerIPs {
		out = out[:maxServerIPs]
	}
	return out
}

// Storage is a server's VOD and recording disks from its report.
type Storage struct {
	// VOD library (home node) or cache (mirror, LB): its disk
	VODLibrary bool  `json:"vod_library"`
	VODCache   bool  `json:"vod_cache"`
	VODTotal   int64 `json:"vod_total"`
	VODFree    int64 `json:"vod_free"`
	// the recording disk (protocol 5): ok | warn | prune | stop
	RecordDisk string  `json:"record_disk,omitempty"`
	RecordPct  float64 `json:"record_pct"`
	RecordFree uint64  `json:"record_free"`
	Recording  int     `json:"recording"` // channels recorded there now
}

// ServerDetail is what the server page shows beyond the list.
type ServerDetail struct {
	ControlAddr string   `json:"control_addr,omitempty"` // where its control stream comes from
	HostKeyFP   string   `json:"host_key_fp,omitempty"`  // SHA256 fingerprint of its pinned SSH host key
	Storage     *Storage `json:"storage"`                // nil: no report
	// #188: its link to the panel and the channels it carries with its role
	Link     *LinkHealth      `json:"link"`
	Channels []CarriedChannel `json:"channels"`
	// #190, #191: its play addresses and where their DNS must point; a
	// stream server's proxy servers; a proxy server's stream servers and
	// what it forwarded
	Addresses   []PlayAddress `json:"addresses"`
	AddressDist string        `json:"address_distribution"`
	PointTo     []string      `json:"point_to"`
	// Main only (maindomains.go): its viewers' address while its list is
	// empty, the panel's own address, whether Caddy's certificates are seen.
	MainDefault string      `json:"default,omitempty"`
	PanelURL    string      `json:"panel_url,omitempty"`
	CertsKnown  bool        `json:"certs_known,omitempty"`
	Proxies     []ProxyView `json:"proxies"`
	Fronts      []FrontView `json:"fronts"`
	// Which GeoIP databases answer: without one a rule by country or by
	// network cannot be checked (prefer.go).
	GeoCountry   bool                `json:"geo_country"`
	GeoASN       bool                `json:"geo_asn"`
	ProxyTraffic *uplink.ProxyReport `json:"proxy_traffic,omitempty"`
}

// FrontView is a stream server a proxy server stands in front of.
type FrontView struct {
	ID        uint32 `json:"id"`
	Name      string `json:"name"`
	Failures  int    `json:"failures"` // forwards in a row that did not reach it
	LastError string `json:"last_error,omitempty"`
}

// hostKeyFP is the SHA256 fingerprint of a pinned host key ("" when none
// or unreadable).
func hostKeyFP(key string) string {
	if key == "" {
		return ""
	}
	pk, _, _, _, err := ssh.ParseAuthorizedKey([]byte(key))
	if err != nil {
		return ""
	}
	return ssh.FingerprintSHA256(pk)
}

// storage sums up a report's VOD and recording disks.
func storage(rep uplink.Report) *Storage {
	st := &Storage{}
	if v := rep.VOD; v != nil {
		st.VODLibrary, st.VODCache, st.VODTotal, st.VODFree = v.Library, v.Cache, v.Capacity, v.Free
	}
	if r := rep.Record; r != nil {
		st.RecordDisk, st.RecordPct, st.RecordFree, st.Recording = r.Disk, r.UsedPct, r.Free, len(r.Channels)
	}
	return st
}

// Server is one server with its page's details.
func (e *Engine) Server(ctx context.Context, id uint32) (ServerView, error) {
	s, err := e.d.server(ctx, id)
	if err != nil {
		return ServerView{}, err
	}
	addr := e.hub.Addr(id)
	pc := e.playSnap()
	e.mu.Lock()
	defer e.mu.Unlock()
	v := e.serverView(s, addr, pc)
	cv := e.certView(s, e.live[s.ID], pc)
	v.Cert = &cv
	now := time.Now()
	d := &ServerDetail{ControlAddr: addr, HostKeyFP: hostKeyFP(s.SSHHostKey), Link: linkHealth(e.live[s.ID], now),
		Channels: e.carried(s.ID), Addresses: e.addrViews(s.ID, pc.domains), AddressDist: s.AddressDist, PointTo: e.pointTo(s),
		Proxies: e.proxyViews(s.ID, now), Fronts: []FrontView{}}
	d.GeoCountry, d.GeoASN = e.geoReady()
	if s.Role == RoleMain {
		d.MainDefault, d.PanelURL, d.CertsKnown = e.mainDefault(e.servers[s.ID]), e.o.PublicURL, e.o.CaddyCertDir != ""
	}
	if l := e.live[s.ID]; l != nil && !l.repAt.IsZero() {
		d.Storage = storage(l.rep)
		d.ProxyTraffic = l.rep.Proxy
	}
	for _, fid := range e.fronted(s.ID) {
		f := FrontView{ID: fid, Name: e.servers[fid].Name}
		if d.ProxyTraffic != nil {
			for _, u := range d.ProxyTraffic.Upstreams {
				if u.LB == fid {
					f.Failures, f.LastError = u.Failures, u.LastError
				}
			}
		}
		d.Fronts = append(d.Fronts, f)
	}
	v.Detail = d
	return v, nil
}

// serverView is a server with its link state, load and addresses (e.mu
// held); control is where its control stream comes from ("": not
// connected).
func (e *Engine) serverView(s Server, control string, pc playSnap) ServerView {
	v := ServerView{Server: s, Enrolled: s.CertFP != "", PlayAt: e.withDefaults(s).PlayURL}
	v.Issues = e.issuesOf(s, e.live[s.ID], pc, time.Now())
	var addrs []string
	if l := e.live[s.ID]; l != nil {
		v.Connected = l.connected
		if !l.repAt.IsZero() { // newer than the database's copy
			at := l.repAt
			v.LastReportAt, v.AgentVersion, v.Viewers, v.Sessions = &at, l.rep.AgentVersion, l.rep.Viewers, len(l.rep.Sessions)
			v.ChannelsRunning, v.Draining, v.Host = l.rep.ChannelsRunning, l.rep.Draining, l.rep.Host
			if v.Protocol = l.rep.Protocol; v.Protocol == 0 {
				v.Protocol = 1
			}
			if h := l.rep.Host; h != nil {
				addrs = h.Addrs
				if p := fullestDisk(h.Disks); p >= 0 {
					v.DiskPct = &p
				}
			}
			v.OutBps = l.rep.OutBps
			v.NICEffective, v.NICSource = nicSpeed(s, l.rep)
			v.Behind = v.Protocol < uplink.ProtocolVersion || versionLess(v.AgentVersion, e.o.Version)
		}
	}
	if !v.Connected {
		control = ""
	} else if d := e.hub.RTT(s.ID); d > 0 {
		ms := math.Round(float64(d.Microseconds())/100) / 10 // 0.1 ms
		v.PingMs = &ms
	}
	v.IPs = serverIPs(control, addrs, s.SSHHost, e.o.Country)
	return v
}

// overBandwidth tells whether a server sends at its bandwidth limit
// (Server.MaxMbps; 0: none): it takes no new viewers then. No hysteresis:
// at the limit it takes viewers again with the next report under it. What it sends is
// its network card's outgoing rate (cardRates), else the live data its agent
// sends to viewers (protocol 6).
//
// A busy network card does not turn viewers away (owner, 20 Dec 2026: keeping
// viewers out causes problems of its own): at nicFullPct the server gets a
// warning (IssueNICBusy, reportIssues) on its page and the dashboard instead. Only the
// operator's MaxMbps limits.
func overBandwidth(s Server, rep uplink.Report) bool {
	out, _, _ := cardRates(rep)
	return s.MaxMbps > 0 && max(out, rep.OutBps) >= int64(s.MaxMbps)*1_000_000
}

// nicBusyPct is the busy share of a server's network card (sent or received,
// whichever is more) against its effective speed (nicSpeed: typed by the
// operator, or detected on a physical card). ok is false when the speed is
// unknown or the agent does not name the card's own interface (protocol 22,
// HostLoad.NICIf): the sum of every interface counts a bond and its members,
// a bridge and its port, a VLAN and its parent twice.
func nicBusyPct(s Server, rep uplink.Report) (pct float64, ok bool) {
	out, in, own := cardRates(rep)
	nic, _ := nicSpeed(s, rep)
	if nic <= 0 || !own {
		return 0, false
	}
	return float64(max(out, in)) * 100 / (float64(nic) * 1_000_000), true
}

// cardRates is what a server's network sends and receives (bit/s): its
// card's own interface when the agent names it (own), else the sum of its
// interfaces (protocol 17; 0 without a host report).
func cardRates(rep uplink.Report) (out, in int64, own bool) {
	h := rep.Host
	if h == nil {
		return 0, 0, false
	}
	if h.NICIf != "" {
		return h.NICOutBps, h.NICInBps, true
	}
	return h.NetOutBps, h.NetInBps, false
}

// nicFullPct is the share of its network card at which the admins are warned
// of a server's high network usage (the red threshold of the network bar,
// lib/viz.ts USAGE). Viewers are not limited by it.
const nicFullPct = 95

// NICIgnore is Server.NICMbps when the operator said the card speed is
// unknown: the detected one is ignored (no network bar, no warning; #189).
const NICIgnore = -1

// NIC speed sources (ServerView.NICSource, #189).
const (
	NICManual   = "manual"   // the operator typed it (Server.NICMbps)
	NICDetected = "detected" // the agent read it from its physical card (protocol 22)
	NICVirtual  = "virtual"  // the agent read it from a virtual card: unknown, not used
	NICIgnored  = "ignored"  // the operator set NICIgnore: unknown, not used
)

// nicSpeed is a server's network card speed in Mbit/s and where it comes
// from: the operator's value when set, else the speed its agent detected
// on a physical card (0: unknown; the source says why when a speed was
// detected but is not used).
func nicSpeed(s Server, rep uplink.Report) (int, string) {
	if s.NICMbps > 0 {
		return s.NICMbps, NICManual
	}
	h := rep.Host
	if h == nil || h.NICMbps <= 0 {
		return 0, ""
	}
	switch {
	case s.NICMbps == NICIgnore:
		return 0, NICIgnored
	case h.NICVirtual:
		return 0, NICVirtual
	}
	return h.NICMbps, NICDetected
}
