package streamlink

import "testing"

// A provider's proxy goes with its HTTP sources, not with those a proxy
// cannot carry, nor with another provider's.
func TestSourcesOfAProxiedProvider(t *testing.T) {
	const proxy = "http://user:pass@proxy.example:3128"
	c := liveChannel{Source: "http://a.example/1.ts", Backups: []string{"udp://239.0.0.1:1234", "https://b.example/2.ts"}, Provider: 1, BackupPrv: []int64{1, 2}}
	provs := map[int64]sourceProvider{1: {Proxy: proxy}, 2: {}}
	list, _, _ := channelSources(c, nil, provs, func(int64) bool { return false })
	if len(list) != 3 || list[0].Proxy != proxy || list[1].Proxy != "" || list[2].Proxy != "" {
		t.Fatalf("proxies: %+v", list)
	}
}

// rtp:// goes to the servers as the udp:// every agent reads.
func TestRTPSourceGoesAsUDP(t *testing.T) {
	c := liveChannel{Source: "rtp://239.0.0.1:1234", Backups: []string{"RTP://@239.0.0.2:1234?iface=eth1"}}
	list, _, _ := channelSources(c, nil, nil, func(int64) bool { return false })
	for _, l := range [][]string{{list[0].URL, list[1].URL}, {firstChannelSources(c, func(int64) bool { return false }).list[0].URL, list[1].URL}} {
		if l[0] != "udp://239.0.0.1:1234" || l[1] != "udp://@239.0.0.2:1234?iface=eth1" {
			t.Fatalf("sources %q", l)
		}
	}
}
