package ffsrc

import (
	"context"
	"errors"
	"fmt"
	"strconv"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/norm"
	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// Transcoding: a source's packets go through an FFmpeg of their own before the
// channel gets them. The picture becomes H.264 (at most as high as the
// profile says, progressive, 8 bit, a keyframe every two seconds), the sound
// AAC stereo: what every player takes. A normalizer in front of FFmpeg gives
// it one continuous stream, whatever the source does; when its codecs or the
// size of its picture change, another FFmpeg goes on.

// A Profile is what a channel is converted to.
type Profile struct {
	Height  int    // at most; a smaller picture keeps its size
	MaxRate string // the highest bit rate of the picture
	BufSize string
}

// Profiles by the name the panel sends.
var Profiles = map[string]Profile{
	"1080p": {1080, "6M", "12M"},
	"720p":  {720, "3500k", "7M"},
	"480p":  {480, "1500k", "3M"},
}

const (
	// transcodeNice: serving viewers goes first on a busy server.
	transcodeNice = 5
	// transcodeMem is the address space of a transcode: a 4K HEVC picture
	// with the threads below stays under it.
	transcodeMem = 4096 << 20
	// encoderStall: FFmpeg gets packets and sends nothing for so long.
	encoderStall = 20 * time.Second
	// transcodeQueue is how many batches may wait for FFmpeg; then the source
	// is read more slowly.
	transcodeQueue = 512
)

// slowAfter: packets wait for FFmpeg all the time for so long: the server does
// not convert the channel as fast as it plays. Tests shorten it.
var slowAfter = 30 * time.Second

// transcodeArgs are FFmpeg's arguments. A viewer waits for the first picture:
// the input is looked at for half a second, not five, and the encoder holds few
// frames back (sliced threads, a short lookahead), at the same bit rate.
func transcodeArgs(p Profile, allAudio bool) []string {
	audio := "0:a:0?"
	if allAudio {
		audio = "0:a?"
	}
	h := strconv.Itoa(p.Height)
	return []string{"-hide_banner", "-nostats", "-loglevel", "error",
		"-protocol_whitelist", "pipe", "-analyzeduration", "500000", "-threads", "4", "-f", "mpegts", "-i", "pipe:0",
		"-map", "0:v:0?", "-map", audio, "-dn", "-sn",
		"-filter_threads", "2", "-vf", "bwdif=mode=send_frame:deint=interlaced,scale=w=-2:h='2*trunc(min(" + h + ",ih)/2)',format=yuv420p",
		"-c:v", "libx264", "-threads", "6", "-preset", "veryfast", "-x264-params", "rc-lookahead=5:sync-lookahead=0:sliced-threads=1", "-profile:v", "high", "-crf", "23", "-maxrate", p.MaxRate, "-bufsize", p.BufSize,
		"-force_key_frames", "expr:gte(t,n_forced*2)",
		"-c:a", "aac", "-b:a", "160k", "-ac", "2", "-ar", "48000", "-af", "aresample=async=1000",
		"-max_muxing_queue_size", "4096", "-flush_packets", "1", "-f", "mpegts", "pipe:1"}
}

// errEncoder: FFmpeg ended although it still got packets.
var errEncoder = errors.New("transcoding failed")

// Transcode runs run, a source's session, and hands sink its packets as the
// profile says. It ends as the session does, or when FFmpeg fails. slow (may
// be nil) hears when the server falls behind, and when it has caught up.
func (r *Runner) Transcode(ctx context.Context, p Profile, allAudio bool, slow func(bool), sink func([]byte), run func(context.Context, func([]byte)) error) error {
	outer := ctx
	ctx, cancel := context.WithCancel(outer)
	defer cancel()
	type chunk struct {
		b     []byte
		fresh bool // the codecs or the picture's size are others from here on
	}
	queue := make(chan chunk, transcodeQueue)
	put := func(c chunk) {
		select {
		case queue <- c:
		case <-ctx.Done():
			source.PutBatch(c.b)
		}
	}

	// the source: normalized, in batches that begin at a start point
	var srcErr error
	go func() {
		defer close(queue)
		var watch codecWatch
		var width, height int
		cur, starts := source.GetBatch(batchPackets), false
		flush := func() {
			if len(cur) == 0 {
				return
			}
			c := chunk{b: cur}
			if starts {
				if watch.changed(cur) {
					c.fresh, watch = true, codecWatch{}
					watch.changed(cur)
				}
				if v := probe.Probe(cur).Video; v != nil && v.Width > 0 {
					c.fresh = c.fresh || width > 0 && (v.Width != width || v.Height != height)
					width, height = v.Width, v.Height
				}
			}
			put(c)
			cur, starts = source.GetBatch(batchPackets), false
		}
		n := norm.New(norm.Options{AllStreams: allAudio}, func(pkt []byte, start bool) {
			if start || len(cur) >= batchPackets*ts.PacketSize {
				flush()
			}
			starts = starts || start
			cur = append(cur, pkt...)
		})
		srcErr = run(ctx, func(b []byte) {
			if len(b) == 0 {
				n.NewSession()
			} else {
				n.Write(b)
			}
			source.PutBatch(b)
			flush()
		})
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

	next, ok := <-queue
	for ok {
		enc, err := r.startIO(transcodeArgs(p, allAudio), true, transcodeNice, r.transcodeAS())
		if err != nil {
			source.PutBatch(next.b)
			_ = end()
			return &source.Error{Kind: source.KindTransient, Err: fmt.Errorf("%w: %w", errEncoder, err)}
		}
		var wg sync.WaitGroup
		broken := false // FFmpeg took no more
		wg.Add(1)
		go func() { // ends with the source, at other codecs (next), or when FFmpeg is gone
			defer wg.Done()
			defer enc.in.Close()
			caughtUp, behind := time.Now(), false
			for {
				_, err := enc.in.Write(next.b)
				source.PutBatch(next.b)
				if err != nil {
					broken = true
					return
				}
				if len(queue) == 0 {
					caughtUp = time.Now()
				}
				if b := time.Since(caughtUp) > slowAfter; b != behind && slow != nil {
					behind = b
					slow(b)
				}
				if next, ok = <-queue; !ok || next.fresh {
					return
				}
			}
		}()
		o := pump(ctx, enc, func() time.Duration { return encoderStall }, encoderStall, nil, nil, sink)
		enc.stop() // also frees a writer that waits for it
		failed := o.stalled || o.exitErr != nil
		if o.stopped || failed {
			cancel() // and one that waits for the source
		}
		wg.Wait()
		failed = failed || broken
		if outer.Err() != nil || !failed && !ok {
			break
		}
		if failed {
			if ok && !broken {
				source.PutBatch(next.b)
			}
			if err := end(); !ok && source.KindOf(err) != source.KindStopped {
				return err // the source ended first: too little for FFmpeg to begin with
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
			return &source.Error{Kind: source.KindTransient, Err: fmt.Errorf("%w: %s", errEncoder, redact(why))}
		}
		sink(source.GetBatch(1)[:0]) // the next FFmpeg's stream is another one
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
