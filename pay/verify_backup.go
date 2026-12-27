package main

import (
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"strings"
	"syscall"
	"time"
)

// A read-only check of an extracted gateway copy. Never initialize an empty
// installation, start workers, contact Bitcart, or print identifiers.
type backupAudit struct {
	Moves     int       `json:"moves"`
	Checked   time.Time `json:"checked"`
	Stores    int       `json:"stores"`
	Invoices  int       `json:"invoices"`
	Orders    int       `json:"orders"`
	Pending   int       `json:"pending"`
	Encrypted int       `json:"encrypted"`
}

func verifyBackup(dir string, out io.Writer) error {
	release, err := holdBackup(dir)
	if err != nil {
		return err
	}
	defer release()
	var report backupAudit
	if err := auditBackup(dir, &report); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(report)
}

func holdBackup(dir string) (func(), error) {
	for _, name := range []string{"journal", "secrets.json", "journal.lock", "console.json", "console-mainnet.json", "account-mail.json"} {
		info, err := os.Lstat(filepath.Join(dir, name))
		if os.IsNotExist(err) && name != "journal" && name != "secrets.json" {
			continue
		}
		if err != nil || !info.Mode().IsRegular() || info.Mode().Perm()&0077 != 0 {
			return nil, errors.New("missing or unsafe snapshot file")
		}
	}
	lock, err := os.Open(filepath.Join(dir, "journal.lock"))
	if os.IsNotExist(err) {
		return func() {}, nil
	}
	if err != nil {
		return nil, errors.New("cannot open snapshot lock")
	}
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_SH|syscall.LOCK_NB) != nil {
		lock.Close()
		return nil, errors.New("snapshot is in use")
	}
	return func() { lock.Close() }, nil
}

