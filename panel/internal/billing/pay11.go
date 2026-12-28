package billing

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

const pay11HookPath = "/api/billing/11pay/webhook/"

var (
	pay11Key = regexp.MustCompile(`^ipk_(st[0-9a-f]{16})\.[a-zA-Z0-9_-]{43}$`)
	pay11ID  = regexp.MustCompile(`^[a-zA-Z0-9_-]{1,128}$`)
	errPay11 = errors.New("11Pay verification failed")
)

type pay11Input struct {
	Action   string `json:"action"`
	ID       string `json:"id"`
	Revision int64  `json:"revision"`
	Origin   string `json:"origin"`
	Key      string `json:"api_key"`
}

func pay11Origin(raw string) (string, error) {
	u, err := url.Parse(strings.TrimRight(strings.TrimSpace(raw), "/"))
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.Path != "" || u.User != nil || strings.ContainsAny(raw, "?#") || len(raw) > 255 || !webhooks.ValidURL(u.String()) {
		return "", errPay11
	}
	if u.Port() == "443" {
		u.Host = strings.TrimSuffix(u.Host, ":443")
	}
	return strings.ToLower(u.String()), nil
}

func (s *Service) pay11Client(c *store.Pay11Connection) (*iptvosPay, error) {
	origin, err := pay11Origin(c.Origin)
	if err != nil || origin != c.Origin {
		return nil, errPay11
	}
	key, err := s.box.Open(c.KeyEnc)
	m := pay11Key.FindStringSubmatch(key)
	if err != nil || m == nil || m[1] != c.StoreID {
		return nil, errPay11
	}
	return &iptvosPay{base: origin, key: key, hc: s.sellerHC}, nil
}

func (s *Service) pay11Available(ctx context.Context, seller *int64) bool {
	c, err := s.st.SelectedPay11(ctx, seller)
	return err == nil && c.Enabled
}

func (s *Service) pay11Setup(w http.ResponseWriter, r *http.Request, seller *int64) {
	ctx := r.Context()
	cur, err := s.st.SelectedPay11(ctx, seller)
	if err != nil && !errors.Is(err, store.ErrNotFound) {
		s.Fail(w, r, err)
		return
	}
	if cur == nil {
		cur = &store.Pay11Connection{SellerID: seller}
	}
	reply := func(c *store.Pay11Connection) {
		httpx.JSON(w, 200, map[string]any{"connection": c, "webhook": c.HookID != ""})
	}
	if r.Method != http.MethodPost {
		reply(cur)
		return
	}
	var in pay11Input
	if decode(w, r, &in) != nil {
		s.bad(w, r, "invalid JSON")
		return
	}
	if cur.Revision != in.Revision || cur.ID != in.ID {
		httpx.Error(w, r, s.b, 409, "error.pay11_stale")
		return
	}
	result, err := s.updatePay11(ctx, cur, in)
	if err != nil {
		if errors.Is(err, store.ErrConflict) {
			httpx.Error(w, r, s.b, 409, "error.pay11_stale")
			return
		}
		if !errors.Is(err, errPay11) {
			s.Fail(w, r, err)
			return
		}
		httpx.Error(w, r, s.b, 422, "error.pay11_check")
		return
	}
	reply(result)
}

