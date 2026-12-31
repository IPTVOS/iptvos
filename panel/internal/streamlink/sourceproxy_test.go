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
