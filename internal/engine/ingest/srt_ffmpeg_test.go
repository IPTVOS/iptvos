package ingest

import (
	"bytes"
	"fmt"
	"net"
	"os"
	"os/exec"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/probe"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
)

// srtSend starts a real SRT sender of a test pattern (H.264, AAC, MPEG-TS) to
// addr: FFmpeg when it is built with SRT. IPTVOS_SRT_SENDER names another
// program that takes MPEG-TS on its standard input and the address as its
// argument (latency in milliseconds), for a machine whose FFmpeg has no SRT.
// opts are the address's options without the latency.
func srtSend(t *testing.T, addr, opts string, latencyMS int) *exec.Cmd {
	t.Helper()
	needFFmpeg(t)
	_, port, _ := net.SplitHostPort(addr)
	gen := []string{"-hide_banner", "-loglevel", "error", "-re", "-f", "lavfi", "-i", "testsrc=size=320x240:rate=25",
		"-f", "lavfi", "-i", "sine=frequency=440:sample_rate=48000", "-c:v", "libx264", "-preset", "ultrafast", "-g", "25",
		"-pix_fmt", "yuv420p", "-c:a", "aac", "-b:a", "96k", "-f", "mpegts"}
	var cmd *exec.Cmd
	if other := os.Getenv("IPTVOS_SRT_SENDER"); other != "" {
		ff := exec.Command("ffmpeg", append(gen, "-")...)
		cmd = exec.Command(other, fmt.Sprintf("srt://127.0.0.1:%s?%s&latency=%d", port, opts, latencyMS))
		pipe, err := ff.StdoutPipe()
		if err != nil {
			t.Fatal(err)
		}
		cmd.Stdin = pipe
		if err := ff.Start(); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = ff.Process.Kill(); _ = ff.Wait() })
	} else {
		out, _ := exec.Command("ffmpeg", "-hide_banner", "-protocols").Output()
		if !bytes.Contains(out, []byte("\n  srt\n")) && !bytes.Contains(out, []byte(" srt\n")) {
			t.Skip("needs an FFmpeg with SRT (or IPTVOS_SRT_SENDER)")
		}
		cmd = exec.Command("ffmpeg", append(gen, fmt.Sprintf("srt://127.0.0.1:%s?%s&latency=%d&pkt_size=1316", port, opts, latencyMS*1000))...)
	}
	var errs strings.Builder
	cmd.Stderr = &errs
	if err := cmd.Start(); err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() {
		_ = cmd.Process.Kill()
		_ = cmd.Wait()
		if t.Failed() {
			t.Logf("the sender said: %s", errs.String())
		}
	})
	return cmd
}

