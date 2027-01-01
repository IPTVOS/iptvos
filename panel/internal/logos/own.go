package logos

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"image"
	_ "image/jpeg" // an uploaded JPEG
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
	cfg, format, err := image.DecodeConfig(bytes.NewReader(data))
	if err != nil || len(data) > MaxUpload || (format != "png" && format != "jpeg") ||
		min(cfg.Width, cfg.Height) < 16 || max(cfg.Width, cfg.Height) > 4000 {
		return "", ErrImage
	}
	img, _, err := image.Decode(bytes.NewReader(data))
	if err != nil {
		return "", ErrImage
	}
	if long := max(cfg.Width, cfg.Height); long > ownPixels {
		small := image.NewNRGBA(image.Rect(0, 0, max(1, cfg.Width*ownPixels/long), max(1, cfg.Height*ownPixels/long)))
		draw.CatmullRom.Scale(small, small.Bounds(), img, img.Bounds(), draw.Src, nil)
		img = small
	}
	var out bytes.Buffer
	if err := png.Encode(&out, img); err != nil {
		return "", err
	}
	sum := sha256.Sum256(out.Bytes())
	p := path.Join(ownDir, "channels", hex.EncodeToString(sum[:12])+".png")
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
