package fpmark

import (
	"bufio"
	"bytes"
	"context"
	"errors"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strings"
)

// FetchSegments is how many of an HLS playlist's newest segments Fetch
// reads.
const FetchSegments = 6

// Fetch reads a suspected restream at u into s (a Scanner), at most limit bytes: a
// stream or file (MPEG-TS, MP4, …: read until limit or its end), or an HLS
// playlist (a master playlist's first variant; its newest FetchSegments
// segments). c makes the requests (the panel's refuses private addresses).
// Encrypted HLS is not read.
func Fetch(ctx context.Context, c *http.Client, u string, limit int64, s io.Writer) error {
	base, err := url.Parse(u)
	if err != nil || (base.Scheme != "http" && base.Scheme != "https") || base.Host == "" {
		return errors.New("fingerprint: an http(s) address is needed")
	}
	left := limit
	for hop := 0; hop < 3; hop++ {
		body, err := get(ctx, c, base.String())
		if err != nil {
			return err
		}
		br := bufio.NewReaderSize(body, 64<<10)
		head, _ := br.Peek(7)
		if !bytes.Equal(head, []byte("#EXTM3U")) {
			n, err := io.Copy(s, io.LimitReader(br, left))
			body.Close()
			if err != nil && n > 0 && ctx.Err() != nil {
				return nil // a live stream, read for the time given
			}
			return err
		}
		pl, err := io.ReadAll(io.LimitReader(br, 1<<20))
		body.Close()
		if err != nil {
			return err
		}
		variant, segs, encrypted := parsePlaylist(pl)
		if encrypted {
			return errors.New("fingerprint: the playlist is encrypted")
		}
		if variant != "" {
			if base, err = base.Parse(variant); err != nil {
				return err
			}
			continue
		}
		if len(segs) > FetchSegments {
			segs = segs[len(segs)-FetchSegments:]
		}
		for _, seg := range segs {
			if left <= 0 {
				return nil
			}
			su, err := base.Parse(seg)
			if err != nil || (su.Scheme != "http" && su.Scheme != "https") {
				continue
			}
			b, err := get(ctx, c, su.String())
			if err != nil {
				return err
			}
			n, err := io.Copy(s, io.LimitReader(b, left))
			b.Close()
			left -= n
			if err != nil {
				return err
			}
		}
		return nil
	}
	return errors.New("fingerprint: too many playlists")
}

func get(ctx context.Context, c *http.Client, u string) (io.ReadCloser, error) {
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, u, nil)
	if err != nil {
		return nil, err
	}
	req.Header.Set("User-Agent", "iptv-fingerprint")
	resp, err := c.Do(req)
	if err != nil {
		return nil, err
	}
	if resp.StatusCode != http.StatusOK {
		resp.Body.Close()
		return nil, fmt.Errorf("fingerprint: %s answered %s", req.URL.Host, resp.Status)
	}
	return resp.Body, nil
}

// parsePlaylist returns a master playlist's first variant, or a media
// playlist's segment URIs.
func parsePlaylist(b []byte) (variant string, segs []string, encrypted bool) {
	inf := false
	for _, line := range strings.Split(string(b), "\n") {
		line = strings.TrimSpace(line)
		switch {
		case line == "":
		case strings.HasPrefix(line, "#EXT-X-STREAM-INF"):
			inf = true
		case strings.HasPrefix(line, "#EXT-X-KEY") && !strings.Contains(line, "METHOD=NONE"):
			encrypted = true
		case strings.HasPrefix(line, "#"):
		case inf:
			return line, nil, false
		default:
			segs = append(segs, line)
		}
	}
	return "", segs, encrypted
}
