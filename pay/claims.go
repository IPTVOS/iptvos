package main

import (
	"net/http"
	"strings"
	"time"

	"github.com/btcsuite/btcd/btcutil/bech32"
)

// Never include this object in a store or invoice response. The address is
// returned only on an authenticated, owner-initiated review.
type claim struct {
	Digest  string
	Expires time.Time
	Cipher  []byte
}

func destinationPrefix(coin, network string) string {
	switch coin + "/" + network {
	case "BTC/mainnet":
		return "bc"
	case "BTC/testnet":
		return "tb"
	case "LTC/mainnet":
		return "ltc"
	case "LTC/testnet":
		return "tltc"
	}
	return ""
}
func validDestination(raw, hrp string) bool {
	if hrp == "" || len(raw) > 90 || strings.ToLower(raw) != raw {
		return false
	}
	network, words, version, err := bech32.DecodeGeneric(raw)
	if err != nil || network != hrp || len(words) < 2 {
		return false
	}
	program, err := bech32.ConvertBits(words[1:], 5, 8, false)
	if err != nil {
		return false
	}
	switch words[0] {
	case 0:
		return version == bech32.Version0 && (len(program) == 20 || len(program) == 32)
	case 1:
		return version == bech32.VersionM && len(program) == 32
	}
	return false
}
func (c *console) claim(s *server, r *http.Request, store string) (any, error) {
	var in struct{ Link, Invoice, Address string }
	if err := decodeConsole(r, &in); err != nil {
		return nil, err
	}
	action := r.PathValue("action")
	guest := action == "claim-status" || action == "claim-submit"
	var digest string
	if guest {
		parts := strings.Split(in.Link, ".")
		if len(parts) != 3 || len(parts[0]) != 18 || len(parts[2]) != 43 {
			return nil, errNotFound
		}
		store, in.Invoice, digest = parts[0], parts[1], hash(parts[2])
	}
	if !upstreamID.MatchString(in.Invoice) {
		return nil, errNotFound
	}
	// Check the token before taking a store write lock.
	var current payStore
	if !s.j.get("store/"+store, &current) || guest && !same(current.Claims[in.Invoice].Digest, digest) {
		return nil, errNotFound
	}
	var out any
	handle := func(st *payStore) error {
		v := st.Claims[in.Invoice]
		if guest && (!same(v.Digest, digest) || !s.now().Before(v.Expires)) {
			return errNotFound
		}
		var rec payRecord
		if !s.j.get("pay/"+in.Invoice, &rec) || rec.Store != store {
			return errNotFound
		}
		for _, refund := range st.Refunds {
			if refund.Invoice != in.Invoice {
				continue
			}
			if action == "claim-revoke" {
				delete(st.Claims, in.Invoice)
				return nil
			}
			if rec.Refunded || !strings.HasPrefix(rec.Seen, "paid ") || receiptCoin(rec) != "" && !strings.EqualFold(receiptCoin(rec), refund.Coin) {
				if action == "claim-view" {
					out = map[string]any{"closed": true, "open": v.Digest != ""}
					return nil
				}
				return errNotFound
			}
			prefix := destinationPrefix(refund.Coin, c.Network)
			if prefix == "" {
				return errNotFound
			}
			box, err := s.box("claim/" + store + "/" + in.Invoice)
			if err != nil {
				return err
			}
			switch action {
			case "claim-status":
				status := "requested"
				if v.Cipher != nil {
					status = "received"
				}
				if refund.Transaction != "" {
					status = "recorded"
				}
				out = map[string]string{"merchant": st.Name, "amount": refund.Amount, "currency": refund.Currency, "coin": refund.Coin, "network": c.Network, "prefix": prefix, "status": status, "transaction": refund.Transaction}
				return nil
			case "claim-view":
				result := map[string]any{"open": v.Digest != "" && s.now().Before(v.Expires)}
				if len(v.Cipher) > 0 && s.now().Before(v.Expires) {
					addr, err := box.Open(nil, nil, v.Cipher, nil)
					if err != nil || !validDestination(string(addr), prefix) {
						return errNotFound
					}
					result["address"] = string(addr)
				}
				out = result
				return nil

			}
			if refund.Transaction != "" {
				return errNotFound
			}
			switch action {
			case "claim-link":
				if len(v.Cipher) > 0 && s.now().Before(v.Expires) {
					return bad("address", "Revoke the previous request first.")
				}
				raw := token(32)
				if st.Claims == nil {
					st.Claims = map[string]claim{}
				}
				st.Claims[in.Invoice] = claim{Digest: hash(raw), Expires: s.now().Add(24 * time.Hour)}
				out = map[string]string{"link": c.Origin + "/console/refund.html#" + store + "." + in.Invoice + "." + raw}
				return nil
			case "claim-submit":
				if len(v.Cipher) > 0 && s.now().Before(v.Expires) {
					return bad("address", "A destination was already submitted. Contact the seller.")
				}
				if !validDestination(in.Address, prefix) {
					return bad("address", "Check the network and native SegWit address.")
				}
				v.Cipher = box.Seal(nil, nil, []byte(in.Address), nil)
				st.Claims[in.Invoice] = v
				return nil
			}
		}
		return errNotFound
	}
	if action == "claim-status" || action == "claim-view" {
		err := handle(&current)
		return out, err
	}
	err := s.change(store, handle)
	return out, err
}

// Run outside payment locks. A store may have been updated after the scan,
// so validate live data under the store lock before removing closed requests.
func (s *server) cleanupClaims() {
	if s.console == nil {
		return
	}
	obsolete := func(store, id string, v claim) bool {
		var rec payRecord
		return !s.now().Before(v.Expires) || !s.j.get("pay/"+id, &rec) || rec.Store != store || rec.Refunded || !strings.HasPrefix(rec.Seen, "paid ")
	}
	for _, key := range s.j.list("store/") {
		var st payStore
		if !s.j.get(key, &st) {
			continue
		}
		for id, v := range st.Claims {
			if !obsolete(st.ID, id, v) {
				continue
			}
			if err := s.change(st.ID, func(current *payStore) error {
				for k, x := range current.Claims {
					if obsolete(current.ID, k, x) {
						delete(current.Claims, k)
					}
				}
				return nil
			}); err != nil {
				s.logAction("", st.ID, "refund request cleanup", "Failed")
			}
			break
		}
	}
}
func receiptCoin(rec payRecord) string {
	if rec.Coin != "" {
		return rec.Coin
	}
	if rec.Receipt != nil {
		return rec.Receipt.Coin
	}
	return ""
}