// The caller holds the snapshot lock until all comparisons finish.
func auditBackup(dir string, report *backupAudit) error {
	failure := errors.New("invalid or incomplete gateway snapshot")
	raw, err := os.ReadFile(filepath.Join(dir, "secrets.json"))
	var sec secrets
	if err != nil || json.Unmarshal(raw, &sec) != nil || sec.AdminKey == "" || sec.Password == "" || sec.Hook == "" {
		return failure
	}
	for _, file := range []string{"console.json", "console-mainnet.json"} {
		if c, err := loadConsole(filepath.Join(dir, file)); err != nil || c != nil && !c.validNetwork(file == "console-mainnet.json") {
			return errors.New("invalid saved console configuration")
		}
	}
	if _, err := loadMailer(dir); err != nil {
		return errors.New("invalid saved mail configuration")
	}
	f, err := os.Open(filepath.Join(dir, "journal"))
	if err != nil {
		return failure
	}
	defer f.Close()
	j := &journal{m: make(map[string]json.RawMessage)}
	if j.replay(f, true) != nil {
		return errors.New("snapshot journal is damaged or truncated")
	}
	s := server{j: j, cfg: config{AdminKey: sec.AdminKey}}
	*report = backupAudit{Checked: time.Now().UTC()}
	check := func(scope string, ciphertext []byte) bool {
		box, err := s.box(scope)
		if err != nil {
			return false
		}
		value, err := box.Open(nil, nil, ciphertext, nil)
		if err != nil || len(value) == 0 {
			return false
		}
		report.Encrypted++
		return true
	}
	if _, exists := j.m[hostMarker]; exists {
		var collector payStore
		if !j.get(hostMarker, &s.collector) || s.collector == "" || !j.get("store/"+s.collector, &collector) || collector.ID != s.collector || collector.Currency != "EUR" || collector.Parent != "" || collector.Bitcart == "" || len(collector.Wallets) == 0 {
			return failure
		}
	}
	indexed := map[string]bool{}
	allocated := map[string]bool{}
	reserved := map[string]bool{}
	for k := range j.m {
		prefix, id, _ := strings.Cut(k, "/")
		switch prefix {
		case "plan":
			var p subscription
			if !s.metered(id) || id == "" || j.m["store/"+id] == nil || !j.get(k, &p) || p.Store != id || p.Revision <= 0 {
				return failure
			}
			if (p.LastInvoice == "") != p.Until.IsZero() || !p.Until.IsZero() && (p.Anchor < 1 || p.Anchor > 31) {
				return failure
			}
			if p.Pending != "" {
				if reserved[p.Pending] || !strings.HasPrefix(p.Pending, "sub-") {
					return failure
				}
				reserved[p.Pending] = true
				if invoice, _, ok := p.invoice(&s); ok {
					if allocated[invoice] {
						return failure
					}
					allocated[invoice] = true
				} else {
					var idx string
					if p.Review || j.get("order/"+s.collector+"/"+hash("hosted/"+p.Pending), &idx) {
						return failure
					}
				}
			} else if p.Review {
				return failure
			}
			for _, invoice := range []string{p.LastInvoice, p.ClosedReview} {
				if invoice == "" {
					continue
				}
				var rec payRecord
				if allocated[invoice] || !j.get("pay/"+invoice, &rec) || reserved[rec.Order] || rec.Store != s.collector || rec.Currency != "EUR" || !sameAmount(rec.Amount, hostedPrice) || !strings.HasPrefix(rec.Order, "sub-") {
					return failure
				}
				allocated[invoice] = true
				reserved[rec.Order] = true
			}
		case "store":
			var st payStore
			if id == "" || !j.get(k, &st) || st.ID != id || !currencyRe.MatchString(st.Currency) {
				return failure
			}
			if w := st.Move; w != nil {
				if !upstreamID.MatchString(st.Bitcart) || !upstreamID.MatchString(w.ID) || assets[w.Coin+"/"+w.Network].Kind != "xpub" {
					return failure
				}
				if key, err := checkWalletKey("xpub", w.Key); err != nil || key != w.Key {
					return failure
				}
				matches := 0
				for _, old := range st.Wallets {
					if old.ID == w.ID || old.Key == w.Key && old.Network == w.Network {
						return failure
					}
					if old.Coin == w.Coin && old.Network == w.Network && old.Key != w.Key {
						matches++
					}
				}
				if matches > 1 || len(st.Wallets) == 0 {
					return failure
				}
				report.Moves++
			}
			if st.Parent != "" && (st.Parent == id || j.m["store/"+st.Parent] == nil) {
				return failure
			}
			linked := func(invoice string) bool {
				var r payRecord
				return invoice != "" && j.get("pay/"+invoice, &r) && r.Store == id
			}
			for _, refund := range st.Refunds {
				if !linked(refund.Invoice) {
					return failure
				}
			}
			for invoice, c := range st.Claims {
				if !linked(invoice) {
					return failure
				}
				if len(c.Cipher) > 0 && !check("claim/"+id+"/"+invoice, c.Cipher) {
					return failure
				}
			}
			for _, item := range st.Products {
				if _, ok := st.asset(item.File); item.File != "" && !ok {
					return failure
				}
			}
			for _, a := range st.Assets {
				if _, err := s.readAsset(dir, id, a); err != nil {
					return failure
				}
				report.Encrypted++
			}
			report.Stores++
		case "pay":
			var r payRecord
			if id == "" || !j.get(k, &r) || r.Order == "" || j.m["store/"+r.Store] == nil {
				return failure
			}
			if r.Buyer != nil && !check("buyer/"+r.Store+"/"+r.Order, r.Buyer.Cipher) {
				return failure
			}
			if r.Sale != nil && r.Sale.Items != nil && !validBasket(r.Sale, r.Amount) {
				return failure
			}
			if r.Sale != nil && r.Sale.File != "" {
				var st payStore
				if !j.get("store/"+r.Store, &st) {
					return failure
				}
				if _, ok := st.asset(r.Sale.File); !ok {
					return failure
				}
			}
			report.Invoices++
		case "upstream":
			var target string
			var r payRecord
			if !j.get(k, &target) || !j.get("pay/"+target, &r) || r.Tron == nil {
				return failure
			}
		case "download":
			store, invoice, ok := strings.Cut(id, "/")
			var r payRecord
			var pass assetPass
			if !ok || !j.get(k, &pass) || len(pass.Digest) != 64 || pass.Expires.IsZero() || !j.get("pay/"+invoice, &r) || r.Store != store || r.Sale == nil || r.Sale.File == "" {
				return failure
			}
		case "order":
			store, ref, ok := strings.Cut(id, "/")
			if !ok || ref == "" || j.m["store/"+store] == nil {
				return failure
			}
			var target string
			if j.get(k, &target) {
				var r payRecord
				if target == "" || indexed[target] || !j.get("pay/"+target, &r) || r.Store != store || r.UpstreamOrder != "" && (len(ref) != 64 || r.UpstreamOrder != store+"-"+ref[:32]) {
					return failure
				}
				indexed[target] = true
				report.Orders++
			} else {
				var intent paymentIntent
				if !j.get(k, &intent) || intent.Request == "" || intent.Created <= 0 {
					return failure
				}
				if intent.Buyer != nil && (intent.Basket == nil || !intent.Basket.Contact || !check("buyer/"+store+"/"+intent.Basket.Order, intent.Buyer.Cipher)) {
					return failure
				}
				if b := intent.Basket; b != nil {
					if b.Order == "" || hash("console/"+b.Order) != ref || b.Sale == nil || b.Contact != (intent.Buyer != nil) || !validPrice(b.Amount) || (b.Sale.Items != nil && !validBasket(b.Sale, b.Amount)) || (b.Sale.Items == nil && (b.Sale.Product == "" || b.Sale.Quantity < 1 || b.Sale.Quantity > 999)) {
						return failure
					}
					if b.Sale.File != "" {
						var st payStore
						if !j.get("store/"+store, &st) {
							return failure
						}
						if _, ok := st.asset(b.Sale.File); !ok {
							return failure
						}
					}
				}
				report.Pending++
			}
		case "security":
			var info accountSecurity
			if !j.get(k, &info) || len(info.Factor) > 0 && !check(k, info.Factor) {
				return failure
			}
		case "mail":
			var m mailTask
			if !j.get(k, &m) || !check(k, m.Cipher) {
				return failure
			}
		}
	}
	if len(indexed) != report.Invoices {
		return failure
	}
	return nil
}
