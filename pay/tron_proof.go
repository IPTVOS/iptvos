package main

import (
	"bytes"
	"encoding/hex"
	"fmt"
	"strings"
	"time"

	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"golang.org/x/crypto/sha3"
)

// Never accept a message or address from the browser. The private provider
// binds the single-use challenge to the authenticated actor and store.
func (c *console) receiverMessage(view *poolSnapshot, slot poolReceiver, now int64) string {
	if view.Mode != "Shasta" || view.Store != c.TronWatchStore || slot.Verified || slot.Deadline <= now || slot.Deadline-now > 300 || len(slot.Challenge) != 32 || slot.Number < 1 || slot.Number > 64 {
		return ""
	}
	if _, err := hex.DecodeString(slot.Challenge); err != nil {
		return ""
	}
	if addr, ok := base58Check(slot.Address); !ok || len(addr) != 21 || addr[0] != 0x41 {
		return ""
	}
	return fmt.Sprintf("11Pay receiver verification (Shasta testnet)\nThis message does not authorize a payment.\nOrigin %s\nStore %s\nReceiver %d\nAddress %s\nExpires %s\nNonce %s", c.Origin, view.Store, slot.Number, slot.Address, time.Unix(slot.Deadline, 0).UTC().Format(time.RFC3339), slot.Challenge)
}

// TronWeb signMessageV2 uses a decimal UTF-8 byte length and r || s || v.
func receiverSigned(address, message, signature string) bool {
	if message == "" {
		return false
	}
	signature = strings.TrimPrefix(signature, "0x")
	if len(signature) != 130 {
		return false
	}
	raw, err := hex.DecodeString(signature)
	if err != nil {
		return false
	}
	v := raw[64]
	if v <= 1 {
		v += 27
	}
	if v != 27 && v != 28 {
		return false
	}
	addr, ok := base58Check(address)
	if !ok || len(addr) != 21 || addr[0] != 0x41 {
		return false
	}
	h := sha3.NewLegacyKeccak256()
	fmt.Fprintf(h, "\x19TRON Signed Message:\n%d%s", len(message), message)
	key, _, err := ecdsa.RecoverCompact(append([]byte{v}, raw[:64]...), h.Sum(nil))
	if err != nil {
		return false
	}
	h.Reset()
	h.Write(key.SerializeUncompressed()[1:])
	return bytes.Equal(addr[1:], h.Sum(nil)[12:])
}
