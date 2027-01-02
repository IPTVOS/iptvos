package source

import (
	"bufio"
	"bytes"
	"fmt"
	"net"
	"net/http"
	"net/http/httptest"
	"net/url"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/ts"
)

// mp3Frame is one silent MPEG-1 Layer III frame (128 kbit/s, 44.1 kHz).
func mp3Frame() []byte { return append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 413)...) }

// withMeta puts a metadata block after every `every` bytes, as a station
// does that was asked for titles.
func withMeta(audio []byte, every int) []byte {
	meta := "StreamTitle='A title';"
	for len(meta)%16 != 0 {
		meta += "\x00"
	}
	var out []byte
	for i := 0; len(audio) > 0; i++ {
		k := min(every, len(audio))
		out = append(out, audio[:k]...)
		audio = audio[k:]
		if k < every {
			break
		}
		if i%2 == 0 {
			out = append(append(out, byte(len(meta)/16)), meta...)
		} else {
			out = append(out, 0)
		}
	}
	return out
}

// audioOf returns the elementary stream bytes of the only stream of a TS,
// and that stream's type.
func audioOf(t *testing.T, b []byte) (es []byte, streamType uint8) {
	t.Helper()
	var patSec, pmtSec ts.Section
	var pmtPID, pid uint16
	for ; len(b) >= ts.PacketSize; b = b[ts.PacketSize:] {
		p := b[:ts.PacketSize]
		if p[0] != ts.SyncByte {
			t.Fatal("lost sync")
		}
		switch id := ts.PID(p); {
		case id == ts.PIDPAT:
			if sec, ok := patSec.Write(p); ok {
				_, pmtPID, _ = ts.ParsePAT(sec)
			}
		case id == pmtPID && pmtPID != 0:
			if sec, ok := pmtSec.Write(p); ok {
				if m, ok := ts.ParsePMT(sec); ok {
					if len(m.Streams) != 1 {
						t.Fatalf("%d streams in the program, want one", len(m.Streams))
					}
					pid, streamType = m.Streams[0].PID, m.Streams[0].Type
				}
			}
		case id == pid && pid != 0:
			pay := p[4:]
			if p[3]&0x20 != 0 {
				if int(p[4])+1 > len(pay) {
					continue
				}
				pay = pay[int(p[4])+1:]
			}
			if p[3]&0x10 == 0 {
				continue
			}
			if p[1]&0x40 != 0 && len(pay) >= 9 { // a PES header
				pay = pay[min(len(pay), 9+int(pay[8])):]
			}
			es = append(es, pay...)
		}
	}
	return es, streamType
}

// A Shoutcast-style station: the answer begins "ICY 200 OK" and carries a
// title block every 1000 bytes. The frames come out whole, in MPEG-TS, and
// no byte of the titles is among them.
func TestRadioICYAnswerAndMetadata(t *testing.T) {
	t.Parallel()
	var audio []byte
	for range 200 {
		audio = append(audio, mp3Frame()...)
	}
	l, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Fatal(err)
	}
	defer l.Close()
	go func() {
		for {
			c, err := l.Accept()
			if err != nil {
				return
			}
			go func() {
				defer c.Close()
				r := bufio.NewReader(c)
				for {
					line, err := r.ReadString('\n')
					if err != nil || strings.TrimSpace(line) == "" {
						break
					}
				}
				_, _ = c.Write([]byte("ICY 200 OK\r\nicy-name: A station\r\ncontent-type: audio/mpeg\r\nicy-metaint: 1000\r\n\r\n"))
				_, _ = c.Write(withMeta(audio, 1000))
			}()
		}
	}()
	got, err := collect(t, "http://"+l.Addr().String()+"/;", 2*time.Second, Spec{})
	if KindOf(err) != KindTransient {
		t.Fatalf("the station's end: %v", err)
	}
	es, typ := audioOf(t, got)
	if typ != 0x03 {
		t.Fatalf("stream type %#x, want MPEG-1 audio (0x03)", typ)
	}
	if bytes.Contains(es, []byte("StreamTitle")) {
		t.Fatal("a title block is in the sound")
	}
	if !bytes.Equal(es, audio) {
		t.Fatalf("%d bytes of sound came out of %d, or not the same ones", len(es), len(audio))
	}
}

