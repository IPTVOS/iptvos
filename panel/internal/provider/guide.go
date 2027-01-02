package provider

// The guide (EPG) of a provider is fetched the provider's way: a guide whose
// address is on the provider's host, or that the provider's playlist names,
// goes out through its proxy or group like the playlist itself.

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"net/http"
	"net/url"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/store"
)

func guideHash(raw string) string {
	h := sha256.Sum256([]byte(strings.TrimSpace(raw)))
	return hex.EncodeToString(h[:])
}

func guideHashes(urls []string) []string {
	out := make([]string, len(urls))
	for i, u := range urls {
		out[i] = guideHash(u)
	}
	return out
}

// GuideClient is the client for the guide at raw (package epg); nil: it is no
// provider's, or the provider goes out directly. done ends its use. An error:
// the provider's way is not known now, and the guide is not fetched past it.
func (s *Service) GuideClient(ctx context.Context, raw string, timeout time.Duration) (c *http.Client, done func(), err error) {
	u, err := url.Parse(raw)
	if err != nil {
		return nil, nil, err
	}
	list, err := s.st.ListProviders(ctx)
	if err != nil {
		return nil, nil, err
	}
	named, err := s.st.ProvidersOfGuide(ctx, guideHash(raw))
	if err != nil {
		return nil, nil, err
	}
	var best *store.Provider
	rank := 0
	for i := range list {
		p := &list[i]
		if p.ProxyID == nil && p.ProxyGroupID == nil && p.ProxyEnc == "" {
			continue
		}
		n := 0
		if raw, err := s.box.Open(p.URLEnc); err == nil {
			if own, err := url.Parse(raw); err == nil && own.Hostname() != "" && strings.EqualFold(own.Hostname(), u.Hostname()) {
				n = 1
				if name := own.Query().Get("username"); name != "" && name == u.Query().Get("username") {
					n = 3 // the very line
				}
			}
		}
		if named[p.ID] {
			n = max(n, 2)
		}
		if n > rank {
			best, rank = p, n
		}
	}
	if best == nil {
		return nil, nil, nil
	}
	conn, err := s.Open(best)
	if err != nil {
		return nil, nil, err
	}
	c, done = s.client(timeout, conn, best.ID)
	return c, done, nil
}
