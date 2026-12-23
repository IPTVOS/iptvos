package updates

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

// TestReleaseFiles checks the files of a release built by scripts/release.sh
// the way the panel reads them: the channel file through Check, every
// package of the signed SHA256SUMS through VerifyRelease. It runs only when
// panel/deploy/test/release-test.sh (or a person) names the files:
//
//	IPTVOS_RELEASE_BASE     a directory with the layout below UPDATE_URL
//	                        (download/channels/<channel>[.sig], download/v<version>/…)
//	IPTVOS_RELEASE_PUB      the public key the files must be signed with
//	IPTVOS_RELEASE_CHANNEL  beta (default) or stable
//	IPTVOS_RELEASE_VERSION  the version the channel must name
//	IPTVOS_RELEASE_EXPECT   ok (default), channel (the channel file must be
//	                        refused) or release (SHA256SUMS or a package must be refused)
func TestReleaseFiles(t *testing.T) {
	base := os.Getenv("IPTVOS_RELEASE_BASE")
	if base == "" {
		t.Skip("IPTVOS_RELEASE_BASE is not set (panel/deploy/test/release-test.sh sets it)")
	}
	pub, version := os.Getenv("IPTVOS_RELEASE_PUB"), os.Getenv("IPTVOS_RELEASE_VERSION")
	channel, expect := os.Getenv("IPTVOS_RELEASE_CHANNEL"), os.Getenv("IPTVOS_RELEASE_EXPECT")
	if channel == "" {
		channel = "beta"
	}
	if expect == "" {
		expect = "ok"
	}
	if pub == "" || version == "" {
		t.Fatal("IPTVOS_RELEASE_PUB and IPTVOS_RELEASE_VERSION are needed")
	}
	srv := httptest.NewServer(http.FileServer(http.Dir(base)))
	defer srv.Close()

	st := New(srv.URL, func() string { return channel }, pub, "0.0.1").Check(context.Background())
	if expect == "channel" {
		if st.Error == "" || !strings.Contains(st.Error, "not signed with the release key") {
			t.Fatalf("a changed channel file was taken: %+v", st)
		}
		t.Logf("channel %s refused: %s", channel, st.Error)
		return
	}
	if st.Error != "" || st.Latest != version || !st.Available {
		t.Fatalf("channel %s: %+v, want %s available", channel, st, version)
	}
	t.Logf("channel %s: %s, update available from 0.0.1", channel, st.Latest)

	dir := filepath.Join(base, "download", "v"+version)
	sums, err := os.ReadFile(filepath.Join(dir, "SHA256SUMS"))
	if err != nil {
		t.Fatal(err)
	}
	var refused error
	n := 0
	for _, l := range strings.Split(string(sums), "\n") {
		f := strings.Fields(l)
		if len(f) != 2 {
			continue
		}
		name := strings.TrimPrefix(f[1], "*")
		n++
		if err := VerifyRelease(pub, dir, name); err != nil {
			if expect == "release" && errors.Is(err, ErrUnsigned) {
				refused = err
				continue
			}
			t.Fatalf("%s: %v", name, err)
		}
		t.Logf("%s: verified", name)
	}
	if n == 0 {
		t.Fatal("SHA256SUMS lists no file")
	}
	if expect == "release" {
		if refused == nil {
			t.Fatal("a changed release was taken")
		}
		t.Logf("release refused: %v", refused)
	}
}
