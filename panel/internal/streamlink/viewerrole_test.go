package streamlink

import (
	"encoding/json"
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// The Viewer role sees how a server does, and nowhere where it is.
func TestServerViewWithoutAddresses(t *testing.T) {
	const secret = "203.0.113.7"
	v := ServerView{
		Server: Server{ID: 3, Name: "LB 1", PlayURL: "http://" + secret, RelayAddr: secret + ":9000", SSHHost: secret, SSHPort: 2222, Viewers: 12, Role: RoleLB},
		PlayAt: "http://" + secret, Connected: true, IPs: []ServerIP{{IP: secret}},
		Host:   &uplink.HostLoad{CPUPct: 12, Addrs: []string{secret}, Disks: []uplink.HostDisk{{Mount: "/"}}},
		Detail: &ServerDetail{ControlAddr: secret}, Cert: &CertView{Names: []string{secret}},
		Issues: []ServerIssue{{Kind: IssueUpdateNeeded, Level: "warning", Detail: "dial " + secret, Args: map[string]string{"value": "3", "addr": secret}}},
	}
	b, err := json.Marshal(v.withoutAddresses())
	if err != nil {
		t.Fatal(err)
	}
	if s := string(b); strings.Contains(s, secret) || strings.Contains(s, "2222") {
		t.Fatalf("an address is in the answer: %s", s)
	}
	got := v.withoutAddresses()
	if got.Viewers != 12 || !got.Connected || got.Host.CPUPct != 12 || len(got.Issues) != 1 || got.Issues[0].Args["value"] != "3" {
		t.Fatalf("the state is missing: %+v", got)
	}
}
