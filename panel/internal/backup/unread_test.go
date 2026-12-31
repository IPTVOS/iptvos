package backup

import (
	"bufio"
	"bytes"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestUnreadableFiles: a file the panel may not read does not stop the
// backup, and does not go missing without a word.
func TestUnreadableFiles(t *testing.T) {
	if os.Getuid() == 0 {
		t.Skip("root reads every file")
	}
	root := t.TempDir()
	for name, mode := range map[string]os.FileMode{"a.txt": 0o600, "b.txt": 0, "dir/c.txt": 0o600} {
		p := filepath.Join(root, name)
		if err := os.MkdirAll(filepath.Dir(p), 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(p, []byte(name), mode); err != nil {
			t.Fatal(err)
		}
	}
	if err := os.Mkdir(filepath.Join(root, "locked"), 0); err != nil {
		t.Fatal(err)
	}
	var out bytes.Buffer
	bw := bufio.NewWriter(&out)
	err := writeData(entryWriter{bw}, root)
	_ = bw.Flush()
	var unread *UnreadError
	if !errors.As(err, &unread) || unread.Files != 2 || !made(err) {
		t.Fatalf("%v", err)
	}
	for _, want := range []string{"a.txt", "c.txt"} {
		if !strings.Contains(out.String(), want) {
			t.Errorf("%s is not in the backup", want)
		}
	}
}

// TestMissingFiles: such a backup counts as made, not as failed, and the
// health report hears how many files it lacks until the next whole one.
func TestMissingFiles(t *testing.T) {
	s, _ := newTestService(t)
	ctx := t.Context()
	if _, err := s.SetSettings(ctx, Update{Passphrase: ptr("twelve chars"), Schedule: ptr("daily"), Hour: ptr(3)}); err != nil {
		t.Fatal(err)
	}
	s.note(ctx, "one", true, &UnreadError{Files: 3, First: "a.txt"})
	last := s.Last(ctx)
	if last == nil || !last.OK || last.Missing != 3 || last.MissingFirst != "a.txt" || last.AutoAt.IsZero() {
		t.Fatalf("%+v", last)
	}
	if s.Problem(ctx) != "" || s.Missing(ctx) != 3 {
		t.Errorf("problem %q, missing %d", s.Problem(ctx), s.Missing(ctx))
	}
	s.note(ctx, "two", true, nil)
	if n := s.Missing(ctx); n != 0 {
		t.Errorf("after a whole backup: %d", n)
	}
}
