package ingest

import (
	"os"
	"path/filepath"
	"reflect"
	"testing"
)

// TestFolderVideos: a finished download's folder gives a movie's largest
// video file, every video file of a season pack; samples, hidden files,
// partial downloads and other files are left out.
func TestFolderVideos(t *testing.T) {
	dir := t.TempDir()
	write := func(name string, size int) string {
		p := filepath.Join(dir, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o750); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, make([]byte, size), 0o640); err != nil {
			t.Fatal(err)
		}
		return p
	}
	small := write("Show.S01E02.mkv", 200)
	big := write("Show.S01E01.mkv", 300)
	deep := write("Extra/Show.S01E03.mp4", 100)
	write("Sample/sample.mkv", 5000)
	write("Show.S01E01.sample.mkv", 4000)
	write(".hidden.mkv", 6000)
	write("Show.S01E04.mkv.part", 7000)
	write("Show.nfo", 9000)

	got, err := FolderVideos(dir, KindMovie)
	if err != nil || !reflect.DeepEqual(got, []string{big}) {
		t.Fatalf("movie: %v %v, want the largest %s", got, err, big)
	}
	got, err = FolderVideos(dir, KindSeries)
	if want := []string{deep, big, small}; err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("series: %v %v, want %v", got, err, want)
	}
	empty := t.TempDir()
	if err := os.WriteFile(filepath.Join(empty, "readme.txt"), []byte("x"), 0o640); err != nil {
		t.Fatal(err)
	}
	if _, err := FolderVideos(empty, KindMovie); err == nil {
		t.Fatal("a folder without a video file: no error")
	}
}
