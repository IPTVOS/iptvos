package fpmark

import (
	"bytes"
	"context"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// TestRemuxKeepsTheMark: a marked stream copied by FFmpeg (-c copy) into
// MP4, MPEG-TS and MKV still names the line; a re-encode loses it.
func TestRemuxKeepsTheMark(t *testing.T) {
	ff := ffxtest.Runner(t)
	dir, err := os.MkdirTemp("", "fpmark-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	for _, codec := range []string{"libx264", "libx265"} {
		src := filepath.Join(dir, codec+".ts")
		ffxtest.Source(t, ff, src, 6, 320, 180, codec, "aac")
		in, err := os.ReadFile(src)
		if err != nil {
			t.Fatal(err)
		}
		m := marker(4, 9001, 77, time.Unix(1_800_000_000, 0))
		marked := filepath.Join(dir, codec+"-marked.ts")
		if err := os.WriteFile(marked, m.Append(nil, in), 0o644); err != nil {
			t.Fatal(err)
		}
		if m.Inserted < 3 {
			t.Fatalf("%s: %d marks in 6 s", codec, m.Inserted)
		}
		ctx, cancel := context.WithTimeout(context.Background(), 2*time.Minute)
		defer cancel()
		// the marked stream decodes without an error
		if out, err := exec.CommandContext(ctx, ff.FFmpeg, "-v", "error", "-i", marked, "-f", "null", "-").CombinedOutput(); err != nil || len(bytes.TrimSpace(out)) > 0 {
			t.Fatalf("%s: decoding the marked stream: %v %s", codec, err, out)
		}
		for _, ext := range []string{"mp4", "ts", "mkv"} {
			out := filepath.Join(dir, codec+"-copy."+ext)
			if err := ff.FFmpegRun(ctx, "-i", ffx.FileArg(marked), "-c", "copy", ffx.FileArg(out)); err != nil {
				t.Fatal(err)
			}
			b, err := os.ReadFile(out)
			if err != nil {
				t.Fatal(err)
			}
			r := scan(t, testPanelKey, b, 32<<10)
			if len(r.Groups) != 1 || !r.Groups[0].Valid || r.Groups[0].Line != 9001 || r.Groups[0].Channel != 77 || r.Groups[0].LB != 4 {
				t.Fatalf("%s copied into %s: %+v", codec, ext, r)
			}
			if r.Groups[0].Count != int(m.Inserted) {
				t.Errorf("%s copied into %s: %d of %d marks found", codec, ext, r.Groups[0].Count, m.Inserted)
			}
		}
		// a re-encode drops the SEI (documented: the mark is lost)
		re := filepath.Join(dir, codec+"-reencoded.mp4")
		if err := ff.FFmpegRun(ctx, "-i", ffx.FileArg(marked), "-c:v", "libx264", "-preset", "ultrafast", "-c:a", "copy", ffx.FileArg(re)); err != nil {
			t.Fatal(err)
		}
		b, _ := os.ReadFile(re)
		if r := scan(t, testPanelKey, b, 32<<10); len(r.Groups) != 0 {
			t.Fatalf("%s re-encoded: %+v", codec, r)
		}
	}
}

// TestFilterArgsRun: the overlay's command line runs in FFmpeg (stdin to
// stdout) and makes H.264.
func TestFilterArgsRun(t *testing.T) {
	ff := ffxtest.Runner(t)
	dir, err := os.MkdirTemp("", "fpmark-")
	if err != nil {
		t.Fatal(err)
	}
	defer os.RemoveAll(dir)
	src := filepath.Join(dir, "src.ts")
	ffxtest.Source(t, ff, src, 4, 320, 180, "libx264", "aac")
	text := filepath.Join(dir, "text.txt")
	// a text with filter syntax in it: it is only ever read from the file
	if err := os.WriteFile(text, []byte("line 42 ',drawbox=c=red:t=fill [x] %{pts}"), 0o644); err != nil {
		t.Fatal(err)
	}
	for _, pos := range []string{"moving", "top-left", "center"} {
		o, err := Overlay{Text: "x", Pos: pos, Size: "large", Opacity: 70}.Clean()
		if err != nil {
			t.Fatal(err)
		}
		args, err := FilterArgs(o, text, "")
		if err != nil {
			t.Fatal(err)
		}
		in, _ := os.Open(src)
		var out, stderr bytes.Buffer
		ctx, cancel := context.WithTimeout(context.Background(), time.Minute)
		cmd := exec.CommandContext(ctx, ff.FFmpeg, args...)
		cmd.Stdin, cmd.Stdout, cmd.Stderr = in, &out, &stderr
		err = cmd.Run()
		cancel()
		in.Close()
		if err != nil || out.Len() < 10000 {
			t.Fatalf("%s: %v, %d bytes, %s", pos, err, out.Len(), stderr.String())
		}
		got := filepath.Join(dir, "out-"+pos+".ts")
		os.WriteFile(got, out.Bytes(), 0o644)
		pr, err := ff.Probe(context.Background(), "-v", "error", "-select_streams", "v:0", "-show_entries", "stream=codec_name", "-of", "csv=p=0", ffx.FileArg(got))
		if f := strings.Fields(string(pr)); err != nil || len(f) == 0 || f[0] != "h264" {
			t.Fatalf("%s: %v %q", pos, err, pr)
		}
	}
}

func TestOverlayClean(t *testing.T) {
	o, err := Overlay{Text: "  a\x00b‮c\nd" + strings.Repeat("x", 100), Opacity: 5, Period: 1, Visible: 99, Size: "huge", Pos: "x"}.Clean()
	if err != nil {
		t.Fatal(err)
	}
	if o.Text != "abc d"+strings.Repeat("x", 55) || o.Opacity != 20 || o.Period != 10 || o.Visible != 7 || o.Size != "medium" || o.Pos != "moving" {
		t.Fatalf("%+v", o)
	}
	if _, err := (Overlay{Text: " \x01 "}).Clean(); err != ErrNoText {
		t.Fatal(err)
	}
	if _, err := FilterArgs(o, "/tmp/a'b", ""); err == nil {
		t.Fatal("a quote in a path was taken")
	}
}
