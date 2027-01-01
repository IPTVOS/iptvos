package logos

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/image/draw"
)

const (
	ownDir = "own" // uploaded logos, beside the library's "countries" and "misc"
	// MaxUpload: the largest file taken.
	MaxUpload = 4 << 20
	ownPixels = 512 // the longer side of a stored logo
)

// ErrImage: the upload is not a usable picture.
var ErrImage = errors.New("the logo must be a PNG or JPEG image (16-4000 px, max 4 MB)")

// SaveOwn stores an uploaded channel logo and returns its URL (/logos/own/…).
// It is written anew as a PNG of at most 512 px, so nothing else a file may
// carry is kept, and named by its content: the same logo is stored once and a
// URL never changes what it shows.
func (l *Library) SaveOwn(data []byte) (string, error) {
	return l.saveOwn(data, "channels", ownPixels, false)
}

// titlePixels: the longer side of a stored poster, backdrop or episode picture.
const titlePixels = 1280

// SaveTitlePicture stores an uploaded poster, backdrop or episode picture of
// a movie or series: the same checks as a channel logo's, written anew as a
// JPEG (a photograph; what was transparent is black) of at most 1280 px.
func (l *Library) SaveTitlePicture(data []byte) (string, error) {
	return l.saveOwn(data, "titles", titlePixels, true)
}

func (l *Library) saveOwn(data []byte, sub string, pixels int, photo bool) (string, error) {
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || len(data) > MaxUpload || (format != "png" && format != "jpeg") ||
		min(cfg.Width, cfg.Height) < 16 || max(cfg.Width, cfg.Height) > 4000 {
		return "", ErrImage
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", ErrImage
	}
	if long := max(cfg.Width, cfg.Height); long > pixels {
		small := image.NewNRGBA(image.Rect(0, 0, max(1, cfg.Width*pixels/long), max(1, cfg.Height*pixels/long)))
		draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
	}
	var out bytes.Buffer
	ext := ".png"
	if photo {
		ext = ".jpg"
		flat := image.NewRGBA(img.Bounds())
		draw.Draw(flat, flat.Bounds(), image.Black, image.Point{}, draw.Src)
		draw.Draw(flat, flat.Bounds(), img, img.Bounds().Min, draw.Over)
		err = jpeg.Encode(&out, flat, &jpeg.Options{Quality: 88})
	} else {
		err = png.Encode(&out, img)
	}
	if err != nil {
		return "", err
	}
	sum := sha256.Sum256(out.Bytes())
	p := path.Join(ownDir, sub, hex.EncodeToString(sum[:12])+ext)
	dst := l.localPath(p)
	if _, err := os.Stat(dst); err == nil {
		now := time.Now() // uploaded again: as new for SweepTitlePictures
		_ = os.Chtimes(dst, now, now)
		return URLPrefix + p, nil
	}
	dir := path.Dir(dst)
	if err := os.MkdirAll(dir, 0o755); err != nil {
		return "", err
	}
	f, err := os.CreateTemp(dir, "*.tmp")
	if err != nil {
		return "", err
	}
	defer os.Remove(f.Name()) // gone once renamed
	_, err = f.Write(out.Bytes())
	err = errors.Join(err, f.Chmod(0o644), f.Close())
	if err == nil {
		err = os.Rename(f.Name(), dst)
	}
	if err != nil {
		return "", err
	}
	return URLPrefix + p, nil
}

// titlePictureAge: an uploaded picture no title shows stays this long, so one
// that is uploaded in an open form and not saved yet is not taken away.
const titlePictureAge = 24 * time.Hour

// SweepTitlePictures removes the uploaded title pictures (own/titles) that no
// title, season or episode shows or holds as a found value and that are
// older than a day. Only plain files of that one directory: nothing below
// it, no link is followed, and the channels' logos stay as they are.
func (l *Library) SweepTitlePictures(ctx context.Context) (int, error) {
	dir := l.localPath(path.Join(ownDir, "titles"))
	if fi, err := os.Lstat(dir); err != nil || !fi.IsDir() { // none yet, or not a directory of ours
		return 0, nil
	}
	entries, err := os.ReadDir(dir)
	if err != nil {
		return 0, err
	}
	before := time.Now().Add(-titlePictureAge)
	var old []string
	for _, e := range entries {
		fi, err := e.Info() // of the entry itself, as Lstat
		if err != nil || !fi.Mode().IsRegular() || fi.ModTime().After(before) {
			continue
		}
		if n := e.Name(); strings.HasSuffix(n, ".jpg") || strings.HasSuffix(n, ".tmp") { // .tmp: a write that never ended
			old = append(old, n)
		}
	}
	if len(old) == 0 {
		return 0, nil
	}
	// asked after the listing: a picture saved to a title meanwhile is in it
	used, err := l.st.TitlePicturesInUse(ctx)
	if err != nil {
		return 0, err
	}
	n := 0
	for _, name := range old {
		if used[name] {
			continue
		}
		if os.Remove(filepath.Join(dir, name)) == nil {
			n++
		}
	}
	return n, nil
}
