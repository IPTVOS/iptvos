package main

import (
	"bytes"
	"context"
	"io/fs"
	"log/slog"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/agent"
	"github.com/IPTVOS/iptvos/internal/engine/channel"
	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/source"
	"github.com/IPTVOS/iptvos/internal/engine/tstest"
	"github.com/IPTVOS/iptvos/internal/engine/vod/ffx/ffxtest"
)

// TestDefaultStorageWorks (#104, #105): an agent whose config only went
// through storage-setup, as an install leaves it, records a catch-up
// channel and imports a file dropped into its movie Watch Folder, with HLS,
// a poster and the file's subtitles as WebVTT. Nothing in the config is set
// by hand; only the FFmpeg programs (found for the test) and the scan
// interval are the test's. Needs FFmpeg (or Docker with linuxserver/ffmpeg).
func TestDefaultStorageWorks(t *testing.T) {
	ff := ffxtest.Runner(t)
	dir, state, _, disk := setupDirs(t)
	conf := filepath.Join(dir, "agent.json")
	os.WriteFile(conf, []byte(`{"listen": "127.0.0.1:0", "channels": [], "workers": {"runtime_dir": "`+dir+`/workers"}}`), 0o644)
	var out bytes.Buffer
	if err := storageSetup(conf, state, filepath.Join(state, "vod"), "", disk, &out); err != nil {
		t.Fatal(err)
	}
	cfg, err := agent.LoadConfig(conf)
	if err != nil {
		t.Fatal(err)
	}
	if cfg.Record.Dir == "" || cfg.VOD == nil || len(cfg.VOD.WatchFolders) != 2 {
		t.Fatalf("not set up: %+v %+v", cfg.Record, cfg.VOD)
	}
	src := httptest.NewServer(tstest.Serve(&tstest.Gen{}, -1, 4*time.Millisecond))
	defer src.Close()
	cfg.Channels = []channel.Config{{ID: "rec", Sources: []source.Spec{{URL: src.URL}}, Settings: record.Settings{Record: true, TimeshiftDays: 1}}}
	cfg.VOD.FFmpeg.FFmpeg, cfg.VOD.FFmpeg.FFprobe, cfg.VOD.FFmpeg.RlimitASMB = ff.FFmpeg, ff.FFprobe, -1
	cfg.VOD.WatchInterval = "50ms"

	a := agent.New(cfg, channel.Timing{}, slog.New(slog.NewTextHandler(os.Stderr, &slog.HandlerOptions{Level: slog.LevelWarn})))
	defer a.Close()
	if err := startRecording(a, cfg, slog.Default()); err != nil {
		t.Fatal(err)
	}
	if a.VOD() == nil || a.VOD().Pipeline() == nil {
		t.Fatal("no VOD import")
	}

	// a movie with an English text subtitle, copied into the Watch Folder
	work := t.TempDir()
	ffxtest.Source(t, ff, filepath.Join(work, "a.mkv"), 3, 320, 180, "libx264", "aac")
	os.WriteFile(filepath.Join(work, "a.srt"), []byte("1\n00:00:00,500 --> 00:00:02,000\nHello\n"), 0o644)
	if err := ff.FFmpegRun(context.Background(), "-i", filepath.Join(work, "a.mkv"), "-i", filepath.Join(work, "a.srt"),
		"-map", "0", "-map", "1", "-c", "copy", "-c:s", "srt", "-metadata:s:s:0", "language=eng", filepath.Join(work, "b.mkv")); err != nil {
		t.Fatal(err)
	}
	b, _ := os.ReadFile(filepath.Join(work, "b.mkv"))
	movies := cfg.VOD.WatchFolders[0].Path
	if cfg.VOD.WatchFolders[0].Kind != "movie" {
		t.Fatalf("%+v", cfg.VOD.WatchFolders)
	}
	if err := os.WriteFile(filepath.Join(movies, "b.mkv"), b, 0o644); err != nil {
		t.Fatal(err)
	}
	deadline := time.Now().Add(3 * time.Minute)
	for len(a.VOD().Pipeline().Ready()) == 0 {
		if time.Now().After(deadline) {
			t.Fatal("not imported from the Watch Folder")
		}
		time.Sleep(100 * time.Millisecond)
	}
	o := a.VOD().Pipeline().Ready()[0].Output
	if o == nil || !o.HLS || !o.Poster || len(o.Subtitles) != 1 || o.Subtitles[0].Language != "eng" {
		t.Fatalf("derivatives: %+v", o)
	}
	vtt, err := os.ReadFile(filepath.Join(o.Dir, o.Subtitles[0].File))
	if err != nil || !strings.HasPrefix(string(vtt), "WEBVTT") || !strings.Contains(string(vtt), "Hello") {
		t.Fatalf("subtitle: %q %v", vtt, err)
	}

	// the channel was recorded meanwhile: chunks in the recording directory
	var recorded int64
	filepath.WalkDir(cfg.Record.Dir, func(p string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && strings.HasSuffix(p, ".ts") {
			if fi, err := d.Info(); err == nil {
				recorded += fi.Size()
			}
		}
		return nil
	})
	if recorded == 0 {
		t.Fatalf("nothing recorded in %s", cfg.Record.Dir)
	}
}
