package norm

import (
	"testing"

	"github.com/IPTVOS/iptvos/internal/engine/buffer"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// BenchmarkPipeline: normalizer into the channel buffer, steady state. One
// op is one second of an ~8 Mbit/s channel (25 fps).
func BenchmarkPipeline(b *testing.B) {
	g := &tstest.Gen{KeySize: 120_000, FrameSize: 35_000}
	sec := g.Frames(25)
	buf := buffer.New(1e9, 64<<20)
	n := New(Options{}, buf.Append)
	work := make([]byte, len(sec))
	b.SetBytes(int64(len(sec)))
	b.ReportAllocs()
	for i := 0; i < b.N; i++ {
		copy(work, sec)
		n.NewSession()
		for j := 0; j < len(work); j += 64 * ts.PacketSize {
			n.Write(work[j:min(j+64*ts.PacketSize, len(work))])
		}
		buf.Flush()
	}
}
