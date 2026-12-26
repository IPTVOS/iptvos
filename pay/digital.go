package main

import (
	"context"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"regexp"
	"strings"
	"time"
)

const assetLimit = 2 << 20
const storeLimit = 32 << 20

type storeAsset struct {
	ID, Name string
	Bytes    int
	Added    time.Time
}
type assetPass struct {
	Digest  string
	Expires time.Time
}

var assetName = regexp.MustCompile(`(?i)^[a-z0-9][a-z0-9 _-]{0,80}\.(pdf|png|jpe?g)$`)

func validAsset(name string, raw []byte) bool {
	if len(raw) == 0 || len(raw) > assetLimit || !assetName.MatchString(name) {
		return false
	}
	kind := map[string]string{".pdf": "application/pdf", ".jpg": "image/jpeg", ".jpeg": "image/jpeg", ".png": "image/png"}[strings.ToLower(filepath.Ext(name))]
	return kind != "" && http.DetectContentType(raw) == kind
}
func (st *payStore) asset(id string) (storeAsset, bool) {
	for _, a := range st.Assets {
		if id != "" && a.ID == id {
			return a, true
		}
	}
	return storeAsset{}, false
}
func assetPath(dir, store, id string) string {
	return filepath.Join(dir, "asset-"+hash(store+"/"+id))
}
func (s *server) readAsset(dir, store string, a storeAsset) ([]byte, error) {
	p := assetPath(dir, store, a.ID)
	info, err := os.Lstat(p)
	if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 || info.Size() > assetLimit+64 {
		return nil, errNotFound
	}
	f, err := os.Open(p)
	if err != nil {
		return nil, errNotFound
	}
	defer f.Close()
	cipher, err := io.ReadAll(io.LimitReader(f, assetLimit+65))
	if err != nil {
		return nil, errNotFound
	}
	box, err := s.box("asset/" + store + "/" + a.ID)
	if err != nil {
		return nil, errNotFound
	}
	raw, err := box.Open(nil, nil, cipher, nil)
	if err != nil || len(raw) != a.Bytes || !validAsset(a.Name, raw) {
		return nil, errNotFound
	}
	return raw, nil
}
func (s *server) uploadAsset(store string, r *http.Request) error {
	var in struct {
		Name string
		Body []byte
	}
	if err := decodeConsole(r, &in); err != nil {
		return err
	}
	if !validAsset(in.Name, in.Body) {
		return bad("file", "Choose a PDF, JPG or PNG up to 2 MiB. Use a simple file name.")
	}
	a := storeAsset{ID: token(18), Name: in.Name, Bytes: len(in.Body), Added: s.now()}
	dir := filepath.Dir(s.j.f.Name())
	p := assetPath(dir, store, a.ID)
	created := false
	err := s.change(store, func(st *payStore) error {
		if st.Paused {
			return errNotFound
		}
		total := a.Bytes
		for _, old := range st.Assets {
			total += old.Bytes
		}
		if len(st.Assets) >= 64 || total > storeLimit {
			return bad("quota", "This store has reached its file limit.")
		}
		box, err := s.box("asset/" + store + "/" + a.ID)
		if err != nil {
			return err
		}
		file, err := os.OpenFile(p, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return errors.New("cannot create product file")
		}
		_, writeErr := file.Write(box.Seal(nil, nil, in.Body, nil))
		if errors.Join(writeErr, file.Sync(), file.Close(), syncDir(dir)) != nil {
			_ = os.Remove(p)
			return errors.New("cannot persist product file")
		}
		created = true
		st.Assets = append(st.Assets, a)
		return nil
	})
	if err != nil && created {
		_ = os.Remove(p)
	}
	return err
}

