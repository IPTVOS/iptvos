package main

import (
	"bytes"
	"encoding/base64"
	"image/png"
	"log/slog"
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
		code, err := qrPNG(v.CheckoutURL)
		if err != nil {
			return registerView{}, err
		}
		out.QR = code
		out.URL = v.CheckoutURL
	}
	return out, nil
}

// qrPNG is the code as a base64 picture, without a quiet zone.
func qrPNG(text string) (string, error) {
	code, err := qr.Encode(text, qr.M, qr.Auto)
	if err != nil {
		return "", err
	}
	img, err := barcode.Scale(code, 384, 384)
	if err != nil {
		return "", err
	}
	var buf bytes.Buffer
	if err = png.Encode(&buf, img); err != nil {
		return "", err
	}
	return base64.StdEncoding.EncodeToString(buf.Bytes()), nil
}

// addressQR keeps the last codes, because a buyer's page asks every few
// seconds. Without a code the page still shows the address.
func (s *server) addressQR(address string) string {
	s.codesMu.Lock()
	defer s.codesMu.Unlock()
	if code, ok := s.codes[address]; ok {
		return code
	}
	code, err := qrPNG(address)
	if err != nil {
		slog.Warn("no QR code for a receiving address", "err", err)
		return ""
	}
	if s.codes == nil || len(s.codes) >= 256 {
		s.codes = map[string]string{}
	}
	s.codes[address] = code
	return code
}
