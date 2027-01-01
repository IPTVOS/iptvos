package uplink

import (
	"bytes"
	"context"
	"errors"
	"image"
	"image/jpeg"
	"testing"
)

// Main takes a picture only as a small JPEG, only from a server it knows,
// and only when it asked that server for it.
func TestPicture(t *testing.T) {
	r := newRig(t)
	id, err := Enroll(context.Background(), r.enrollS.URL, r.enroll.NewCode(7), t.TempDir())
	if err != nil {
		t.Fatal(err)
	}
	c := &Client{ID: id}
	var b bytes.Buffer
	_ = jpeg.Encode(&b, image.NewGray(image.Rect(0, 0, 320, 180)), nil)
	good := b.Bytes()
	ctx := context.Background()
	if err := c.Picture(ctx, "c1", good); !errors.Is(err, ErrPictureRefused) {
		t.Fatalf("a Main that takes none: %v", err)
	}
	var got []string
	r.hub.OnPicture = func(lb uint32, ch string, jpg []byte) bool {
		if lb != 7 || !bytes.Equal(jpg, good) {
			t.Errorf("lb %d, %d bytes", lb, len(jpg))
		}
		got = append(got, ch)
		return ch != "not asked"
	}
	if err := c.Picture(ctx, "c1", good); err != nil {
		t.Fatal(err)
	}
	if err := c.Picture(ctx, "not asked", good); !errors.Is(err, ErrPictureRefused) {
		t.Errorf("not asked for: %v", err)
	}
	for name, in := range map[string][]byte{"empty": nil, "text": []byte("hello"), "large": append(bytes.Clone(good), make([]byte, 1<<20)...)} {
		if c.Picture(ctx, "c1", in) == nil {
			t.Errorf("%s was taken", name)
		}
	}
	if c.Picture(ctx, "", good) == nil {
		t.Error("a picture of no channel was taken")
	}
	r.reg.denied.Store(7)
	if c.Picture(ctx, "c1", good) == nil {
		t.Error("taken from a cancelled server")
	}
	if len(got) != 2 {
		t.Errorf("handed on: %v", got)
	}
}