// A real SRT sender with a passphrase is read, and what comes out is the
// MPEG-TS it sent; wrong key, wrong passphrase, no passphrase and a second
// encoder are refused; after the encoder went a new one is let in.
func TestSRTFromSender(t *testing.T) {
	for _, bits := range []int{16, 32} {
		t.Run(fmt.Sprintf("AES-%d", bits*8), func(t *testing.T) {
			const pass = "a-passphrase-of-the-channel"
			s := testServer(t, Entry{Channel: "c1", Proto: SRT, Ingest: source.Ingest{Key: testKey, Passphrase: pass}})
			addr := s.Addr(SRT)
			opts := fmt.Sprintf("streamid=%s&passphrase=%s&pbkeylen=%d", testKey, pass, bits)

			for why, o := range map[string]string{
				WhyKey:        fmt.Sprintf("streamid=%sX&passphrase=%s&pbkeylen=%d", testKey, pass, bits),
				WhyPassphrase: fmt.Sprintf("streamid=%s&passphrase=%sX&pbkeylen=%d", testKey, pass, bits),
			} {
				if err := srtSend(t, addr, o, 200).Wait(); err == nil {
					t.Errorf("a sender with a wrong %s was let in", why)
				}
				r := stateOf(s, "c1").Refused
				if why == WhyKey {
					r = s.Status().Refused
				}
				if r == nil || r.Why != why {
					t.Errorf("wrong %s: the refusal is %+v", why, r)
				}
			}
			if err := srtSend(t, addr, "streamid="+testKey, 200).Wait(); err == nil {
				t.Error("a sender without a passphrase was let in")
			}

			first := srtSend(t, addr, opts, 200)
			waitFor(t, "the encoder", func() bool { return stateOf(s, "c1").Receiving })
			waitFor(t, "its streams", func() bool { return stateOf(s, "c1").Tracks.Video != nil })
			if err := srtSend(t, addr, opts, 200).Wait(); err == nil {
				t.Error("a second encoder was let in")
			}
			out, err := collect(t, s, "c1", 4*time.Second)
			if source.KindOf(err) != source.KindStopped {
				t.Fatalf("reading: %v", err)
			}
			res := probe.Probe(out)
			if res.Video == nil || res.Video.Codec != "h264" || res.Video.Width != 320 || len(res.Audio) != 1 {
				t.Fatalf("%d bytes, %+v", len(out), res)
			}
			if _, err := tstest.Check(out, 0x100, 0x1B); err != nil {
				t.Errorf("the stream that came out: %v", err)
			}
			st := stateOf(s, "c1")
			if st.RTTMS > 50 || st.Dropped != 0 || st.Bps < 50_000 {
				t.Errorf("round trip %d ms, %d dropped, %d bit/s", st.RTTMS, st.Dropped, st.Bps)
			}

			_ = first.Process.Kill()
			waitFor(t, "the encoder to be gone", func() bool { return !stateOf(s, "c1").Receiving })
			srtSend(t, addr, opts, 200)
			waitFor(t, "the new encoder", func() bool { return stateOf(s, "c1").Receiving })
		})
	}
}

// lossy passes datagrams between a sender and the listener at to and leaves
// out every nth data packet of the sender the first time it comes (a
// retransmission has another flag and passes).
func lossy(t *testing.T, to string, nth int) string {
	t.Helper()
	front, err := net.ListenUDP("udp", &net.UDPAddr{IP: net.IPv4(127, 0, 0, 1)})
	if err != nil {
		t.Fatal(err)
	}
	dst, _ := net.ResolveUDPAddr("udp", to)
	back, err := net.DialUDP("udp", nil, dst)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { front.Close(); back.Close() })
	var sender *net.UDPAddr
	ready := make(chan struct{})
	go func() {
		b := make([]byte, 2048)
		n := 0
		for {
			k, from, err := front.ReadFromUDP(b)
			if err != nil {
				return
			}
			if sender == nil {
				sender = from
				close(ready)
			}
			if b[0]&0x80 == 0 && b[4]&0x04 == 0 { // data, sent for the first time
				if n++; n%nth == 0 {
					continue
				}
			}
			_, _ = back.Write(b[:k])
		}
	}()
	go func() {
		<-ready
		b := make([]byte, 2048)
		for {
			k, err := back.Read(b)
			if err != nil {
				return
			}
			_, _ = front.WriteToUDP(b[:k], sender)
		}
	}()
	return front.LocalAddr().String()
}

// A real sender over a path that loses packets: they are asked for again
// and come in order; and a sender that changes its key as it goes.
func TestSRTLossAndKeyChange(t *testing.T) {
	const pass = "a-passphrase-of-the-channel"
	s := testServer(t, Entry{Channel: "c1", Proto: SRT, Ingest: source.Ingest{Key: testKey, Passphrase: pass}})
	srtSend(t, lossy(t, s.Addr(SRT), 12), "streamid="+testKey+"&passphrase="+pass+"&kmrefreshrate=64&kmpreannounce=16", 300)
	waitFor(t, "the encoder", func() bool { return stateOf(s, "c1").Receiving })
	out, err := collect(t, s, "c1", 8*time.Second)
	if source.KindOf(err) != source.KindStopped {
		t.Fatalf("reading: %v", err)
	}
	if _, err := tstest.Check(out, 0x100, 0x1B); err != nil {
		t.Errorf("the stream that came out: %v", err)
	}
	st := stateOf(s, "c1")
	if res := probe.Probe(out); res.Video == nil || len(out) < 1000*188 || st.Lost < 10 || st.Dropped != 0 {
		t.Errorf("%d bytes, %d lost, %d dropped, %+v", len(out), st.Lost, st.Dropped, res)
	}
}
