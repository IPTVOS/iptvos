package agent

// Own encoders (internal/engine/ingest): a channel whose first source is
// "ingest:srt" or "ingest:rtmp" is sent to this server by the operator's
// encoder. The ingest listens while a channel here has its settings
// (channel.Config.Ingest; Main gives them to the channel's home server
// only), lets the encoder with the channel's key in and hands its stream to
// the channel's session like any source's. While no encoder sends the source
// fails at once and the channel plays its next one; when one begins, the
// channel is told and comes back to it (channel.PrimaryNow).

import (
	"errors"
	"net"
	"slices"
	"strconv"

	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/ingest"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/upgrade"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// checkIngest applies the rules of an own encoder's source: it is the
// channel's first source, and a Direct Stream has none (its viewers would
// each read it).
func checkIngest(ch channel.Config) error {
	for i, s := range ch.Sources {
		if !source.IsIngest(s.URL) {
			continue
		}
		if i != 0 {
			return errors.New("an own encoder is a channel's first source")
		}
		if ch.DirectStream {
			return errors.New("a direct stream has no own encoder")
		}
	}
	if ch.Ingest == nil {
		return nil
	}
	if len(ch.Sources) == 0 || !source.IsIngest(ch.Sources[0].URL) {
		return errors.New("ingest settings need an own encoder as the first source")
	}
	return ch.Ingest.Validate()
}

// syncIngest gives the ingest the channels of the list that take an encoder
// here.
func (a *Agent) syncIngest() {
	var list []ingest.Entry
	for id, c := range a.tab().configs {
		if c.Ingest != nil && len(c.Sources) > 0 {
			list = append(list, ingest.Entry{Channel: id, Proto: source.IngestProto(c.Sources[0].URL), Ingest: *c.Ingest})
		}
	}
	slices.SortFunc(list, func(x, y ingest.Entry) int { // a key that two channels have goes to the same one every time
		if x.Channel < y.Channel {
			return -1
		}
		return 1
	})
	a.ingest.Set(list)
}

// CapIngest is the capability to go on with the ports another process had
// open for own encoders.
const CapIngest = "ingest"

// pauseIngest stops the ingest for an update: its encoders are cut off and
// connect again, to the next process. give: their ports stay open and go to it.
func (a *Agent) pauseIngest(give bool) (ports []upgrade.HandedConn) {
	for _, p := range a.ingest.Pause() {
		if !give {
			p.File.Close()
			continue
		}
		ports = append(ports, upgrade.HandedConn{Meta: connMeta{Ingest: p.Proto, Addr: p.Addr}.json(), File: p.File})
	}
	if !give { // the next process opens them itself
		a.ingest.Release()
	}
	return ports
}

// encoderArrived: a channel's encoder began to send. What the channel knew
// of its sources' failures is forgotten (its next start tries the encoder
// first), and a running channel comes back to it.
func (a *Agent) encoderArrived(id string) {
	a.failures.Forget(id)
	if c := a.runningChannel(id); c != nil {
		c.PrimaryNow()
	}
}

// listenPort is the port of a listening address (listening: where the port
// is open now, "" while it is not), else that of the configured one.
func listenPort(listening, addr, def string) int {
	if addr == "" {
		addr = def
	}
	if listening != "" {
		addr = listening
	}
	_, p, err := net.SplitHostPort(addr)
	if err != nil {
		return 0
	}
	n, _ := strconv.Atoi(p)
	return n
}

func refusalOf(r *ingest.Refusal) *uplink.IngestRefusal {
	if r == nil {
		return nil
	}
	return &uplink.IngestRefusal{At: r.At, Addr: r.Addr, Proto: r.Proto, Why: r.Why}
}

// ingestReport is the ingest's part of the report: the ports, and what the
// encoders of this server's channels do.
func (a *Agent) ingestReport() *uplink.IngestReport {
	st := a.ingest.Status()
	rep := &uplink.IngestReport{SRTPort: listenPort(a.ingest.Addr(ingest.SRT), a.ingestCfg.SRTListen, ingest.DefaultSRTListen),
		RTMPPort: listenPort(a.ingest.Addr(ingest.RTMP), a.ingestCfg.RTMPListen, ingest.DefaultRTMPListen), Refused: refusalOf(st.Refused)}
	if len(st.Errors) > 0 {
		rep.Errors = st.Errors
	}
	for _, c := range st.Channels {
		s := uplink.IngestState{Channel: c.Channel, Receiving: c.Receiving, Addr: c.Addr, Bps: c.Bps, Tracks: tracksOf(c.Tracks),
			RTTMS: c.RTTMS, Lost: c.Lost, Dropped: c.Dropped, Refused: refusalOf(c.Refused)}
		if c.Receiving {
			since := c.Since
			s.Since = &since
		}
		rep.Channels = append(rep.Channels, s)
	}
	slices.SortFunc(rep.Channels, func(x, y uplink.IngestState) int {
		if x.Channel < y.Channel {
			return -1
		}
		return 1
	})
	return rep
}
