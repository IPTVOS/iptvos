// Package backup is the panel's own backup (roadmap İ-19, plan 02): an
// encrypted file with the database, the settings and keys needed to restore
// it and the panel's stored files, kept on this server (DATA_DIR/backups),
// made on request or on a schedule with a retention, downloaded by the owner
// and restored on a new server by the installer (`install-panel.sh --restore
// <file>`, which runs `iptv-core backup-restore`). Nothing goes to the vendor.
//
// The file is encrypted with a passphrase the owner sets: scrypt derives an
// AES-256-GCM key, the archive is sealed in 64 KiB chunks (the STREAM
// construction: a random nonce prefix, a chunk counter and a last-chunk flag
// in every nonce, the header as additional data), so a cut, reordered or
// changed file is refused and a wrong passphrase fails on the first chunk.
package backup

import (
	"bufio"
	"bytes"
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"encoding/binary"
	"errors"
	"fmt"
	"io"

	"golang.org/x/crypto/scrypt"
)

const (
	magic     = "IPTVOSBK"
	formatV1  = 1
	chunkSize = 64 << 10
	saltLen   = 16
	prefixLen = 7
	headerLen = len(magic) + 1 + 3 + saltLen + prefixLen
	// MinPassphrase is the shortest passphrase the panel accepts.
	MinPassphrase = 12
)

// scrypt cost: N = 2^logN, r, p (64 MiB of memory for logN 16, r 8).
var defaultLogN byte = 16

// ErrPassphrase: the passphrase does not open the file (or the file was
// changed: the two cannot be told apart).
var ErrPassphrase = errors.New("wrong passphrase, or the backup file is damaged")

// ErrDamaged: it opens, but not to its end.
var ErrDamaged = errors.New("the backup file is damaged or cut off")

// ErrFormat: not a backup file of the panel.
var ErrFormat = errors.New("not an IPTV OS backup file")

func deriveKey(pass []byte, salt []byte, logN, r, p byte) (cipher.AEAD, error) {
	if logN < 10 || logN > 20 || r == 0 || r > 8 || p == 0 || p > 4 { // at most 1 GiB: the header is not authenticated before the key is made
		return nil, ErrFormat
	}
	key, err := scrypt.Key(pass, salt, 1<<logN, int(r), int(p), 32)
	if err != nil {
		return nil, err
	}
	block, err := aes.NewCipher(key)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(block)
}

func nonce(prefix []byte, n uint32, last bool) []byte {
	b := make([]byte, 12)
	copy(b, prefix)
	binary.BigEndian.PutUint32(b[prefixLen:], n)
	if last {
		b[11] = 1
	}
	return b
}

// encWriter seals what is written to it in chunks.
type encWriter struct {
	w      io.Writer
	aead   cipher.AEAD
	header []byte
	prefix []byte
	buf    []byte
	n      uint32
	closed bool
}

// NewWriter returns a writer that encrypts into w with pass; Close writes
// the last chunk (it must be called, or the file is incomplete).
func NewWriter(w io.Writer, pass []byte) (io.WriteCloser, error) {
	if len(pass) == 0 {
		return nil, errors.New("no passphrase")
	}
	salt := make([]byte, saltLen)
	prefix := make([]byte, prefixLen)
	if _, err := rand.Read(salt); err != nil {
		return nil, err
	}
	if _, err := rand.Read(prefix); err != nil {
		return nil, err
	}
	logN, r, p := defaultLogN, byte(8), byte(1)
	aead, err := deriveKey(pass, salt, logN, r, p)
	if err != nil {
		return nil, err
	}
	h := make([]byte, 0, headerLen)
	h = append(h, magic...)
	h = append(h, formatV1, logN, r, p)
	h = append(h, salt...)
	h = append(h, prefix...)
	if _, err := w.Write(h); err != nil {
		return nil, err
	}
	return &encWriter{w: w, aead: aead, header: h, prefix: prefix, buf: make([]byte, 0, chunkSize)}, nil
}

func (e *encWriter) Write(p []byte) (int, error) {
	if e.closed {
		return 0, errors.New("backup: write after close")
	}
	written := 0
	for len(p) > 0 {
		// a full chunk is sealed only when more follows: the last one carries the flag
		if len(e.buf) == chunkSize {
			if err := e.seal(false); err != nil {
				return written, err
			}
		}
		k := copy(e.buf[len(e.buf):chunkSize], p)
		e.buf = e.buf[:len(e.buf)+k]
		p = p[k:]
		written += k
	}
	return written, nil
}

func (e *encWriter) seal(last bool) error {
	if e.n == ^uint32(0) {
		return errors.New("backup: file too large")
	}
	out := e.aead.Seal(nil, nonce(e.prefix, e.n, last), e.buf, e.header)
	e.n++
	e.buf = e.buf[:0]
	_, err := e.w.Write(out)
	return err
}

func (e *encWriter) Close() error {
	if e.closed {
		return nil
	}
	e.closed = true
	return e.seal(true)
}

// decReader opens what NewWriter wrote.
type decReader struct {
	r      *bufio.Reader
	aead   cipher.AEAD
	header []byte
	prefix []byte
	n      uint32
	plain  []byte
	done   bool
	err    error
}

// NewReader checks the header of r and returns the decrypted stream. A
// wrong passphrase is reported here (the first chunk does not open).
func NewReader(r io.Reader, pass []byte) (io.Reader, error) {
	br := bufio.NewReaderSize(r, chunkSize+64)
	h := make([]byte, headerLen)
	if _, err := io.ReadFull(br, h); err != nil {
		return nil, ErrFormat
	}
	if !bytes.Equal(h[:len(magic)], []byte(magic)) {
		return nil, ErrFormat
	}
	if h[len(magic)] != formatV1 {
		return nil, fmt.Errorf("%w (format %d is newer than this panel)", ErrFormat, h[len(magic)])
	}
	o := len(magic) + 1
	aead, err := deriveKey(pass, h[o+3:o+3+saltLen], h[o], h[o+1], h[o+2])
	if err != nil {
		return nil, err
	}
	d := &decReader{r: br, aead: aead, header: h, prefix: h[o+3+saltLen:]}
	if err := d.next(); err != nil {
		return nil, err
	}
	return d, nil
}

func (d *decReader) next() error {
	ct := make([]byte, chunkSize+d.aead.Overhead())
	k, err := io.ReadFull(d.r, ct)
	switch {
	case err == io.ErrUnexpectedEOF || err == io.EOF:
		ct = ct[:k]
	case err != nil:
		return err
	}
	last := k < len(ct)
	if !last { // a full chunk: the last one when nothing follows
		if _, perr := d.r.Peek(1); perr == io.EOF {
			last = true
		}
	}
	plain, oerr := d.aead.Open(nil, nonce(d.prefix, d.n, last), ct, d.header)
	if oerr != nil {
		if d.n == 0 {
			return ErrPassphrase
		}
		return ErrDamaged
	}
	d.n++
	d.plain = plain
	d.done = last
	return nil
}

func (d *decReader) Read(p []byte) (int, error) {
	for len(d.plain) == 0 {
		if d.err != nil {
			return 0, d.err
		}
		if d.done {
			return 0, io.EOF
		}
		if err := d.next(); err != nil {
			d.err = err
			return 0, err
		}
	}
	k := copy(p, d.plain)
	d.plain = d.plain[k:]
	return k, nil
}
