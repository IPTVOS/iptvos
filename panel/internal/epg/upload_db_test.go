package epg

import (
	"bytes"
	"compress/gzip"
	"context"
	"errors"
	"fmt"
	"log/slog"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func uploadGuide(title string) []byte {
	at := time.Now().UTC().Add(time.Hour)
	var b bytes.Buffer
	z := gzip.NewWriter(&b)
	fmt.Fprintf(z, `<tv><channel id="demo.one"><display-name>Demo One</display-name></channel><programme start="%s +0000" stop="%s +0000" channel="demo.one"><title>%s</title></programme></tv>`,
		at.Format("20060102150405"), at.Add(time.Hour).Format("20060102150405"), title)
	z.Close()
	return b.Bytes()
}

// A guide from a file: kept, imported like a download, again at a refresh, and
// its file goes with the source.
func TestUploadedGuide(t *testing.T) {
	dsn := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dsn, MaxConns: 4})
	if err != nil {
		t.Fatal(err)
	}
	defer pool.Close()
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	st := store.New(pool)
	b, err := i18n.Load("en")
	if err != nil {
		t.Fatal(err)
	}
	s := New(st, i18n.NewLogger(b, "en", slog.New(slog.DiscardHandler)))
	s.SetUploadDir(t.TempDir())

	if _, err := s.Upload(ctx, "list.xml", strings.NewReader("#EXTM3U\n")); !errors.Is(err, ErrNotGuide) {
		t.Fatalf("a playlist is taken as a guide: %v", err)
	}
	if files, _ := os.ReadDir(s.uploads); len(files) != 0 {
		t.Fatal("a refused file stays")
	}
	url, err := s.Upload(ctx, `C:\guides\my guide.xml.gz`, bytes.NewReader(uploadGuide("First")))
	if err != nil || !strings.HasSuffix(url, "/my guide.xml.gz") || !s.HasUpload(url) {
		t.Fatalf("%q %v", url, err)
	}
	for _, bad := range []string{"upload:x/../../etc/passwd", "upload:" + strings.Repeat("0", 32) + "/a.xml", "upload:"} {
		if s.HasUpload(bad) {
			t.Errorf("%q names a file", bad)
		}
	}
	name := "upload test"
	src, err := st.CreateEPGSource(ctx, store.EPGSourceInput{Name: &name, URL: &url})
	if err != nil {
		t.Fatal(err)
	}
	for range 2 { // and at a refresh
		if c, p, err := s.Import(ctx, src); err != nil || c != 1 || p != 1 {
			t.Fatalf("%d channels, %d programmes, %v", c, p, err)
		}
	}
	s.DropUpload(ctx, url)
	if !s.HasUpload(url) {
		t.Fatal("the file of a source in use is deleted")
	}
	if err := st.DeleteEPGSource(ctx, src.ID); err != nil {
		t.Fatal(err)
	}
	s.DropUpload(ctx, url)
	if s.HasUpload(url) {
		t.Fatal("the file stays without its source")
	}
	if _, err := s.fetch(ctx, url, nil); !errors.Is(err, ErrUploadGone) {
		t.Fatalf("no file: %v", err)
	}
	if k, _ := Reason(ErrUploadGone.Error()); k != "error.epg_upload_gone" {
		t.Errorf("reason %q", k)
	}
}
