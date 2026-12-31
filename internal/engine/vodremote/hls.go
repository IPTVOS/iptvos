package vodremote

import (
	"bytes"
	"context"
	"crypto/aes"
	"crypto/cipher"
	"crypto/hkdf"
	"crypto/rand"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"io"
	"net/http"
	"net/url"
	"path"
	"regexp"
	"strconv"
	"strings"
)

// sealer hides the addresses inside a playlist in the viewer's links.
type sealer struct{ aead cipher.AEAD }

func newSealer(key []byte) sealer {
	k, err := hkdf.Key(sha256.New, key, nil, "iptvos vod link v1", 32)
	if err != nil {
		panic(err) // only for a key length HKDF cannot make
	}
	b, _ := aes.NewCipher(k)
	g, _ := cipher.NewGCM(b)
	return sealer{g}
}

func (s sealer) seal(id, u string) string {
	nonce := make([]byte, s.aead.NonceSize())
	_, _ = rand.Read(nonce)
	return base64.RawURLEncoding.EncodeToString(s.aead.Seal(nonce, nonce, []byte(u), []byte(id)))
}

func (s sealer) open(id, link string) (string, error) {
	b, err := base64.RawURLEncoding.DecodeString(link)
	if err != nil || len(b) < s.aead.NonceSize() {
		return "", errLink
	}
	n := s.aead.NonceSize()
	u, err := s.aead.Open(nil, b[:n], b[n:], []byte(id))
	if err != nil {
		return "", errLink
	}
	return string(u), nil
}

// The links of an HLS title carry the login of the provider account it was
// opened with. They are sealed without it: a title that goes on with another
// account reads its segments with that one.
const userMark, passMark = "\x01user\x01", "\x01pass\x01"

// withoutLogin replaces the login in an address by marks: two folders in a
// row, or the query's username and password.
func withoutLogin(link string, src Source) string {
	if src.User == "" || src.Pass == "" {
		return link
	}
	if f := "/" + url.PathEscape(src.User) + "/" + url.PathEscape(src.Pass) + "/"; strings.Contains(link, f) {
		return strings.Replace(link, f, "/"+userMark+"/"+passMark+"/", 1)
	}
	head, query, ok := strings.Cut(link, "?")
	if !ok {
		return link
	}
	query, frag, _ := strings.Cut(query, "#")
	parts := strings.Split(query, "&")
	user, pass := -1, -1
	for i, p := range parts {
		name, raw, _ := strings.Cut(p, "=")
		v, err := url.QueryUnescape(raw)
		if err != nil {
			continue
		}
		if name == "username" && v == src.User {
			user = i
		}
		if name == "password" && v == src.Pass {
			pass = i
		}
	}
	if user < 0 || pass < 0 {
		return link
	}
	parts[user], parts[pass] = "username="+userMark, "password="+passMark
	if frag != "" {
		frag = "#" + frag
	}
	return head + "?" + strings.Join(parts, "&") + frag
}

// withLogin puts the login of the title's account in the place of the marks.
func withLogin(link string, src Source) (string, error) {
	if !strings.Contains(link, userMark) {
		return link, nil
	}
	if src.User == "" || src.Pass == "" {
		return "", errLink // its account is gone: the player opens the title anew
	}
	if strings.Contains(link, "/"+userMark+"/") {
		return strings.NewReplacer(userMark, url.PathEscape(src.User), passMark, url.PathEscape(src.Pass)).Replace(link), nil
	}
	return strings.NewReplacer(userMark, url.QueryEscape(src.User), passMark, url.QueryEscape(src.Pass)).Replace(link), nil
}

type playlistKey struct{}

// Playlist marks a request for a link of a title's playlist: its player
// pauses between two of them.
func Playlist(ctx context.Context) context.Context {
	return context.WithValue(ctx, playlistKey{}, true)
}

// InPlaylist tells whether ctx is of such a request.
func InPlaylist(ctx context.Context) bool { v, _ := ctx.Value(playlistKey{}).(bool); return v }

var uriAttr = regexp.MustCompile(`URI="([^"]*)"`)

// playlist sends an HLS playlist with every address in it replaced by a link
// of this server.
func (rl *Relay) playlist(w http.ResponseWriter, r *http.Request, resp *http.Response, q Request) error {
	if q.Link == nil {
		return ErrType
	}
	if r.Method == http.MethodHead {
		safeHeaders(w.Header(), "application/vnd.apple.mpegurl")
		w.WriteHeader(http.StatusOK)
		return nil
	}
	b, err := io.ReadAll(io.LimitReader(resp.Body, maxPlaylist+1))
	if err != nil || len(b) > maxPlaylist {
		return errors.New("the source's playlist could not be read")
	}
	b = bytes.TrimPrefix(b, []byte("\xEF\xBB\xBF"))
	if !bytes.HasPrefix(b, []byte("#EXTM3U")) {
		return ErrType
	}
	out, err := rl.rewrite(string(b), resp.Request.URL, q)
	if err != nil {
		return err
	}
	safeHeaders(w.Header(), "application/vnd.apple.mpegurl")
	w.Header().Set("Content-Length", strconv.Itoa(len(out)))
	w.WriteHeader(http.StatusOK)
	if _, err := io.WriteString(w, out); err == nil && q.Sent != nil {
		q.Sent(len(out))
	}
	return nil
}

func (rl *Relay) rewrite(body string, base *url.URL, q Request) (string, error) {
	var bad error
	link := func(raw string) string {
		u, err := base.Parse(strings.TrimSpace(raw))
		if err != nil || (u.Scheme != "http" && u.Scheme != "https") {
			if err == nil && u.Scheme == "data" { // a key inside the playlist
				return raw
			}
			bad = errors.New("the source's playlist has an address that cannot be passed on")
			return ""
		}
		ext := strings.ToLower(path.Ext(u.Path))
		if _, ok := byExt[ext]; !ok && ext != ".m3u8" {
			ext = ".ts" // players look at the name
		}
		return q.Link(rl.seal.seal(q.ID, withoutLogin(u.String(), q.Source)), ext)
	}
	var sb strings.Builder
	for line := range strings.SplitSeq(body, "\n") {
		line = strings.TrimRight(line, "\r")
		t := strings.TrimSpace(line)
		switch {
		case t == "":
		case strings.HasPrefix(t, "#EXT"):
			line = uriAttr.ReplaceAllStringFunc(t, func(m string) string {
				return `URI="` + link(m[5:len(m)-1]) + `"`
			})
		case strings.HasPrefix(t, "#"):
			continue // a comment may name anything
		default:
			line = link(t)
		}
		if bad != nil {
			return "", bad
		}
		sb.WriteString(line)
		sb.WriteByte('\n')
	}
	return sb.String(), nil
}
