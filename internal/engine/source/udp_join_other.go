//go:build !linux

package source

import (
	"net"
	"net/netip"

	"golang.org/x/sys/unix"
)

func reuse(fd int) error {
	if err := unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1); err != nil {
		return err
	}
	return unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEPORT, 1)
}

// joinGroup joins a multicast group on ifi (nil: the system's choice; IPv4
// names the interface by its first IPv4 address).
func joinGroup(fd int, group netip.Addr, ifi *net.Interface) error {
	if group.Is6() {
		idx := 0
		if ifi != nil {
			idx = ifi.Index
		}
		return unix.SetsockoptIPv6Mreq(fd, unix.IPPROTO_IPV6, unix.IPV6_JOIN_GROUP, &unix.IPv6Mreq{Multiaddr: group.As16(), Interface: uint32(idx)})
	}
	mr := &unix.IPMreq{Multiaddr: group.As4()}
	if ifi != nil {
		addrs, _ := ifi.Addrs()
		for _, ad := range addrs {
			if n, ok := ad.(*net.IPNet); ok && n.IP.To4() != nil {
				copy(mr.Interface[:], n.IP.To4())
				break
			}
		}
	}
	return unix.SetsockoptIPMreq(fd, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, mr)
}
