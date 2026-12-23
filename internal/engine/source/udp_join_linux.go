package source

import (
	"net"
	"net/netip"

	"golang.org/x/sys/unix"
)

func reuse(fd int) error { return unix.SetsockoptInt(fd, unix.SOL_SOCKET, unix.SO_REUSEADDR, 1) }

// joinGroup joins a multicast group on ifi (nil: the system's choice). A
// socket bound to the group gets only that group's datagrams; the
// membership is also kept from leaking other groups (IP_MULTICAST_ALL off).
func joinGroup(fd int, group netip.Addr, ifi *net.Interface) error {
	idx := 0
	if ifi != nil {
		idx = ifi.Index
	}
	if group.Is6() {
		return unix.SetsockoptIPv6Mreq(fd, unix.IPPROTO_IPV6, unix.IPV6_JOIN_GROUP, &unix.IPv6Mreq{Multiaddr: group.As16(), Interface: uint32(idx)})
	}
	_ = unix.SetsockoptInt(fd, unix.IPPROTO_IP, unix.IP_MULTICAST_ALL, 0)
	return unix.SetsockoptIPMreqn(fd, unix.IPPROTO_IP, unix.IP_ADD_MEMBERSHIP, &unix.IPMreqn{Multiaddr: group.As4(), Ifindex: int32(idx)})
}