// A link is a bearer capability. Store only its digest. Issue, replace,
// consume or revoke it under the same store lock as local refund requests.
func (c *console) fileLink(s *server, r *http.Request, store string) (any, error) {
	if !c.DigitalFiles {
		return nil, errNotFound
	}
	var in struct{ Invoice, Link string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	action := r.PathValue("action")
	guest := action == "download"
	var digest string
	if guest {
		parts := strings.Split(in.Link, ".")
		if len(parts) != 3 || !upstreamID.MatchString(parts[0]) || len(parts[2]) != 43 {
			return nil, errNotFound
		}
		store, in.Invoice, digest = parts[0], parts[1], hash(parts[2])
	}
	if !upstreamID.MatchString(in.Invoice) {
		return nil, errNotFound
	}
	k := "download/" + store + "/" + in.Invoice
	valid := func() bool {
		var pass assetPass
		return s.j.get(k, &pass) && s.now().Before(pass.Expires) && same(pass.Digest, digest)
	}
	if guest && !valid() {
		return nil, errNotFound
	}
	defer s.lock("store/" + store)()
	if action == "revoke-download" {
		var old assetPass
		if !s.j.get(k, &old) {
			return nil, errNotFound
		}
		return nil, s.j.put(k, nil)
	}
	if guest && !valid() {
		return nil, errNotFound
	}
	var rec payRecord
	var st payStore
	if !s.j.get("store/"+store, &st) || st.Paused || !s.j.get("pay/"+in.Invoice, &rec) || rec.Store != store || rec.Sale == nil || rec.Refunded {
		return nil, errNotFound
	}
	a, ok := st.asset(rec.Sale.File)
	if !ok {
		return nil, errNotFound
	}
	for _, x := range st.Refunds {
		if x.Invoice == in.Invoice {
			return nil, errNotFound
		}
	}
	body, err := s.readAsset(filepath.Dir(s.j.f.Name()), store, a)
	if err != nil {
		return nil, errNotFound
	}
	if !s.canDeliverFile(r.Context(), in.Invoice, rec) {
		return nil, bad("payment", "A verified full payment is required.")
	}
	var latest payRecord
	if !s.j.get("pay/"+in.Invoice, &latest) || latest.Refunded || latest.Store != store || latest.Sale == nil || latest.Sale.File != a.ID {
		return nil, errNotFound
	}
	if guest {
		if !valid() {
			return nil, errNotFound
		}
		if err = s.j.put(k, nil); err != nil {
			return nil, err
		}
		s.logAction("", store, "file download", "Released")
		return map[string]any{"name": a.Name, "body": body}, nil
	}
	raw := token(32)
	pass := assetPass{hash(raw), s.now().Add(24 * time.Hour)}
	if err = s.j.put(k, pass); err != nil {
		return nil, err
	}
	return map[string]any{"link": c.Origin + "/console/download.html#" + store + "." + in.Invoice + "." + raw, "expires": pass.Expires}, nil
}
func (s *server) canDeliverFile(ctx context.Context, id string, rec payRecord) bool {
	v, err := s.checkInvoice(ctx, id, &rec)
	return err == nil && v.Status == "complete" && (v.Exception == "" || v.Exception == "none") && validPrice(rec.Amount) && sameAmount(rec.Amount, v.SentPrice)
}

// A file referenced by a sale must remain available, even if the catalog
// changes. The catalog lock also covers in-flight sales and buyer offers.
func (s *server) removeAsset(store string, r *http.Request) error {
	var in struct{ ID string }
	if err := decodeConsole(r, &in); err != nil {
		return err
	}
	if err := s.change(store, func(st *payStore) error {
		if _, ok := st.asset(in.ID); !ok || st.Paused {
			return errNotFound
		}
		used := bad("in_use", "Files attached to a product or invoice cannot be removed.")
		for _, item := range st.Products {
			if item.File == in.ID {
				return used
			}
		}
		for _, held := range s.heldBaskets(store) {
			if held.Sale.File == in.ID {
				return used
			}
		}
		for _, key := range s.j.list("pay/") {
			var rec payRecord
			if !s.j.get(key, &rec) || rec.Store == store && rec.Sale != nil && rec.Sale.File == in.ID {
				return used
			}
		}
		for i, a := range st.Assets {
			if a.ID == in.ID {
				st.Assets = append(st.Assets[:i], st.Assets[i+1:]...)
				return nil
			}
		}
		return errNotFound
	}); err != nil {
		return err
	}
	if err := os.Remove(assetPath(filepath.Dir(s.j.f.Name()), store, in.ID)); err != nil && !os.IsNotExist(err) {
		return errors.New("cannot remove unused file")
	}
	return nil
}
