// Package words picks random everyday English words (embedded list:
// lowercase, letters only, 4-9 characters) for generated names such as
// line usernames ("harbor42", "pine8831"); names.go adds adjectives and
// nouns for display names ("Bright Harbor TV").
package words

import (
	"crypto/rand"
	_ "embed"
	"errors"
	"math/big"
	"strings"
)

//go:embed words.txt
var raw string

// List is the embedded word list.
var List = strings.Fields(raw)

// Word is a random word from List.
func Word() string { return List[intn(len(List))] }

// Digits returns n random decimal digits.
func Digits(n int) string {
	b := make([]byte, n)
	for i := range b {
		b[i] = byte('0' + intn(10))
	}
	return string(b)
}

// digitRange: shorter words get more digits, so names stay short (at most
// 11 characters) and still have plenty of combinations.
func digitRange(wordLen int) (lo, hi int) {
	switch {
	case wordLen <= 5:
		return 3, 5
	case wordLen <= 7:
		return 2, 3
	default:
		return 1, 2
	}
}

// Name is a word followed by its digits ("harbor42").
func Name() string {
	w := Word()
	lo, hi := digitRange(len(w))
	return w + Digits(lo+intn(hi-lo+1))
}

// ErrExhausted: every attempt was taken.
var ErrExhausted = errors.New("words: no free name found")

// FreeName returns a Name for which taken reports false, trying up to
// attempts names.
func FreeName(attempts int, taken func(string) (bool, error)) (string, error) {
	for range attempts {
		n := Name()
		used, err := taken(n)
		if err != nil {
			return "", err
		}
		if !used {
			return n, nil
		}
	}
	return "", ErrExhausted
}

func intn(n int) int {
	v, err := rand.Int(rand.Reader, big.NewInt(int64(n)))
	if err != nil {
		panic(err) // crypto/rand does not fail on supported platforms
	}
	return int(v.Int64())
}
