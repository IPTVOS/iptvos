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
	net := c.network(view.Mode)
	if net == nil || view.Mode == "" || view.Store != c.TronWatchStore || slot.Verified || slot.Deadline <= now || slot.Deadline-now > 300 || len(slot.Challenge) != 32 || slot.Number < 1 || slot.Number > 64 {
		return ""
	}
	if _, err := hex.DecodeString(slot.Challenge); err != nil {
		return ""
	}
	if !net.address(slot.Address) {
		return ""
	}
	scope := strings.TrimSuffix(net.Name, " Testnet") + " testnet"
	if net.Live {
		scope = net.Name + " main network"
	}
	return fmt.Sprintf("11Pay receiver verification (%s)\nThis message does not authorize a payment.\nOrigin %s\nStore %s\nReceiver %d\nAddress %s\nExpires %s\nNonce %s", scope, c.Origin, view.Store, slot.Number, slot.Address, time.Unix(slot.Deadline, 0).UTC().Format(time.RFC3339), slot.Challenge)
}

// TronWeb signMessageV2 and personal_sign (EIP-191) differ in the prefix only.
// Both use a decimal UTF-8 byte length and r || s || v.
func receiverSigned(net *payNetwork, address, message, signature string) bool {
	if message == "" || !net.address(address) {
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
	name, addr := "TRON", []byte(nil)
	if net.EVM {
		name = "Ethereum"
		addr, err = hex.DecodeString(address[2:])
	} else {
		decoded, _ := base58Check(address)
		addr = decoded[1:]
	}
	if err != nil {
		return false
	}
	h := sha3.NewLegacyKeccak256()
	fmt.Fprintf(h, "\x19%s Signed Message:\n%d%s", name, len(message), message)
	key, _, err := ecdsa.RecoverCompact(append([]byte{v}, raw[:64]...), h.Sum(nil))
	if err != nil {
		return false
	}
	h.Reset()
	h.Write(key.SerializeUncompressed()[1:])
	return bytes.Equal(addr, h.Sum(nil)[12:])
}
