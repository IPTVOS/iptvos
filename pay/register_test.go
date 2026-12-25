package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"testing"
)

func TestRegisterStatus(t *testing.T) {
	r, b := commerceRig(t)
	id := b.call("create", map[string]string{"order": "desk", "amount": "2.00"}, 200)["id"].(string)
	check := func(want string) map[string]any {
		t.Helper()
		out := b.call("register", map[string]string{"id": id}, 200)
		if out["Status"] != want || len(out) != 5 || want != "pending" && (out["QR"] != "" || out["URL"] != "") {
			t.Fatal("unexpected payment screen")
		}
		return out
	}
	view := check("pending")
	if view["URL"] != r.s.cfg.CheckoutURL+"/i/"+id {
		t.Fatal("wrong checkout URL")
	}
	raw, err := base64.StdEncoding.DecodeString(view["QR"].(string))
	if err != nil {
		t.Fatal(err)
	}
	img, err := png.Decode(bytes.NewReader(raw))
	if err != nil || img.Bounds().Dx() != 384 {
		t.Fatal("QR image")
	}
	r.f.invoices[id]["exception_status"] = "paid_partial"
	check("review")
	r.f.invoices[id]["exception_status"] = "none"
	r.f.set(id, "unconfirmed", "2.00")
	check("confirming")
	r.f.set(id, "complete", "2.00")
	check("paid")
	r.f.set(id, "refunded", "2.00")
	check("refunded")
	b.call("register", map[string]string{"id": "unknown"}, 404)
}
