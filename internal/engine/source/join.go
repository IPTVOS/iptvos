package source

import (
	"bytes"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// A joint (an empty batch: a new stream inside the session) cannot cross a
// byte stream, so a worker process sends it as this packet on its data
// socket and the agent turns it back into an empty batch: a null packet
// (PID 0x1FFF, which every demuxer drops) with a fixed payload.
var joinMark = func() []byte {
	p := make([]byte, ts.PacketSize)
	p[0], p[1], p[2], p[3] = ts.SyncByte, 0x1F, 0xFF, 0x10
	copy(p[4:], "IPTVOS-JOINT-1")
	return p
}()

// JoinMark returns a batch holding the joint packet.
func JoinMark() []byte { return append(GetBatch(1), joinMark...) }

// IsJoinMark reports whether a packet is the joint packet.
func IsJoinMark(p []byte) bool {
	return len(p) >= ts.PacketSize && bytes.Equal(p[:ts.PacketSize], joinMark)
}
