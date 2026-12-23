package tickets

import (
	"encoding/json"
	"io"
	"mime"
	"net/http"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Keep the attachment allocation budget through the entire handler.
var uploads = make(chan struct{}, 2)

func ReserveUpload(w http.ResponseWriter, r *http.Request) (func(), bool) {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "multipart/form-data" {
		return func() {}, true
	}
	select {
	case uploads <- struct{}{}:
		return func() { <-uploads }, true
	default:
		w.Header().Set("Retry-After", "5")
		http.Error(w, http.StatusText(http.StatusTooManyRequests), http.StatusTooManyRequests)
		return nil, false
	}
}

// ReadForm reads JSON, or multipart with the JSON in "data" and files in "files".
func ReadForm(w http.ResponseWriter, r *http.Request, v any) ([]store.TicketFile, error) {
	ct, _, _ := mime.ParseMediaType(r.Header.Get("Content-Type"))
	if ct != "multipart/form-data" {
		dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 1<<20))
		dec.DisallowUnknownFields()
		return nil, dec.Decode(v)
	}
	r.Body = http.MaxBytesReader(w, r.Body, 110<<20)
	if err := r.ParseMultipartForm(1 << 20); err != nil {
		return nil, err
	}
	if len(r.MultipartForm.File["files"]) > MaxFiles {
		return nil, ErrTooManyFile
	}
	if len(r.FormValue("data")) > 1<<20 {
		return nil, ErrInvalid
	}
	dec := json.NewDecoder(strings.NewReader(r.FormValue("data")))
	dec.DisallowUnknownFields()
	if err := dec.Decode(v); err != nil {
		return nil, err
	}
	var files []store.TicketFile
	for _, fh := range r.MultipartForm.File["files"] {
		if fh.Size > 20<<20 {
			return nil, ErrFileTooBig
		}
		f, err := fh.Open()
		if err != nil {
			return nil, err
		}
		data, err := io.ReadAll(io.LimitReader(f, 21<<20))
		f.Close()
		if err != nil {
			return nil, err
		}
		files = append(files, store.TicketFile{Name: fh.Filename, Data: data})
	}
	return files, nil
}

// WriteFile sends a stored attachment safely (never rendered as a page).
func WriteFile(w http.ResponseWriter, att *store.TicketAttachment, data []byte) {
	w.Header().Set("Content-Type", att.Mime)
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Content-Security-Policy", "default-src 'none'; img-src 'self'; media-src 'self'; style-src 'unsafe-inline'")
	disp := "attachment"
	if strings.HasPrefix(att.Mime, "image/") || strings.HasPrefix(att.Mime, "video/") {
		disp = "inline"
	}
	w.Header().Set("Content-Disposition", mime.FormatMediaType(disp, map[string]string{"filename": att.Name}))
	w.Header().Set("Cache-Control", "private, max-age=3600")
	_, _ = w.Write(data)
}
