package logos

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	"image/jpeg"
	"image/png"
	"os"
	"path"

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