// A station behind a .pls or .m3u list, AAC without a helpful type, and a
// start in the middle of a frame.
func TestRadioListAndAAC(t *testing.T) {
	t.Parallel()
	var audio []byte
	for range 300 {
		audio = append(audio, adtsFrame(200)...)
	}
	mux := http.NewServeMux()
	mux.HandleFunc("/live", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/octet-stream")
		_, _ = w.Write(audio[77:]) // joined in the middle of a frame
	})
	mux.HandleFunc("/moved", func(w http.ResponseWriter, r *http.Request) { http.Redirect(w, r, "/live", http.StatusFound) })
	mux.HandleFunc("/station.pls", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/x-scpls")
		fmt.Fprintf(w, "[playlist]\nNumberOfEntries=1\nFile1=http://%s/moved\nTitle1=A station\nLength1=-1\n", r.Host)
	})
	mux.HandleFunc("/station.m3u", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/x-mpegurl")
		fmt.Fprint(w, "#EXTM3U\n#EXTINF:-1,A station\n/station.pls\n")
	})
	mux.HandleFunc("/loop.m3u", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "/loop.m3u\n") })
	mux.HandleFunc("/empty.pls", func(w http.ResponseWriter, r *http.Request) { fmt.Fprint(w, "[playlist]\n") })
	mux.HandleFunc("/ogg", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/ogg")
		_, _ = w.Write(append([]byte("OggS"), make([]byte, 4000)...))
	})
	srv := httptest.NewServer(mux)
	defer srv.Close()

	for _, p := range []string{"/live", "/station.pls", "/station.m3u"} {
		got, err := collect(t, srv.URL+p, 2*time.Second, Spec{})
		if KindOf(err) != KindTransient {
			t.Fatalf("%s: %v", p, err)
		}
		es, typ := audioOf(t, got)
		if want := audio[200:]; typ != 0x0F || !bytes.Equal(es, want) {
			t.Fatalf("%s: stream type %#x, %d bytes of sound, want 0x0f and %d", p, typ, len(es), len(want))
		}
	}
	for p, want := range map[string]string{"/loop.m3u": "further lists", "/empty.pls": "names no address", "/ogg": "only MP3 and AAC"} {
		_, err := collect(t, srv.URL+p, 2*time.Second, Spec{})
		if KindOf(err) != KindDead || !strings.Contains(err.Error(), want) {
			t.Fatalf("%s: %v, want a dead source saying %q", p, err, want)
		}
	}
}

func TestStationAddress(t *testing.T) {
	base, _ := url.Parse("http://radio.example/lists/one.m3u")
	for body, want := range map[string]string{
		"#EXTM3U\n#EXTINF:-1,x\nhttp://a.example/s\n":            "http://a.example/s",
		"\ufeff[playlist]\r\nfile1=https://a.example:8000/s\r\n": "https://a.example:8000/s",
		"stream\n": "http://radio.example/lists/stream",
		"#EXTM3U\n#EXT-X-TARGETDURATION:6\n#EXTINF:6,\nseg1.ts\n":      "",
		"#EXTM3U\n#EXT-X-STREAM-INF:BANDWIDTH=1\nhttp://a.example/v\n": "",
		"rtmp://a.example/s\n": "",
	} {
		if got, _ := stationAddress([]byte(body), base); got != want {
			t.Errorf("%q: %q, want %q", body, got, want)
		}
	}
}

// MPEG-TS with a type that says nothing is still read as MPEG-TS, also when
// stuffing bytes stand where a frame could.
func TestSniffAudio(t *testing.T) {
	tsBytes := make([]byte, 20*ts.PacketSize)
	for i := range tsBytes {
		tsBytes[i] = 0xFF
	}
	for i := 0; i < len(tsBytes); i += ts.PacketSize {
		tsBytes[i] = ts.SyncByte
	}
	mp3 := append(mp3Frame(), mp3Frame()...)
	for name, c := range map[string]struct {
		b    []byte
		want audioKind
	}{
		"ts":            {tsBytes, notAudio},
		"ts from 50":    {tsBytes[50:], notAudio},
		"mp3":           {append(mp3, mp3...), audioFrames},
		"mp3 from 100":  {append(mp3, mp3...)[100:], audioFrames},
		"one lone sync": {append([]byte{0xFF, 0xFB, 0x90, 0x00}, make([]byte, 2000)...), notAudio},
		"ogg":           {[]byte("OggS\x00\x02"), audioOther},
		"nothing":       {nil, notAudio},
	} {
		if got := sniffAudio(c.b); got != c.want {
			t.Errorf("%s: %d, want %d", name, got, c.want)
		}
	}
}

// MPEG-TS that a server calls audio/mpeg is read as the MPEG-TS it is.
func TestMislabelledTSStaysTS(t *testing.T) {
	t.Parallel()
	packet := make([]byte, ts.PacketSize)
	packet[0], packet[1], packet[2], packet[3] = ts.SyncByte, 0x1F, 0xFF, 0x10 // null packets
	for i := 4; i < len(packet); i++ {
		packet[i] = 0xFF
	}
	body := bytes.Repeat(packet, 100)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "audio/mpeg")
		_, _ = w.Write(body)
	}))
	defer srv.Close()
	got, err := collect(t, srv.URL, 2*time.Second, Spec{})
	if KindOf(err) != KindTransient || !bytes.Equal(got, body) {
		t.Fatalf("%d bytes of %d came through: %v", len(got), len(body), err)
	}
}
