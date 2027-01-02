package ingest

import (
	"crypto/aes"
	"crypto/cipher"
	"crypto/pbkdf2"
	"crypto/sha1" //nolint:gosec // SRT's key derivation is PBKDF2 with HMAC-SHA1
	"crypto/subtle"
	"encoding/binary"
	"errors"
)

// SRT's encryption: the sender makes the stream's keys (one, or two while it
// changes them) and sends them wrapped with a key that both sides derive
// from the passphrase (the key material message, in the handshake and again
// before every change). The payload is AES in counter mode with 128, 192 or
// 256 bits; a packet's counter starts from the message's salt and the
// packet's sequence number.

var errKM = errors.New("srt: key material not read")

// srtKeys are the keys of a connection.
type srtKeys struct {
	salt      [16]byte
	even, odd cipher.Block
}

// readKM reads a key material message with the passphrase. The keys it
// does not name stay as they are in old (nil: none).
func readKM(msg []byte, passphrase string, old *srtKeys) (*srtKeys, error) {
	if len(msg) < 32 || msg[0] != 0x12 || binary.BigEndian.Uint16(msg[1:]) != 0x2029 {
		return nil, errKM
	}
	which, klen := msg[3]&3, int(msg[15])*4
	if which == 0 || msg[8] != 2 || int(msg[14])*4 != 16 || klen != 16 && klen != 24 && klen != 32 {
		return nil, errKM // no key, or not AES in counter mode
	}
	n := 1
	if which == 3 {
		n = 2
	}
	wrapped := msg[32:]
	if len(wrapped) != n*klen+8 {
		return nil, errKM
	}
	kek, err := pbkdf2.Key(sha1.New, passphrase, msg[24:32], 2048, klen)
	if err != nil {
		return nil, errKM
	}
	plain, ok := aesUnwrap(kek, wrapped)
	if !ok {
		return nil, errKM // another passphrase
	}
	k := &srtKeys{}
	if old != nil {
		k.even, k.odd = old.even, old.odd
	}
	copy(k.salt[:], msg[16:32])
	for i := range n {
		b, err := aes.NewCipher(plain[i*klen : (i+1)*klen])
		if err != nil {
			return nil, errKM
		}
		if which == 2 || which == 3 && i == 1 {
			k.odd = b
		} else {
			k.even = b
		}
	}
	return k, nil
}

// aesUnwrap is the AES key unwrap of RFC 3394.
func aesUnwrap(kek, in []byte) ([]byte, bool) {
	if len(in) < 24 || len(in)%8 != 0 {
		return nil, false
	}
	c, err := aes.NewCipher(kek)
	if err != nil {
		return nil, false
	}
	n := len(in)/8 - 1
	var a [8]byte
	copy(a[:], in[:8])
	r := append([]byte(nil), in[8:]...)
	var b [16]byte
	for j := 5; j >= 0; j-- {
		for i := n; i >= 1; i-- {
			t := uint64(n*j + i)
			copy(b[:8], a[:])
			binary.BigEndian.PutUint64(b[:8], binary.BigEndian.Uint64(b[:8])^t)
			copy(b[8:], r[(i-1)*8:i*8])
			c.Decrypt(b[:], b[:])
			copy(a[:], b[:8])
			copy(r[(i-1)*8:i*8], b[8:])
		}
	}
	if subtle.ConstantTimeCompare(a[:], []byte{0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6, 0xA6}) != 1 {
		return nil, false
	}
	return r, true
}

// decrypt opens a data packet's payload in place; which is the packet's key
// flag (1 even, 2 odd). False: there is no such key.
func (k *srtKeys) decrypt(which uint8, seq uint32, payload []byte) bool {
	var b cipher.Block
	switch which {
	case 1:
		b = k.even
	case 2:
		b = k.odd
	}
	if b == nil {
		return false
	}
	var iv [16]byte
	binary.BigEndian.PutUint32(iv[10:], seq)
	for i := range 14 {
		iv[i] ^= k.salt[i]
	}
	cipher.NewCTR(b, iv[:]).XORKeyStream(payload, payload)
	return true
}
