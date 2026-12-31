package epg

import (
	"bufio"
	"bytes"
	"errors"
	"io"
	"regexp"
	"strconv"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/unicode"
)

// ErrCharset: the characters of a guide are not what the file says they are.
var ErrCharset = errors.New("the guide's character encoding cannot be read")

const (
	charsetPeek = 256 << 10 // how far ahead a file is read to tell UTF-8 from the encoding it names
	badBytes    = 20        // stray bytes any guide in UTF-8 may have (shown as "\uFFFD")
	badShare    = 1000      // and one in this many of a large one; more is another encoding
	longestRef  = 16        // a character reference is not longer than this
)

var xmlEncoding = regexp.MustCompile(`^\s*<\?xml[^>]*?encoding\s*=\s*["']([^"']+)["']`)

// utf8Reader gives an XML file as UTF-8, whatever encoding it is in: UTF-8 (or
// nothing named), UTF-16 with its mark, or any encoding of the WHATWG list
// (ISO 8859, Windows, Cyrillic and East Asian ones). A file that names such
// an encoding but holds UTF-8, a common mistake, is read as UTF-8, and so is
// one that names an encoding nobody knows ("utf8mb4", "ANSI").
func utf8Reader(r io.Reader) *cleanReader {
	br := bufio.NewReaderSize(r, charsetPeek)
	head, _ := br.Peek(512)
	if len(head) >= 2 && (head[0] == 0xFE && head[1] == 0xFF || head[0] == 0xFF && head[1] == 0xFE) {
		return &cleanReader{br: bufio.NewReaderSize(unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM).NewDecoder().Reader(br), charsetPeek)}
	}
	m := xmlEncoding.FindSubmatch([]byte(strings.TrimPrefix(string(head), "\uFEFF")))
	if m == nil {
		return &cleanReader{br: br}
	}
	enc, err := htmlindex.Get(string(m[1]))
	if err != nil {
		return &cleanReader{br: br}
	}
	switch name, _ := htmlindex.Name(enc); name {
	case "utf-8", "replacement", "utf-16be", "utf-16le": // UTF-16 without its mark: the declaration could be read, so it is not
		return &cleanReader{br: br}
	}
	return &cleanReader{br: bufio.NewReaderSize(&legacyReader{br: br, enc: enc}, charsetPeek)}
}

// legacyReader decides at the first character beyond ASCII whether the file
// is in the encoding it names or in UTF-8.
type legacyReader struct {
	br  *bufio.Reader
	enc encoding.Encoding
	out io.Reader // decided
}

func (l *legacyReader) Read(p []byte) (int, error) {
	if l.out != nil {
		return l.out.Read(p)
	}
	buf, err := l.br.Peek(1)
	if len(buf) == 0 {
		return 0, err
	}
	buf, _ = l.br.Peek(l.br.Buffered())
	n := 0
	for n < len(buf) && n < len(p) && buf[n] < utf8.RuneSelf {
		n++
	}
	if n > 0 {
		copy(p, buf[:n])
		_, _ = l.br.Discard(n)
		return n, nil
	}
	if len(p) == 0 {
		return 0, nil
	}
	buf, _ = l.br.Peek(charsetPeek)
	for i := 1; i < utf8.UTFMax && i <= len(buf); i++ { // the window may end inside a character
		if utf8.RuneStart(buf[len(buf)-i]) {
			if !utf8.FullRune(buf[len(buf)-i:]) {
				buf = buf[:len(buf)-i]
			}
			break
		}
	}
	if len(buf) > 0 && utf8.Valid(buf) {
		l.out = l.br
	} else {
		l.out = l.enc.NewDecoder().Reader(l.br)
	}
	return l.out.Read(p)
}

// cleanReader passes UTF-8 on. Control characters XML does not allow, written
// as they are or as a reference ("&#x1F;"), become spaces, stray bytes the
// replacement character. When there are too many of those (garbled), the file
// is in an encoding it does not name.
type cleanReader struct {
	br         *bufio.Reader
	total, bad int64
}

func (c *cleanReader) garbled() bool { return c.bad > badBytes && c.bad*badShare > c.total }

func (c *cleanReader) Read(p []byte) (int, error) {
	if len(p) < longestRef { // the parser reads through a buffer of its own
		return 0, io.ErrShortBuffer
	}
	if _, err := c.br.Peek(1); err != nil {
		return 0, err
	}
	buf, _ := c.br.Peek(c.br.Buffered())
	n, used := 0, 0
	for used < len(buf) && n+utf8.UTFMax <= len(p) {
		b := buf[used]
		if (b == '&' || b >= utf8.RuneSelf) && len(buf)-used < longestRef { // the rest may not be in the buffer yet
			if used > 0 {
				break
			}
			buf, _ = c.br.Peek(longestRef)
		}
		if b < utf8.RuneSelf {
			size := 1
			if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
				b = ' '
			} else if b == '&' {
				if s := illegalRef(buf[used:]); s > 0 {
					b, size = ' ', s
				}
			}
			p[n] = b
			n, used = n+1, used+size
			continue
		}
		r, size := utf8.DecodeRune(buf[used:])
		if r == utf8.RuneError && size <= 1 {
			c.bad++
		}
		if r == 0xFFFE || r == 0xFFFF {
			r = utf8.RuneError
		}
		n += utf8.EncodeRune(p[n:], r)
		used += size
	}
	_, _ = c.br.Discard(used)
	c.total += int64(used)
	return n, nil
}

// illegalRef is the length of the character reference b starts with when it
// names a character XML does not allow, else 0.
func illegalRef(b []byte) int {
	if len(b) < 4 || b[1] != '#' {
		return 0
	}
	end := bytes.IndexByte(b[:min(len(b), longestRef)], ';')
	if end < 0 {
		return 0
	}
	num, base := string(b[2:end]), 10
	if num != "" && (num[0] == 'x' || num[0] == 'X') {
		num, base = num[1:], 16
	}
	v, err := strconv.ParseUint(num, base, 32)
	if err != nil || v >= 0x20 && v != 0xFFFE && v != 0xFFFF || v == '\t' || v == '\n' || v == '\r' {
		return 0
	}
	return end + 1
}
