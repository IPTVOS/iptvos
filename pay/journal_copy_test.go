package main

import (
	"bufio"
	"os"
	"path/filepath"
	"testing"
)

func TestJournalCopyFailure(t *testing.T) {
	path := filepath.Join(t.TempDir(), "journal")
	if err := os.WriteFile(path, []byte("original"), 0600); err != nil {
		t.Fatal(err)
	}
	// Read-only descriptor forces Flush to fail, even under a privileged user.
	if err := os.WriteFile(path+".new", []byte("partial"), 0600); err != nil {
		t.Fatal(err)
	}
	f, err := os.Open(path + ".new")
	if err != nil {
		t.Fatal(err)
	}
	w := bufio.NewWriter(f)
	if _, err = w.WriteString("copy"); err != nil {
		t.Fatal(err)
	}
	if finishJournalCopy(w, f, path) == nil {
		t.Fatal("write failure ignored")
	}
	if raw, err := os.ReadFile(path); err != nil || string(raw) != "original" {
		t.Fatal("original file replaced")
	}
}
