package xtream

import (
	"fmt"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Enigma2 (Dreambox, Vu+, Gigablue …) output of get.php: the bouquet and the
// script that installs it are formats of package listformat (enigma2,
// enigma22_script …). Here is what they need of a channel.

// e2Ref is a channel's service reference after the service type (nine
// fields): its Custom Channel SID (#102) when that is a service reference
// ("1:0:19:2B66:3F3:1:C00000:0:0:0", the receiver then shows the guide of
// that satellite service) or a hex service id; else the channel id as the
// service id.
func e2Ref(s store.Stream) string {
	sid := strings.TrimSuffix(strings.TrimSpace(s.EngineOptions.CustomSID), ":")
	if f := strings.Split(sid, ":"); len(f) == 10 && allHex(f) {
		return strings.ToUpper(strings.Join(f[1:], ":"))
	}
	if sid != "" && len(sid) <= 8 && allHex([]string{sid}) {
		return "0:1:" + strings.ToUpper(sid) + ":0:0:0:0:0:0"
	}
	return fmt.Sprintf("0:1:%X:0:0:0:0:0:0", s.ID)
}

func allHex(fields []string) bool {
	for _, f := range fields {
		if f == "" {
			return false
		}
		for _, c := range f {
			if !strings.ContainsRune("0123456789abcdefABCDEF", c) {
				return false
			}
		}
	}
	return true
}
