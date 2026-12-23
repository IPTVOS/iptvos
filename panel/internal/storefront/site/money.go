package site

import (
	"strconv"
	"strings"
)

// Prices as the pages show them. The amount is written the way the page's
// language does (9.99 in English, 9,99 elsewhere), the currency as its sign.

var currencySigns = map[string]string{"EUR": "€", "USD": "$", "GBP": "£", "CAD": "CA$", "AUD": "A$", "CHF": "CHF", "TRY": "₺"}

// price is an amount split into what the themes set in different sizes.
type price struct {
	Whole  string // "9"
	Frac   string // "99" ("" for a round amount)
	Sep    string // "." or ","
	Sign   string // "€"
	Before bool   // the sign stands before the amount
	Text   string // "€9.99" / "9,99 €"
	Plain  string // "9.99": for machines
}

func money(cents int, currency, lang string) price {
	if cents < 0 {
		cents = 0
	}
	sign := currencySigns[currency]
	if sign == "" {
		sign = currency
	}
	p := price{Whole: strconv.Itoa(cents / 100), Sign: sign, Sep: ",", Before: lang == "en" || currency == "TRY" && lang == "tr"}
	if lang == "en" {
		p.Sep = "."
	}
	p.Plain = p.Whole + "." + two(cents%100)
	if cents%100 != 0 {
		p.Frac = two(cents % 100)
	}
	amount := p.Whole
	if p.Frac != "" {
		amount += p.Sep + p.Frac
	}
	if p.Before {
		if len([]rune(sign)) > 1 && !strings.HasSuffix(sign, "$") {
			sign += " " // "CHF 9"
		}
		p.Text = sign + amount
	} else {
		p.Text = amount + " " + sign
	}
	return p
}

func two(n int) string {
	if n < 10 {
		return "0" + strconv.Itoa(n)
	}
	return strconv.Itoa(n)
}

// months is the number of months a term of days stands for (0 = not a
// whole number of months: the page then says the days).
func months(days int) int {
	switch {
	case days >= 28 && days <= 31:
		return 1
	case days >= 360 && days <= 366:
		return 12
	case days >= 720 && days <= 732:
		return 24
	case days > 31 && days%30 == 0 && days/30 <= 36:
		return days / 30
	}
	return 0
}
