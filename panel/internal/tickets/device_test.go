package tickets

import (
	"strings"
	"testing"

	"github.com/IPTVOS/iptvos/panel/internal/settings"
)

// TestDeviceText: a long device name is cut after 100 characters, not bytes.
func TestDeviceText(t *testing.T) {
	in := &CreateInput{Subject: "s", Body: "b", Device: strings.Repeat("a", 99) + "ü box"}
	if err := (&Service{set: settings.New(nil)}).validate(in); err != nil {
		t.Fatal(err)
	}
	if in.Device != strings.Repeat("a", 99)+"ü" {
		t.Errorf("device %q", in.Device)
	}
}
