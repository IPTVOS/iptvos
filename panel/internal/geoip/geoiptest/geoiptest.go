// Package geoiptest writes small country databases in the MaxMind DB
// format the panel reads (geoip.Service), for tests and local panels: a few
// IPv4 networks with their country codes, nothing else. Real databases come
// from DB-IP (geoip.go).
package geoiptest

import (
	"encoding/binary"
	"fmt"
	"net/netip"
	"os"
	"path/filepath"
	"sort"
	"time"
)

// node is a search tree node: a child node index, or a country (data).
type node struct {
	child [2]int    // 0: none (the root is never a child)
	data  [2]string // the country of the record, when it ends here
}

// WriteCountry writes a country database to path (the file name the
// panel looks for is geoip's "dbip-country-lite.mmdb"): each IPv4 network
// maps to its ISO country code. Networks must not overlap.
func WriteCountry(path string, networks map[string]string) error {
	nodes := []node{{}}
	keys := make([]string, 0, len(networks))
	for k := range networks {
		keys = append(keys, k)
	}
	sort.Strings(keys) // the same file for the same input
	for _, k := range keys {
		p, err := netip.ParsePrefix(k)
		if err != nil || !p.Addr().Is4() || p.Bits() == 0 {
			return fmt.Errorf("geoiptest: %q is not an IPv4 network", k)
		}
		ip := p.Masked().Addr().As4()
		n := 0
		for i := 0; i < p.Bits(); i++ {
			bit := int(ip[i/8]>>(7-i%8)) & 1
			if i == p.Bits()-1 {
				if nodes[n].child[bit] != 0 || nodes[n].data[bit] != "" {
					return fmt.Errorf("geoiptest: %s overlaps another network", k)
				}
				nodes[n].data[bit] = networks[k]
				break
			}
			if nodes[n].data[bit] != "" {
				return fmt.Errorf("geoiptest: %s overlaps another network", k)
			}
			if nodes[n].child[bit] == 0 {
				nodes = append(nodes, node{})
				nodes[n].child[bit] = len(nodes) - 1
			}
			n = nodes[n].child[bit]
		}
	}
	// the data section: one map {"country": {"iso_code": code}} per country
	var data []byte
	offset := map[string]int{}
	for _, k := range keys {
		code := networks[k]
		if _, ok := offset[code]; ok {
			continue
		}
		offset[code] = len(data)
		data = append(data, ctrl(7, 1)...)
		data = append(data, str("country")...)
		data = append(data, ctrl(7, 1)...)
		data = append(data, str("iso_code")...)
		data = append(data, str(code)...)
	}
	count := len(nodes)
	record := func(nd node, side int) uint32 {
		switch {
		case nd.data[side] != "":
			return uint32(count + 16 + offset[nd.data[side]])
		case nd.child[side] != 0:
			return uint32(nd.child[side])
		}
		return uint32(count) // no data
	}
	var out []byte
	for _, nd := range nodes {
		l, r := record(nd, 0), record(nd, 1)
		out = append(out, byte(l>>16), byte(l>>8), byte(l), byte(r>>16), byte(r>>8), byte(r))
	}
	out = append(out, make([]byte, 16)...)
	out = append(out, data...)
	out = append(out, "\xab\xcd\xefMaxMind.com"...)
	out = append(out, ctrl(7, 7)...)
	out = append(out, str("binary_format_major_version")...)
	out = append(out, uintv(5, 2)...)
	out = append(out, str("binary_format_minor_version")...)
	out = append(out, uintv(5, 0)...)
	out = append(out, str("build_epoch")...)
	out = append(out, uintv(9, uint64(time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC).Unix()))...)
	out = append(out, str("database_type")...)
	out = append(out, str("IPTVOS-Test-Country")...)
	out = append(out, str("ip_version")...)
	out = append(out, uintv(5, 4)...)
	out = append(out, str("node_count")...)
	out = append(out, uintv(6, uint64(count))...)
	out = append(out, str("record_size")...)
	out = append(out, uintv(5, 24)...)
	if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
		return err
	}
	return os.WriteFile(path, out, 0o644)
}

// ctrl is a field's control byte(s): its type and size (< 29).
func ctrl(typ, size int) []byte {
	if typ > 7 { // extended types
		return []byte{byte(size), byte(typ - 7)}
	}
	return []byte{byte(typ<<5 | size)}
}

func str(s string) []byte {
	if len(s) >= 29 {
		panic("geoiptest: string too long")
	}
	return append(ctrl(2, len(s)), s...)
}

// uintv is an unsigned integer of type typ (5 uint16, 6 uint32, 9 uint64)
// in as few bytes as it needs.
func uintv(typ int, v uint64) []byte {
	var b [8]byte
	binary.BigEndian.PutUint64(b[:], v)
	i := 0
	for i < 8 && b[i] == 0 {
		i++
	}
	return append(ctrl(typ, 8-i), b[i:]...)
}