func (s *Service) updatePay11(ctx context.Context, cur *store.Pay11Connection, in pay11Input) (*store.Pay11Connection, error) {
	if in.ID != cur.ID || in.Revision != cur.Revision {
		return nil, store.ErrConflict
	}
	next := *cur
	switch in.Action {
	case "disable":
		if cur.ID == "" {
			return nil, errPay11
		}
		next.Enabled = false // Must work even when the upstream is unavailable.
	case "connect", "enable", "check":
		if in.Action == "connect" {
			origin, err := pay11Origin(in.Origin)
			key := strings.TrimSpace(in.Key)
			m := pay11Key.FindStringSubmatch(key)
			if err != nil || m == nil || cur.Enabled {
				return nil, errPay11
			}
			// Never forward saved credentials to a replacement origin.
			found, err := s.st.Pay11ByStore(ctx, cur.SellerID, origin, m[1])
			if err != nil && !errors.Is(err, store.ErrNotFound) {
				return nil, err
			}
			if found != nil {
				next = *found
			} else {
				next = store.Pay11Connection{ID: randomToken(24), Origin: origin, SellerID: cur.SellerID, StoreID: m[1]}
			}
			next.KeyEnc = s.box.Seal(key)
			next.Enabled = false
		} else if cur.ID == "" || in.Key != "" || in.Origin != "" {
			return nil, errPay11
		}
		client, err := s.pay11Client(&next)
		if err != nil {
			return nil, errPay11
		}
		var info struct {
			ID, Name string
			Ready    bool
		}
		if client.do(ctx, "GET", "/panel/store", "", nil, &info) != nil || info.ID != next.StoreID || !info.Ready || strings.TrimSpace(info.Name) == "" || len(info.Name) > 200 {
			return nil, errPay11
		}
		next.Name = info.Name
		if next.HookID != "" && in.Action != "connect" {
			var result struct{ Matches bool }
			if client.do(ctx, "POST", "/panel/check-webhook", "", map[string]string{"id": next.HookID, "url": s.publicURL + pay11HookPath + next.ID}, &result) != nil {
				return nil, errPay11
			}
			if !result.Matches {
				if in.Action == "check" {
					return nil, errPay11
				}
				if in.Action == "enable" && strings.HasPrefix(s.publicURL, "https://") {
					next.HookID, next.HookEnc = "", ""
				}
			}
		}
		if in.Action == "check" {
			return &next, nil
		}
		if in.Action == "enable" {
			next.Enabled = true
			if next.HookID == "" && strings.HasPrefix(s.publicURL, "https://") {
				secret := randomToken(32)
				id, err := client.CreateWebhook(ctx, s.publicURL+pay11HookPath+next.ID, secret)
				if err != nil || !pay11ID.MatchString(id) {
					return nil, errPay11
				}
				next.HookID, next.HookEnc = id, s.box.Seal(secret)
			}
		}
	default:
		return nil, errPay11
	}
	if err := s.st.SavePay11(ctx, &next, in.ID, in.Revision); err != nil {
		if in.Action == "enable" && cur.HookID != next.HookID && next.HookID != "" {
			if client, e := s.pay11Client(&next); e == nil {
				_ = client.DeleteWebhook(ctx, next.HookID)
			}
		}
		return nil, err
	}
	if cur.ID == next.ID && cur.HookID != "" && next.HookID != cur.HookID {
		if client, e := s.pay11Client(&next); e == nil {
			_ = client.DeleteWebhook(ctx, cur.HookID)
		}
	}
	return s.st.SelectedPay11(ctx, cur.SellerID)
}

func (s *Service) pay11Webhook(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	body, err := io.ReadAll(http.MaxBytesReader(w, r.Body, 16384))
	if err != nil {
		w.WriteHeader(400)
		return
	}
	c, err := s.st.Pay11ByID(ctx, r.PathValue("connection"))
	if err != nil || c.HookEnc == "" {
		w.WriteHeader(404)
		return
	}
	secret, err := s.box.Open(c.HookEnc)
	if err != nil || !validPaySignature(secret, body, r.Header.Get(PaySignatureHeader), time.Now()) {
		w.WriteHeader(401)
		return
	}
	var event struct {
		Type string `json:"type"`
		ID   string `json:"payment_id"`
	}
	if json.Unmarshal(body, &event) != nil || event.Type != "payment.updated" || !pay11ID.MatchString(event.ID) {
		w.WriteHeader(400)
		return
	}
	o, err := s.st.Pay11Order(ctx, c, event.ID)
	if errors.Is(err, store.ErrNotFound) || err == nil && o.Status == "paid" {
		w.WriteHeader(204)
		return
	}
	if err != nil || s.check(ctx, o) != nil {
		w.WriteHeader(503)
		return
	}
	w.WriteHeader(204)
}

func (s *Service) orderGateway(ctx context.Context, o *store.Order) (gateway, error) {
	if o.BySeller != (o.SellerID != nil) {
		return nil, ErrNotConfigured
	}
	switch o.Method {
	case "btcpay":
		c, _, err := s.clientFor(ctx, o.SellerID)
		return c, err
	case "11pay":
		c, err := s.st.Pay11ByID(ctx, o.Pay11Connection)
		if err != nil || (c.SellerID == nil) != (o.SellerID == nil) || c.SellerID != nil && *c.SellerID != *o.SellerID {
			return nil, ErrNotConfigured
		}
		client, err := s.pay11Client(c)
		if err != nil {
			return nil, err
		}
		client.expected = o
		return client, nil
	}
	return nil, ErrMethod
}
