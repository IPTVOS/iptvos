package provider

import (
	"context"
	"errors"

	"github.com/IPTVOS/iptvos/internal/engine/vodremote"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// TitleSource is how a movie, an episode or a VOD stream is asked for at its
// provider: the address, its user agent, referer and headers, and the
// provider's proxy. It carries credentials: never logged or shown.
func (s *Gate) TitleSource(ctx context.Context, rawURL string, req store.SourceRequest, providerID int64) (vodremote.Source, error) {
	src := vodremote.Source{URL: rawURL, UserAgent: req.UserAgent, Private: webhooks.AllowPrivateSources}
	if len(req.Headers) > 0 || req.Referer != "" {
		src.Headers = make(map[string]string, len(req.Headers)+1)
		for k, v := range req.Headers {
			src.Headers[k] = v
		}
		if req.Referer != "" {
			src.Headers["Referer"] = req.Referer
		}
	}
	if providerID == 0 {
		return src, nil
	}
	p, err := s.st.ProviderByID(ctx, providerID)
	if errors.Is(err, store.ErrNotFound) { // deleted: the title's own address is all there is
		return src, nil
	}
	if err != nil {
		return vodremote.Source{}, err
	}
	if !p.Enabled {
		return vodremote.Source{}, ErrDisabled
	}
	conn, err := s.Open(p)
	if err != nil {
		return vodremote.Source{}, err
	}
	src.Proxy = conn.ProxyRaw
	if conn.Route != nil { // Proxy beside it: for a stream server that knows no routes (streamlink strips what it cannot use)
		src.Route, src.Proxy = conn.Route, conn.Single
	}
	return src, nil
}
