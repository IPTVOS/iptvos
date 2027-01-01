package ffx

import (
	"context"
	"errors"
	"os/exec"
	"strconv"
	"strings"
	"time"
)

// Parts of a file decoded by Damaged, and how much of each.
const (
	sampleParts   = 8
	sampleSeconds = 5
	sampleTimeout = 2 * time.Minute // one part: a 4K file on a busy server
	sampleLines   = 3               // error lines in one part that count as damage by themselves
)

// damageMarks are FFmpeg's messages about a broken bitstream. Others are
// left out on purpose: a part that starts at an open GOP logs missing
// references for its first pictures, and that is no damage.
var damageMarks = []string{"Invalid NAL unit size", "Error splitting the input into NAL units", "Invalid data found when processing input",
	"error while decoding MB", "missing picture in access unit", "partial file"}

// Damaged decodes short parts all over a file and returns what FFmpeg says
// about broken data ("": nothing found). One odd message in one part is not
// enough. A file broken only between the parts is not noticed. err: it
// could not be checked now.
func (r *Runner) Damaged(ctx context.Context, path string, duration float64) (string, error) {
	if err := r.Available(); err != nil {
		return "", err
	}
	parts := sampleParts
	if duration < sampleParts*sampleSeconds {
		parts = 1
	}
	bad, said := 0, ""
	for i := range parts {
		at := duration * (float64(i) + 0.5) / float64(parts)
		if parts == 1 {
			at = 0
		}
		args := append([]string{"-hide_banner", "-nostdin", "-loglevel", "error", "-ss", strconv.FormatFloat(at, 'f', 3, 64)}, Input(path)...)
		args = append(args, "-t", strconv.Itoa(sampleSeconds), "-map", "0:V:0?", "-map", "0:a:0?", "-sn", "-dn", "-f", "null", "-")
		pctx, cancel := context.WithTimeout(ctx, sampleTimeout)
		out, err := r.errors(pctx, args)
		cancel()
		if err != nil {
			return "", err
		}
		n, first := damage(out)
		if n == 0 {
			continue
		}
		bad++
		if said == "" {
			said = first
		}
		if bad >= 2 || n >= sampleLines {
			return said, nil
		}
	}
	return "", nil
}

// damage counts the lines that say the data is broken, and returns the first.
func damage(stderr string) (n int, first string) {
	for _, l := range strings.Split(stderr, "\n") {
		for _, m := range damageMarks {
			if strings.Contains(l, m) {
				if n++; n == 1 {
					first = m
				}
				break
			}
		}
	}
	return n, first
}

// errors runs FFmpeg and returns its error output, also when it ends with
// an error of its own. err: it did not run, or was stopped.
func (r *Runner) errors(ctx context.Context, args []string) (string, error) {
	var errb tailBuffer
	_, err := r.runTo(ctx, r.FFmpeg, args, &errb)
	var re *RunError
	var ee *exec.ExitError
	if err != nil && !(errors.As(err, &re) && errors.As(re.Err, &ee) && ee.Exited()) {
		return "", err
	}
	return errb.String(), nil
}
