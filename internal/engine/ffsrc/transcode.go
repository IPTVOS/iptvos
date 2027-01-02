package ffsrc

import (
	"bytes"
	"context"
	"errors"
	"slices"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Transcoding: a source's packets go through an FFmpeg of their own before the
// channel gets them, and come out as the channel's profile says (profile.go):
// by default H.264 of at most the profile's height, progressive, 8 bit, a
// keyframe every two seconds, and AAC stereo: what every player takes. A
// normalizer in front of FFmpeg gives it one continuous stream, whatever the
// source does; when its codecs or the size of its picture change, another
// FFmpeg goes on.
//
// FFmpeg is not the source: when it fails (out of memory, an encoder that is
// missing, a card that is gone) the source's session goes on and the
// conversion goes one step down (hardware.go). The source's breaker and its
// backups never hear of it.

const (
	// transcodeNice: serving viewers goes first on a busy server.
	transcodeNice = 5
	// transcodeMem is the address space of a transcode: a 4K HEVC picture
	// with the threads below stays under it.
	transcodeMem = 4096 << 20
	// encoderStall: FFmpeg gets packets and sends nothing for so long.
	encoderStall = 20 * time.Second
	// DefaultEncoderStart is the same for its first packets: shorter than the
	// channel waits for a picture (channel.Timing.PrimaryKeyWait, 15 s), or an
	// encoder that hangs would be taken for a source without one.
	DefaultEncoderStart = 10 * time.Second
	// transcodeQueue is how many batches may wait for FFmpeg; then the source
	// is read more slowly.
	transcodeQueue = 512
	// soundWait: a stream starts with the audio tracks that sent something by
	// then. FFmpeg would wait for one that is announced and never comes, and
	// send nothing at all; should it come later, another FFmpeg takes it in.
	soundWait = 1500 * time.Millisecond
)

// nullPacket is a packet every reader drops.
var nullPacket = func() []byte {
	p := bytes.Repeat([]byte{0xFF}, ts.PacketSize)
	p[0], p[1], p[2], p[3] = ts.SyncByte, 0x1F, 0xFF, 0x10
	return p
}()

// A Job is one conversion: a channel's profile and who hears about it.
type Job struct {
	Channel  string // for the report and the log
	Profile  Profile
	AllAudio bool // every audio track (else the first)
	// Slow (may be nil) hears when the server falls behind, and when it has
	// caught up.
	Slow func(bool)
	// Tap (may be nil) gets the source's own packets, normalized, before they
	// are converted, and Jumps its count of timestamp jumps: a source that
	// plays a file in a loop shows it there, not in what FFmpeg makes of it.
	Tap   func(pkt []byte)
	Jumps func(uint64)
}

// Transcode runs run, a source's session, and hands sink its packets as the
// job's profile says. It ends as the session does, with the session's error:
// never because FFmpeg failed.
func (r *Runner) Transcode(ctx context.Context, job Job, sink func([]byte), run func(context.Context, func([]byte)) error) error {
	p, slow := job.Profile, job.Slow
	outer := ctx
	ctx, cancel := context.WithCancel(outer)
	defer cancel()
	type chunk struct {
		b     []byte
		fresh bool     // another FFmpeg from here on: other codecs, another size, one more audio track
		audio []uint16 // of a fresh one: the PIDs of its sound
		pic   picture  // and the size of its picture
	}
	// before the source is opened: one that is connected and not read would be
	// taken for a source that stalls
	r.awaitCards(ctx, p)
	queue := make(chan chunk, transcodeQueue)
	heard := make(chan struct{}) // the source sent something

	// the source: normalized, in batches that begin at a start point
	var srcErr error
	go func() {
		defer close(queue)
		put := func(c chunk) {
			select {
			case queue <- c:
			case <-ctx.Done():
				source.PutBatch(c.b)
			}
		}
		var (
			watch         codecWatch
			width, height int
			held          []chunk // the first ones of a stream, until its sound is known
			heldAt        time.Time
			sound         = map[uint16]bool{} // the audio PIDs: true once a packet came
			mapped        int                 // how many FFmpeg takes
		)
		active := func() (pids []uint16) {
			for pid, on := range sound {
				if on {
					pids = append(pids, pid)
				}
			}
			slices.Sort(pids)
			return pids
		}
		release := func() {
			if len(held) == 0 {
				return
			}
			held[0].fresh, held[0].audio, held[0].pic = true, active(), picture{width, height, slices.ContainsFunc(watch.streams.Streams, func(s ts.Stream) bool { return ts.IsVideo(s.Type) })}
			mapped = len(held[0].audio)
			for _, c := range held {
				put(c)
			}
			held = nil
		}
		cur, starts := source.GetBatch(batchPackets), false
		flush := func() {
			if len(cur) == 0 {
				return
			}
			c := chunk{b: cur}
			if starts {
				fresh := watch.codecs == ""
				if watch.changed(cur) {
					fresh, watch = true, codecWatch{}
					watch.changed(cur)
				}
				if v := probe.Probe(cur).Video; v != nil && v.Width > 0 {
					fresh = fresh || width > 0 && (v.Width != width || v.Height != height)
					width, height = v.Width, v.Height
				}
				if fresh || held == nil && len(active()) > mapped {
					release()
					held, heldAt = []chunk{}, time.Now()
					if fresh {
						clear(sound)
					}
					for _, pid := range probe.AudioPIDs(watch.streams) {
						sound[pid] = sound[pid]
					}
				}
			}
			for p := cur; len(p) >= ts.PacketSize; p = p[ts.PacketSize:] {
				if on, ok := sound[ts.PID(p)]; ok && !on {
					sound[ts.PID(p)] = true
				}
			}
			if held == nil {
				put(c)
			} else if held = append(held, c); len(active()) == len(sound) || time.Since(heldAt) > soundWait || len(held) >= transcodeQueue {
				release()
			}
			cur, starts = source.GetBatch(batchPackets), false
		}
		n := norm.New(norm.Options{AllStreams: job.AllAudio}, func(pkt []byte, start bool) {
			if start || len(cur) >= batchPackets*ts.PacketSize {
				flush()
			}
			starts = starts || start
			cur = append(cur, pkt...)
			if job.Tap != nil {
				job.Tap(pkt)
			}
		})
		first := true
		srcErr = run(ctx, func(b []byte) {
			if len(b) == 0 {
				n.NewSession()
			} else {
				if first {
					first = false
					close(heard)
				}
				n.Write(b)
				if job.Jumps != nil {
					job.Jumps(n.Stats().Jumps)
				}
			}
			source.PutBatch(b)
			flush()
		})
		release()
	}()
	end := func() error { // the source's end, once it is there
		cancel()
		for c := range queue {
			source.PutBatch(c.b)
		}
		return srcErr
	}
	if slow != nil {
		defer slow(false)
	}
	j := &conv{channel: job.Channel}
	r.admit(j, p)
	defer r.leave(j)

	var next chunk
	var ok bool
	select {
	case next, ok = <-queue:
	case <-heard:
		// the channel hears that the source sends, as it would without the
		// conversion: it waits for a picture from now on, and not for ever
		sink(append(source.GetBatch(1), nullPacket...))
		next, ok = <-queue
	}
	var (
		audio  []uint16
		pic    picture
		behind = false
	)
	for ok {
		if next.fresh {
			audio, pic = next.audio, next.pic
		}
		how, device, onCard := r.how(j)
		if how == "" {
			// passed on as it is: the channel normalizes it as any source's
			if slow != nil && behind {
				behind = false
				slow(false)
			}
			for ; ok; next, ok = <-queue {
				sink(next.b)
			}
			break
		}
		as := r.transcodeAS()
		if onCard {
			// a card's driver maps far more address space than it uses
			as = 0
		}
		logo := ""
		if p.Logo != nil {
			logo = r.logoFile(p.Logo.PNG) // each time: the file of a profile that changed meanwhile is gone
		}
		began := time.Now()
		enc, err := r.startIO(p.transcodeArgs(how, device, audio, pic, logo), true, transcodeNice, as)
		if err != nil {
			if errors.Is(err, errClosed) {
				source.PutBatch(next.b)
				break
			}
			r.failed(j, p, redact(err.Error()), 0)
			continue
		}
		enc.hard = true // what it still holds when it is stopped is of no use
		r.runs(j, enc.cmd.Process.Pid, enc.stop)
		var wg sync.WaitGroup
		var (
			quit     = make(chan struct{})
			have     = true  // next is a batch FFmpeg has not got
			finished = false // FFmpeg got all that was for it
		)
		wg.Add(1)
		go func() { // ends with the source, at other codecs (next), or when FFmpeg is gone
			defer wg.Done()
			defer enc.in.Close()
			caughtUp := time.Now()
			for {
				_, err := enc.in.Write(next.b)
				source.PutBatch(next.b)
				have = false
				if err != nil {
					return
				}
				if len(queue) == 0 {
					caughtUp = time.Now()
				}
				if b := time.Since(caughtUp) > r.slowAfter; b != behind && slow != nil {
					behind = b
					slow(b)
				}
				select {
				case next, ok = <-queue:
					have = ok
					if !ok || next.fresh {
						finished = true
						return
					}
				case <-quit:
					return
				}
			}
		}()
		stall := r.encoderStart
		o := pump(ctx, enc, func() time.Duration { return stall }, r.encoderStart, nil, func() { stall = encoderStall }, sink)
		enc.stop() // also frees a writer that waits for it
		close(quit)
		wg.Wait()
		r.runs(j, 0, nil)
		if outer.Err() != nil {
			if have {
				source.PutBatch(next.b)
			}
			break
		}
		if finished && !o.stalled && o.exitErr == nil {
			if !ok {
				break
			}
			sink(source.GetBatch(1)[:0]) // the next FFmpeg's stream is another one
			continue
		}
		// FFmpeg failed
		if finished && !ok {
			break // the source ended first: too little for FFmpeg to begin with
		}
		why := enc.stderr.String()
		switch {
		case o.stalled:
			why = "nothing came out of it"
		case why == "" && o.exitErr != nil:
			why = o.exitErr.Error()
		case why == "":
			why = "it ended"
		}
		if now, _, _ := r.how(j); now != "" { // else the server's limit stopped it (sample)
			r.failed(j, p, short(redact(why)), time.Since(began))
		}
		if !have {
			select {
			case next, ok = <-queue:
			case <-outer.Done():
				ok = false
			}
		}
		if ok {
			sink(source.GetBatch(1)[:0]) // what comes now is another stream
		}
	}
	return end()
}

// transcodeAS is the address-space limit of a transcode (0: none).
func (r *Runner) transcodeAS() uint64 {
	if r.RlimitAS == 0 {
		return 0
	}
	return max(r.RlimitAS, transcodeMem)
}
