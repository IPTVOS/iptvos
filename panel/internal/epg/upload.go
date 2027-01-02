package epg

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"errors"
	"io"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// A guide from a file: the panel keeps the upload and reads it at every
// refresh like a download, so the days a long guide has beyond the window of
// the listings come in by themselves. The source's address names it,
// "upload:<id>/<file name>".

const (
	uploadScheme = "upload:"
	// MaxUpload bounds an uploaded guide (as it is sent, gzip or not).
	MaxUpload = 256 << 20
	// uploadKeep: a file no source names (the form was left) goes after a day.
	uploadKeep = 24 * time.Hour
)

var (
	// ErrUploadGone: the file of a source is not on the panel any more.
	ErrUploadGone = errors.New("the uploaded guide is no longer on the panel")
	// ErrNotGuide: the uploaded file is no XMLTV.
	ErrNotGuide = errors.New("the file is not an XMLTV guide")

	uploadRe = regexp.MustCompile(`^upload:([0-9a-f]{32})/([^/\\]{1,120})$`)
	errSeen  = errors.New("seen enough")
)

// SetUploadDir names the folder uploaded guides are kept in ("" = none are taken).
func (s *Service) SetUploadDir(dir string) { s.uploads = dir }

// IsUpload: the source's guide is an uploaded file.
func IsUpload(url string) bool { return strings.HasPrefix(url, uploadScheme) }

// uploadPath is the file of an upload's address; "" when it names none.
func (s *Service) uploadPath(url string) string {
	m := uploadRe.FindStringSubmatch(url)
	if m == nil || s.uploads == "" {
		return ""
	}
	return filepath.Join(s.uploads, m[1]+".xmltv")
}

// HasUpload: the address names a file that is there.
func (s *Service) HasUpload(url string) bool {
	p := s.uploadPath(url)
	if p == "" {
		return false
	}
	_, err := os.Stat(p)
	return err == nil
}

// Upload keeps a guide file (XMLTV, plain or gzip) and returns the address a
// source is made with. ErrNotGuide and ErrTooLarge are the file's fault.
func (s *Service) Upload(ctx context.Context, name string, r io.Reader) (string, error) {
	if s.uploads == "" {
		return "", errors.New("no folder for uploaded guides")
	}
	if err := os.MkdirAll(s.uploads, 0o750); err != nil {
		return "", err
	}
	s.sweepUploads(ctx)
	var raw [16]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", err
	}
	url := uploadScheme + hex.EncodeToString(raw[:]) + "/" + uploadName(name)
	path := s.uploadPath(url)
	dst, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_RDWR, 0o640)
	if err != nil {
		return "", err
	}
	defer dst.Close()
	_, err = io.Copy(dst, &capReader{r: r, left: MaxUpload})
	if err == nil {
		_, err = dst.Seek(0, io.SeekStart)
	}
	if err == nil {
		err = looksLikeGuide(dst)
	}
	if err != nil {
		_ = os.Remove(path)
		return "", err
	}
	return url, nil
}

// looksLikeGuide reads a guide until it names channels.
func looksLikeGuide(r io.Reader) error {
	now := time.Now()
	_, err := ParseEach(r, now.Add(-keepPast), now.Add(keepFuture), func(cs []store.EPGChannel, _ []store.EPGProgramme) error {
		if len(cs) > 0 {
			return errSeen
		}
		return nil
	})
	if errors.Is(err, errSeen) {
		return nil
	}
	return ErrNotGuide
}

// uploadName is a file's name as the source shows it.
func uploadName(name string) string {
	name = name[strings.LastIndexAny(name, `/\`)+1:]
	name = strings.Map(func(r rune) rune {
		if r < ' ' || r == 0x7f {
			return -1
		}
		return r
	}, strings.ToValidUTF8(name, ""))
	if name = strings.TrimSpace(clip(strings.TrimSpace(name), 120)); name == "" {
		return "guide.xml"
	}
	return name
}

// DropUpload deletes the file of a source that is gone or has another one.
func (s *Service) DropUpload(ctx context.Context, url string) {
	p := s.uploadPath(url)
	if p == "" {
		return
	}
	if used, err := s.usedUploads(ctx); err == nil && !used[filepath.Base(p)] {
		_ = os.Remove(p)
	}
}

// ImportUpload imports a source that has a new file, after an import of the
// old one that still runs.
func (s *Service) ImportUpload(ctx context.Context, src store.EPGSource) {
	for range 300 {
		if _, _, err := s.Import(ctx, &src); !errors.Is(err, ErrBusy) {
			return
		}
		time.Sleep(time.Second)
	}
	_ = s.st.EPGSourceDue(ctx, src.ID) // the next round
}

// usedUploads are the files a source names.
func (s *Service) usedUploads(ctx context.Context) (map[string]bool, error) {
	srcs, err := s.st.ListEPGSources(ctx)
	used := map[string]bool{}
	for _, src := range srcs {
		if p := s.uploadPath(src.URL); p != "" {
			used[filepath.Base(p)] = true
		}
	}
	return used, err
}

// sweepUploads deletes old files no source names.
func (s *Service) sweepUploads(ctx context.Context) {
	files, err := os.ReadDir(s.uploads)
	if err != nil {
		return
	}
	used, err := s.usedUploads(ctx)
	if err != nil {
		return // not known what is in use
	}
	for _, f := range files {
		if info, err := f.Info(); err == nil && !used[f.Name()] && time.Since(info.ModTime()) > uploadKeep {
			_ = os.Remove(filepath.Join(s.uploads, f.Name()))
		}
	}
}

// readUpload hands an uploaded guide to emit, as fetch does a download.
func (s *Service) readUpload(url string, emit func([]store.EPGChannel, []store.EPGProgramme) error) (Parsed, error) {
	p := s.uploadPath(url)
	if p == "" {
		return Parsed{}, ErrUploadGone
	}
	f, err := os.Open(p)
	if errors.Is(err, os.ErrNotExist) {
		return Parsed{}, ErrUploadGone
	}
	if err != nil {
		return Parsed{}, err
	}
	defer f.Close()
	now := time.Now()
	return ParseEachIn(f, now.Add(-keepPast), now.Add(keepFuture), s.languages(), emit)
}
