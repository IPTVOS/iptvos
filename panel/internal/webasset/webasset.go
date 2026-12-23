// Package webasset loads a built UI (embedded files) once, pre-compresses
// its text files and serves them with the pages' security headers (the
// panel's UI, package web).
package webasset

import (
	"bytes"
	"compress/gzip"
	"io/fs"
	"mime"
	"net/http"
	"path"
	"strings"
)

// Asset is one built file.
type Asset struct {
	Data, GZ []byte
	CType    string
}

// Load reads every file below root.
func Load(fsys fs.FS, root string) map[string]Asset {
	out := map[string]Asset{}
	_ = fs.WalkDir(fsys, root, func(p string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() {
			return nil
		}
		data, err := fs.ReadFile(fsys, p)
		if err != nil {
			return nil
		}
		name := strings.TrimPrefix(p, root+"/")
		a := Asset{Data: data, CType: mime.TypeByExtension(path.Ext(name))}
		if a.CType == "" {
			a.CType = "application/octet-stream"
		}
		switch path.Ext(name) {
		case ".js", ".css", ".html", ".svg", ".json":
			var buf bytes.Buffer
			zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
			_, _ = zw.Write(data)
			_ = zw.Close()
			if buf.Len() < len(data) {
				a.GZ = buf.Bytes()
			}
		}
		out[name] = a
		return nil
	})
	return out
}

// Serve writes an asset (gzip when accepted).
func Serve(w http.ResponseWriter, r *http.Request, a Asset, cache string) {
	h := w.Header()
	h.Set("Content-Type", a.CType)
	h.Set("Cache-Control", cache)
	h.Set("X-Content-Type-Options", "nosniff")
	if strings.HasPrefix(a.CType, "text/html") {
		// Pages are never framed (clickjacking of the panel or the checkout), and
		// tokens in their URLs (reset, verification) do not leak to other sites.
		h.Set("X-Frame-Options", "DENY")
		// scripts only from here (no inline ones anywhere); streams, logos and
		// posters come from anywhere; inline styles are React's style attributes
		h.Set("Content-Security-Policy", "default-src 'self'; script-src 'self'; object-src 'none'; base-uri 'self'; form-action 'self'; frame-ancestors 'none'; "+
			"style-src 'self' 'unsafe-inline'; img-src * data: blob:; media-src * data: blob:; connect-src *; font-src 'self' data:; worker-src 'self' blob:; frame-src 'self' blob:")
		if h.Get("Referrer-Policy") == "" { // the panels set the stricter no-referrer (access code)
			h.Set("Referrer-Policy", "same-origin")
		}
	}
	h.Add("Vary", "Accept-Encoding")
	if a.GZ != nil && strings.Contains(r.Header.Get("Accept-Encoding"), "gzip") {
		h.Set("Content-Encoding", "gzip")
		_, _ = w.Write(a.GZ)
		return
	}
	_, _ = w.Write(a.Data)
}
