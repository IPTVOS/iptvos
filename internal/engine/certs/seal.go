package certs

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/rand"
	"errors"
)

// Seal encrypts a private key for storage on Main (AES-256-GCM with a
// 32-byte master key that lives outside the database).
func Seal(master, plain []byte) ([]byte, error) {
	g, err := gcm(master)
	if err != nil {
		return nil, err
	}
	nonce := make([]byte, g.NonceSize())
	if _, err := rand.Read(nonce); err != nil {
		return nil, err
	}
	return g.Seal(nonce, nonce, plain, []byte("iptv-os play key v1")), nil
}

// Open reverses Seal.
func Open(master, sealed []byte) ([]byte, error) {
	g, err := gcm(master)
	if err != nil {
		return nil, err
	}
	if len(sealed) < g.NonceSize() {
		return nil, errors.New("certs: sealed key too short")
	}
	return g.Open(nil, sealed[:g.NonceSize()], sealed[g.NonceSize():], []byte("iptv-os play key v1"))
}

func gcm(master []byte) (cipher.AEAD, error) {
	if len(master) != 32 {
		return nil, errors.New("certs: master key must be 32 bytes")
	}
	b, err := aes.NewCipher(master)
	if err != nil {
		return nil, err
	}
	return cipher.NewGCM(b)
}
