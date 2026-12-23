// Package credit is the unit of the panel's credits: a fixed-point number
// with one decimal place (the owner's decision of 19 Dec 2026: "at least 0.1
// credit"). An Amount counts tenths of a credit in an int64, so 25 is 2.5
// credits; the database stores the same tenths in BIGINT columns (migration
// 0216). Integers keep the double-entry ledger exact (every transaction still
// adds up to zero, no rounding in a sum) and keep SQL arithmetic and
// comparisons as they were. The API speaks credits: JSON numbers such as 2.5
// or 3, never the tenths.
package credit

import (
	"bytes"
	"errors"
	"fmt"
	"math"
	"strconv"
	"strings"
)

// Amount is a number of credits in tenths: 25 = 2.5 credits.
type Amount int64

// Units per credit, and the smallest price (0.1 credit).
const (
	One Amount = 10
	Min Amount = 1
	// Max is the largest amount the API takes (one billion credits); it keeps
	// every sum of a few amounts far inside int64.
	Max Amount = 1_000_000_000 * One
)

// ErrFormat is a number with more than one decimal place, or no number.
var ErrFormat = errors.New("credit: not a number of credits with at most one decimal place")

// Whole is n whole credits.
func Whole(n int64) Amount { return Amount(n) * One }

// Tenths is the amount as stored: tenths of a credit.
func (a Amount) Tenths() int64 { return int64(a) }

// Float is the amount in credits (for display and money estimates only;
// never for bookings).
func (a Amount) Float() float64 { return float64(a) / float64(One) }

// String is the amount in credits: "2.5", "3", "-0.5" (no trailing ".0").
func (a Amount) String() string {
	neg := a < 0
	u := uint64(a)
	if neg {
		u = uint64(-(a + 1)) + 1 // also for math.MinInt64
	}
	s := strconv.FormatUint(u/uint64(One), 10)
	if f := u % uint64(One); f != 0 {
		s += "." + strconv.FormatUint(f, 10)
	}
	if neg {
		s = "-" + s
	}
	return s
}

// Parse reads credits as people and CSV files write them: "2.5", "2,5",
// "3", "-1.5", " 4 ". More than one decimal place is refused, not rounded.
func Parse(s string) (Amount, error) {
	s = strings.TrimSpace(s)
	if s == "" {
		return 0, ErrFormat
	}
	neg := false
	switch s[0] {
	case '-':
		neg, s = true, s[1:]
	case '+':
		s = s[1:]
	}
	whole, frac, dot := strings.Cut(strings.Replace(s, ",", ".", 1), ".")
	if whole == "" && frac == "" || strings.ContainsAny(whole, "+-") || len(frac) > 1 && strings.TrimRight(frac[1:], "0") != "" {
		return 0, ErrFormat
	}
	if dot && frac == "" {
		return 0, ErrFormat
	}
	if whole == "" {
		whole = "0"
	}
	w, err := strconv.ParseUint(whole, 10, 63)
	if err != nil || w > uint64(Max/One) {
		return 0, ErrFormat
	}
	a := Amount(w) * One
	if frac != "" {
		d := frac[0]
		if d < '0' || d > '9' {
			return 0, ErrFormat
		}
		a += Amount(d - '0')
	}
	if neg {
		a = -a
	}
	return a, nil
}

// MarshalJSON writes the amount as a JSON number in credits (2.5).
func (a Amount) MarshalJSON() ([]byte, error) { return []byte(a.String()), nil }

// UnmarshalJSON takes a JSON number in credits with at most one decimal
// place (2.5, 3, 3.0); an exponent, a string or more decimals are refused.
func (a *Amount) UnmarshalJSON(b []byte) error {
	b = bytes.TrimSpace(b)
	if bytes.Equal(b, []byte("null")) {
		return nil // as encoding/json does for numbers: the value stays
	}
	if len(b) == 0 || bytes.ContainsAny(b, `"eE,`) {
		return fmt.Errorf("%w: %s", ErrFormat, b)
	}
	v, err := Parse(string(b))
	if err != nil {
		return fmt.Errorf("%w: %s", ErrFormat, b)
	}
	*a = v
	return nil
}

// FromFloat is the nearest amount to f credits (half away from zero); for
// figures computed in money (an estimate), never for prices people typed.
func FromFloat(f float64) Amount {
	if math.IsNaN(f) || math.IsInf(f, 0) {
		return 0
	}
	return Amount(math.Round(f * float64(One)))
}
