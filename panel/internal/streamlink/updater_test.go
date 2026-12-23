package streamlink

import (
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"strings"
	"testing"
)

// Run the actual staging functions against a disposable LB filesystem.
// The full release suite separately exercises the signed download.
func TestUpdaterSupport(t *testing.T) {
	if runtime.GOOS != "linux" {
		t.Skip("Linux installer")
	}
	d := t.TempDir()
	src := lbInstallScript
	pos := strings.LastIndex(src, "\ncase \"${1:-}\" in")
	if pos < 0 {
		t.Fatal("installer entry point not found")
	}
	script, err := (&Engine{}).script()
	if err != nil {
		t.Fatal(err)
	}
	for name, text := range map[string]string{
		"functions": src[:pos], "template": lbInstallScript, "expected": script,
	} {
		if err := os.WriteFile(filepath.Join(d, name), []byte(text), 0600); err != nil {
			t.Fatal(err)
		}
	}
	cmd := exec.Command("bash", "-ec", `
source ./functions
WORK="$PWD/stage"
APP="$PWD/app"
UPD_SCRIPT="$APP/lib/lbinstall.sh"
PUBKEY_PEM="$(cat "$1")"
mkdir -p "$WORK/new" "$APP/lib" "$APP/bin"
echo old > "$UPD_SCRIPT"
echo agent > "$APP/bin/iptv-agent"
for f in LICENSE NOTICE; do echo "$f" > "$WORK/new/$f"; done
stage_updater template
install_support
install_support
cmp expected "$UPD_SCRIPT"
test "$(stat -c %a "$UPD_SCRIPT")" = 700
for f in LICENSE NOTICE; do cmp "$WORK/new/$f" "$APP/$f"; done
test "$(cat "$APP/bin/iptv-agent")" = agent
if (stage_updater expected) 2>/dev/null; then exit 1; fi
cmp expected "$UPD_SCRIPT"
`, "test", filepath.Join(d, "pub"))
	cmd.Dir = d
	if err := os.WriteFile(filepath.Join(d, "pub"), []byte(ReleaseSigningKey), 0600); err != nil {
		t.Fatal(err)
	}
	if out, err := cmd.CombinedOutput(); err != nil {
		t.Fatalf("%v: %s", err, out)
	}
}
