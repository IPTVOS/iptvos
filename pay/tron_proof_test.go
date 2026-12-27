package main

import (
	"encoding/hex"
	"fmt"
	"testing"

	"github.com/btcsuite/btcd/btcec/v2"
	"github.com/btcsuite/btcd/btcec/v2/ecdsa"
	"github.com/btcsuite/btcd/btcutil/base58"
	"golang.org/x/crypto/sha3"
)

func TestReceiverProof(t *testing.T) {
	key, err := btcec.NewPrivateKey()
	if err != nil {
		t.Fatal(err)
	}
	defer key.Zero()
	hash := sha3.NewLegacyKeccak256()
	hash.Write(key.PubKey().SerializeUncompressed()[1:])
	addr := base58.CheckEncode(hash.Sum(nil)[12:], 0x41)
	c := console{Origin: "https://console.example.test", TronWatchStore: "st1111111111111111"}
	view := poolSnapshot{Mode: "Shasta", Store: c.TronWatchStore}
	slot := poolReceiver{Number: 1, Address: addr, Deadline: 1300, Challenge: "00112233445566778899aabbccddeeff"}
	message := c.receiverMessage(&view, slot, 1000)
	hash.Reset()
	fmt.Fprintf(hash, "\x19TRON Signed Message:\n%d%s", len(message), message)
	compact := ecdsa.SignCompact(key, hash.Sum(nil), false)
	sig := hex.EncodeToString(append(compact[1:], compact[0]))
	if !receiverSigned(networkNamed(shasta), addr, message, "0x"+sig) || !receiverSigned(networkNamed(shasta), addr, message, sig) {
		t.Fatal("valid proof rejected")
	}
	for _, badSig := range []string{"", sig[2:], sig + "00", sig[:128] + "02", sig[:128] + "ff"} {
		if receiverSigned(networkNamed(shasta), addr, message, badSig) {
			t.Fatal("malformed proof")
		}
	}
	if c.receiverMessage(&view, slot, 1300) != "" || c.receiverMessage(&view, slot, 999) != "" {
		t.Fatal("outside lifetime")
	}
	slot.Number++
	if receiverSigned(networkNamed(shasta), addr, c.receiverMessage(&view, slot, 1000), sig) {
		t.Fatal("cross slot")
	}
	slot.Number--
	c.Origin = "https://other.example.test"
	if receiverSigned(networkNamed(shasta), addr, c.receiverMessage(&view, slot, 1000), sig) {
		t.Fatal("cross origin")
	}
	view.Store = "other"
	if c.receiverMessage(&view, slot, 1000) != "" {
		t.Fatal("cross store")
	}
}
