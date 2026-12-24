package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/hex"
	"errors"
	"math/big"
	"regexp"
	"strings"
)

// A wallet is accepted only in a form that is known to be public. Everything
// else is refused, so a kind of secret nobody thought of is refused too. The
// rejected text never goes into an error, a log or a request.

var (
	errSecret  = errors.New("this is a private key or a recovery phrase: it was not stored. Use the public key or the receiving address")
	errKey     = errors.New("this is not a complete public key or address for this coin")
	errUnknown = errors.New("this coin and network are not offered")
)

// asset is a coin on a network, with Bitcart's name for it.
type asset struct {
	Currency string // Bitcart currency: the daemon
	Contract string // token symbol, "" for the network's own coin
	Kind     string // xpub | evm | tron
}

var assets = map[string]asset{
	"BTC/bitcoin": {"btc", "", "xpub"}, "LTC/litecoin": {"ltc", "", "xpub"},
	"ETH/ethereum": {"eth", "", "evm"}, "BNB/bnb": {"bnb", "", "evm"}, "POL/polygon": {"matic", "", "evm"}, "TRX/tron": {"trx", "", "tron"},
	"USDT/tron": {"trx", "USDT", "tron"}, "USDT/ethereum": {"eth", "USDT", "evm"}, "USDT/bnb": {"bnb", "USDT", "evm"}, "USDT/polygon": {"matic", "USDT", "evm"},
	"USDC/ethereum": {"eth", "USDC", "evm"}, "USDC/bnb": {"bnb", "USDC", "evm"}, "USDC/polygon": {"matic", "USDC", "evm"},
}

// The version bytes of extended PUBLIC keys (SLIP-132).
var publicVersions = map[string]bool{
	"0488b21e": true, "049d7cb2": true, "04b24746": true, // xpub ypub zpub
	"019da462": true, "01b26ef6": true, // Ltub Mtub
	"043587cf": true, "044a5262": true, "045f1cf6": true, // tpub upub vpub
}

var (
	evmRe    = regexp.MustCompile(`^0x[0-9a-fA-F]{40}$`)
	hexKeyRe = regexp.MustCompile(`^(0x)?[0-9a-fA-F]{64}$`)
)

// checkWalletKey returns the cleaned key, or why it is refused.
func checkWalletKey(kind, raw string) (string, error) {
	v := strings.TrimSpace(raw)
	if len(v) > 512 || looksSecret(v) {
		return "", errSecret
	}
	switch kind {
	case "evm":
		if evmRe.MatchString(v) {
			return v, nil
		}
	case "tron":
		if b, ok := base58Check(v); ok && len(b) == 21 && b[0] == 0x41 {
			return v, nil
		}
	case "xpub":
		// 4 version, 9 depth/parent/child, 32 chain code, 33 key. A public
		// key starts with 02 or 03; a private one is 00 and 32 bytes.
		if b, ok := base58Check(v); ok && len(b) == 78 {
			if publicVersions[hex.EncodeToString(b[:4])] && (b[45] == 2 || b[45] == 3) {
				return v, nil
			}
			return "", errSecret
		}
	}
	return "", errKey
}

func looksSecret(v string) bool {
	if len(strings.Fields(v)) > 1 || hexKeyRe.MatchString(v) {
		return true
	}
	b, ok := base58Check(v)
	return ok && (len(b) == 33 || len(b) == 34) && (b[0] == 0x80 || b[0] == 0xb0 || b[0] == 0xef) // WIF
}

const b58 = "123456789ABCDEFGHJKLMNPQRSTUVWXYZabcdefghijkmnopqrstuvwxyz"

// base58Check decodes v and checks its checksum.
func base58Check(v string) ([]byte, bool) {
	if v == "" || len(v) > 200 {
		return nil, false
	}
	n, base := new(big.Int), big.NewInt(58)
	for _, c := range []byte(v) {
		i := strings.IndexByte(b58, c)
		if i < 0 {
			return nil, false
		}
		n.Add(n.Mul(n, base), big.NewInt(int64(i)))
	}
	b := n.Bytes()
	for i := 0; i < len(v) && v[i] == '1'; i++ {
		b = append([]byte{0}, b...)
	}
	if len(b) < 5 {
		return nil, false
	}
	body, sum := b[:len(b)-4], b[len(b)-4:]
	h := sha256.Sum256(body)
	h = sha256.Sum256(h[:])
	return body, bytes.Equal(h[:4], sum)
}

// The checksum and public key marker are checked separately by checkWalletKey.
func matchesNetwork(coin, key string, live bool) bool {
	prefix := "[tuv]pub"
	if live {
		prefix = "[xyz]pub"
		if coin == "LTC" {
			prefix = "([xyz]pub|[LM]tub)"
		}
	}
	return regexp.MustCompile("^" + prefix + "[1-9A-HJ-NP-Za-km-z]{107}$").MatchString(key)
}
