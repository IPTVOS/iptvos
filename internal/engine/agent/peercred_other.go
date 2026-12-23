//go:build !linux && !darwin && !freebsd

package agent

import (
	"errors"
	"net"
)

// peerUID: the peer's credentials are not known here, so no admin call
// passes.
func peerUID(*net.UnixConn) (int, error) { return -1, errors.New("peer credentials not supported") }
