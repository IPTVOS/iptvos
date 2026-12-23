package backup

import (
	"bytes"
	"crypto/rand"
	"errors"
	"io"
	"os"
	"testing"
)

func TestMain(m *testing.M) {
	defaultLogN = 10 // fast scrypt in tests; the header carries the cost
	os.Exit(m.Run())
}

func seal(t *testing.T, plain []byte, pass string) []byte {
	t.Helper()
	var buf bytes.Buffer
	w, err := NewWriter(&buf, []byte(pass))
	if err != nil {
		t.Fatal(err)
	}
	// odd write sizes across chunk borders
	for p := plain; len(p) > 0; {
		k := min(len(p), 7777)
		if _, err := w.Write(p[:k]); err != nil {
			t.Fatal(err)
		}
		p = p[k:]
	}
	if err := w.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func open(file []byte, pass string) ([]byte, error) {
	r, err := NewReader(bytes.NewReader(file), []byte(pass))
	if err != nil {
		return nil, err
	}
	return io.ReadAll(r)
}

func TestCryptRoundTrip(t *testing.T) {
	for _, n := range []int{0, 1, chunkSize - 1, chunkSize, chunkSize + 1, 3*chunkSize + 123} {
		plain := make([]byte, n)
		rand.Read(plain)
		file := seal(t, plain, "correct horse battery")
		got, err := open(file, "correct horse battery")
		if err != nil {
			t.Fatalf("%d bytes: %v", n, err)
		}
		if !bytes.Equal(got, plain) {
			t.Fatalf("%d bytes: content differs", n)
		}
	}
}

func TestCryptWrongPassphrase(t *testing.T) {
	file := seal(t, []byte("secret data"), "correct horse battery")
	if _, err := open(file, "wrong horse battery!"); !errors.Is(err, ErrPassphrase) {
		t.Fatalf("got %v, want ErrPassphrase", err)
	}
}

func TestCryptRefusesChanges(t *testing.T) {
	plain := make([]byte, 2*chunkSize+10)
	rand.Read(plain)
	file := seal(t, plain, "correct horse battery")
	ct := chunkSize + 16
	cases := map[string][]byte{
		"cut at a chunk border": file[:headerLen+ct],
		"cut inside a chunk":    file[:headerLen+ct+100],
		"last chunk dropped":    file[:headerLen+2*ct],
		"byte flipped":          flip(file, headerLen+ct+5),
		"header changed":        flip(file, len(magic)+5),
		"chunks swapped":        append(append(append([]byte{}, file[:headerLen]...), append(file[headerLen+ct:headerLen+2*ct:headerLen+2*ct], file[headerLen:headerLen+ct]...)...), file[headerLen+2*ct:]...),
	}
	for name, f := range cases {
		if _, err := open(f, "correct horse battery"); err == nil {
			t.Errorf("%s: accepted", name)
		}
	}
	if _, err := open([]byte("not a backup at all, just text"), "x"); !errors.Is(err, ErrFormat) {
		t.Errorf("text: %v, want ErrFormat", err)
	}
}

func flip(b []byte, i int) []byte {
	c := append([]byte{}, b...)
	c[i] ^= 0x01
	return c
}
