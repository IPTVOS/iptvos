package epg

import (
	"bufio"
	"errors"
	"fmt"
	"io"
	"regexp"
	"strings"
	"unicode/utf8"

	"golang.org/x/text/encoding"
	"golang.org/x/text/encoding/htmlindex"
	"golang.org/x/text/encoding/unicode"
)

// ErrCharset: the characters of a guide cannot be read: an encoding the panel
// does not know, or bytes that are not what the file says they are.
var ErrCharset = errors.New("the guide's character encoding cannot be read")

const (
	charsetPeek = 256 << 10 // how far ahead a file is read to tell UTF-8 from the encoding it names
	badBytes    = 20        // stray bytes a guide in UTF-8 may have (shown as "\uFFFD"), more is another encoding
)

var xmlEncoding = regexp.MustCompile(`^\s*<\?xml[^>]*?encoding\s*=\s*["']([^"']+)["']`)

// utf8Reader gives an XML file as UTF-8, whatever encoding it is in: UTF-8 (or
// nothing named), UTF-16 with its mark, or any encoding of the WHATWG list
// (ISO 8859, Windows, Cyrillic and East Asian ones). A file that names such
// an encoding but holds UTF-8, a common mistake, is read as UTF-8.
func utf8Reader(r io.Reader) (io.Reader, error) {
	br := bufio.NewReaderSize(r, charsetPeek)
	head, _ := br.Peek(512)
	if len(head) >= 2 && (head[0] == 0xFE && head[1] == 0xFF || head[0] == 0xFF && head[1] == 0xFE) {
		return &cleanReader{br: bufio.NewReaderSize(unicode.UTF16(unicode.BigEndian, unicode.ExpectBOM).NewDecoder().Reader(br), charsetPeek)}, nil
	}
	m := xmlEncoding.FindSubmatch([]byte(strings.TrimPrefix(string(head), "\uFEFF")))
	if m == nil {
		return &cleanReader{br: br}, nil
	}
	label := strings.ToLower(strings.TrimSpace(string(m[1])))
	enc, err := htmlindex.Get(label)
	if err != nil {
		return nil, fmt.Errorf("%w: %q", ErrCharset, clip(label, 40))
	}
	name, _ := htmlindex.Name(enc)
	if name == "utf-8" || strings.HasPrefix(name, "utf-16") { // UTF-16 without its mark: the declaration could be read, so it is not
		return &cleanReader{br: br}, nil
	}
	return &cleanReader{br: bufio.NewReaderSize(&legacyReader{br: br, enc: enc}, charsetPeek)}, nil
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

// cleanReader passes UTF-8 on. Control characters XML does not allow become
// spaces, a few stray bytes the replacement character; more of them fail with
// ErrCharset: the file is in an encoding it does not name.
type cleanReader struct {
	br  *bufio.Reader
	bad int
}

func (c *cleanReader) Read(p []byte) (int, error) {
	if len(p) < utf8.UTFMax { // the parser reads through a buffer of its own
		return 0, io.ErrShortBuffer
	}
	if _, err := c.br.Peek(1); err != nil {
		return 0, err
	}
	buf, _ := c.br.Peek(c.br.Buffered())
	n, used := 0, 0
	for used < len(buf) && n+utf8.UTFMax <= len(p) {
		b := buf[used]
		if b < utf8.RuneSelf {
			if b < 0x20 && b != '\t' && b != '\n' && b != '\r' {
				b = ' '
			}
			p[n] = b
			n, used = n+1, used+1
			continue
		}
		if !utf8.FullRune(buf[used:]) { // the rest of the character is not in the buffer yet
			if used > 0 {
				break
			}
			if more, _ := c.br.Peek(utf8.UTFMax); len(more) > len(buf) {
				buf = more
			}
		}
		r, size := utf8.DecodeRune(buf[used:])
		if r == utf8.RuneError && size <= 1 {
			if c.bad++; c.bad > badBytes {
				return 0, fmt.Errorf("%w: it is not UTF-8", ErrCharset)
			}
		}
		if r == 0xFFFE || r == 0xFFFF {
			r = utf8.RuneError
		}
		n += utf8.EncodeRune(p[n:], r)
		used += size
	}
	_, _ = c.br.Discard(used)
	return n, nil
}
