package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"strings"

	"github.com/boombuler/barcode"
	"github.com/boombuler/barcode/qr"
)

// The code opens the hosted checkout. It never encodes a payment address,
// a console session or an upstream API credential.
type registerView struct {
	Amount, Currency, Status, QR, URL string
}

func registerInvoice(v *paymentView, source *bcInvoice) (registerView, error) {
	out := registerView{Amount: v.Amount, Currency: v.Currency, Status: v.Status}
	switch {
	case source.Status == "refunded":
		out.Status = "refunded"
	case source.Exception != "" && source.Exception != "none":
		out.Status = "review"
	case v.Status != "pending":
	case source.TimeLeft != nil && *source.TimeLeft <= 0:
		out.Status = "expired"
	case !webURL(v.CheckoutURL) || !strings.HasPrefix(v.CheckoutURL, "https://"):
		return registerView{}, errUpstream
	default:
		code, err := qr.Encode(v.CheckoutURL, qr.M, qr.Auto)
		if err != nil {
			return registerView{}, err
		}
		img, err := barcode.Scale(code, 384, 384)
		if err != nil {
			return registerView{}, err
		}
		var buf bytes.Buffer
		if err = png.Encode(&buf, img); err != nil {
			return registerView{}, err
		}
		out.QR = base64.StdEncoding.EncodeToString(buf.Bytes())
		out.URL = v.CheckoutURL
	}
	return out, nil
}
