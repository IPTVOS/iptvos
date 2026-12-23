package provider

import "testing"

func TestScrubURL(t *testing.T) {
	const msg = `Get "": unsupported protocol scheme ""`
	if got := scrubURL(msg, ""); got != msg {
		t.Fatalf("no URL: %q", got)
	}
	got := scrubURL(`Get "http://p.example/get.php?username=u&password=p": EOF`, "http://p.example/get.php?username=u&password=p")
	if got != `Get "http://p.example/…": EOF` {
		t.Fatalf("scrubbed: %q", got)
	}
}
