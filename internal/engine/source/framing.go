package source

import (
	"errors"
	"io"
	"strconv"
	"strings"
)

// framing takes the body out of an HTTP/1.x answer's bytes: until the
// connection closes, a known length, or chunks. It is the state that goes to
// the next process with the connection (handoff.go); net/http keeps its own
// to itself.
type framing struct {
	Kind string `json:"kind"`           // one of the constants below
	Left int64  `json:"left,omitempty"` // bytes to come of the body, or of the chunk
	Step string `json:"step,omitempty"` // chunked: where between two chunks it stands
	Line string `json:"line,omitempty"` // the beginning of a line that was cut
}

const (
	untilClose = "close"
	byLength   = "length"
	byChunks   = "chunked"

	stepSize = ""      // a chunk's size line comes
	stepData = "data"  // its data
	stepEnd  = "crlf"  // the line end after its data
	stepTail = "trail" // the lines after the last chunk

	maxChunkLine = 4096
)

var errChunk = errors.New("malformed chunked encoding")

// each calls body for every piece of the body in raw, in order. io.EOF: the
// body ended.
func (f *framing) each(raw []byte, body func([]byte)) error {
	for {
		switch {
		case f.Kind == untilClose:
			if len(raw) > 0 {
				body(raw)
			}
			return nil
		case f.Kind == byLength || f.Step == stepData:
			n := min(int64(len(raw)), f.Left)
			if n > 0 {
				body(raw[:n])
			}
			raw = raw[n:]
			if f.Left -= n; f.Left > 0 {
				return nil
			}
			if f.Kind == byLength {
				return io.EOF
			}
			f.Step = stepEnd
		case f.Kind != byChunks:
			return errors.New("unknown body framing")
		default:
			i := 0
			for i < len(raw) && raw[i] != '\n' {
				i++
			}
			if len(f.Line)+i > maxChunkLine {
				return errChunk
			}
			f.Line += string(raw[:i])
			if i == len(raw) {
				return nil
			}
			raw = raw[i+1:]
			line := strings.TrimRight(f.Line, "\r")
			f.Line = ""
			switch f.Step {
			case stepEnd:
				if line != "" {
					return errChunk
				}
				f.Step = stepSize
			case stepTail:
				if line == "" {
					return io.EOF
				}
			default:
				size, _, _ := strings.Cut(line, ";") // an extension
				n, err := strconv.ParseInt(strings.TrimSpace(size), 16, 64)
				if err != nil || n < 0 {
					return errChunk
				}
				if f.Left, f.Step = n, stepData; n == 0 {
					f.Step = stepTail
				}
			}
		}
	}
}
