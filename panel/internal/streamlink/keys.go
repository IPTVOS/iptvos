package streamlink

import (
	"crypto/ed25519"
	"encoding/json"
	"errors"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
)

// keyFile holds the link CA and the token key, sealed with SECRET_KEY
// (AES-GCM, secure.Box) and written 0600 into the panel's data directory.
const keyFile = "engine-link.key"

// Keys are Main's long-lived secrets: the link CA (signs the stream
// servers' client certificates and the control port's certificate) and the
// Ed25519 key that signs viewer tokens.
type Keys struct {
	CA    *uplink.CA
	Token ed25519.PrivateKey
}

type sealedKeys struct {
	CACert   []byte `json:"ca_cert"`
	CAKey    []byte `json:"ca_key"`
	TokenKey []byte `json:"token_key"` // the Ed25519 seed
}

// LoadKeys reads the keys from dir, making them once when the file does
// not exist. A file that cannot be opened (another SECRET_KEY) is an error,
// never a reason to make new keys: every enrolled server would be lost.
func LoadKeys(dir string, box *secure.Box) (*Keys, error) {
	if box == nil {
		return nil, errors.New("streamlink: SECRET_KEY is needed for the link keys")
	}
	path := filepath.Join(dir, keyFile)
	raw, err := os.ReadFile(path)
	if errors.Is(err, fs.ErrNotExist) {
		return makeKeys(dir, path, box)
	}
	if err != nil {
		return nil, err
	}
	plain, err := box.Open(string(raw))
	if err != nil {
		return nil, fmt.Errorf("streamlink: %s: %w", path, err)
	}
	var s sealedKeys
	if err := json.Unmarshal([]byte(plain), &s); err != nil {
		return nil, fmt.Errorf("streamlink: %s: %w", path, err)
	}
	ca, err := uplink.LoadCA(s.CACert, s.CAKey)
	if err != nil {
		return nil, err
	}
	if len(s.TokenKey) != ed25519.SeedSize {
		return nil, errors.New("streamlink: bad token key")
	}
	return &Keys{CA: ca, Token: ed25519.NewKeyFromSeed(s.TokenKey)}, nil
}

func makeKeys(dir, path string, box *secure.Box) (*Keys, error) {
	ca, err := uplink.NewCA("iptv-os panel link ca")
	if err != nil {
		return nil, err
	}
	_, tok, err := ed25519.GenerateKey(nil)
	if err != nil {
		return nil, err
	}
	certPEM, keyPEM, err := ca.PEM()
	if err != nil {
		return nil, err
	}
	body, _ := json.Marshal(sealedKeys{CACert: certPEM, CAKey: keyPEM, TokenKey: tok.Seed()})
	if err := os.MkdirAll(dir, 0o700); err != nil {
		return nil, err
	}
	// O_EXCL: two panels starting at once on one data directory keep one set
	f, err := os.OpenFile(path, os.O_WRONLY|os.O_CREATE|os.O_EXCL, 0o600)
	if errors.Is(err, fs.ErrExist) {
		return LoadKeys(dir, box)
	}
	if err != nil {
		return nil, err
	}
	if _, err := f.WriteString(box.Seal(string(body))); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err := f.Sync(); err != nil {
		f.Close()
		os.Remove(path)
		return nil, err
	}
	if err := f.Close(); err != nil {
		return nil, err
	}
	return &Keys{CA: ca, Token: tok}, nil
}
