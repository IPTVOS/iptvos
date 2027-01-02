package access

import "time"

// Which viewers Main sent here came: every token of this LB that is shown to
// it, also one that is then refused (the viewer's address changed on the
// way, the line was revoked meanwhile). Main compares them with the tokens
// it issued and sees which viewers never got this far.

const (
	// arrivalKeep: a token that came is in the reports this long (several of
	// them, so a lost one loses nothing).
	arrivalKeep = 20 * time.Second
	maxArrivals = 20000
)

type arrival struct {
	at    time.Time
	after time.Duration // since the token was issued; 0: not known
}

// Arrival is a token that was shown to this LB.
type Arrival struct {
	Nonce uint64
	After time.Duration // since it was issued, by this LB's clock (0: not known)
}

// noteArrival remembers that a token came (its first time counts).
func (v *Verifier) noteArrival(c Claims, now time.Time) {
	v.mu.Lock()
	defer v.mu.Unlock()
	if _, ok := v.arrived[c.Nonce]; ok || len(v.arrived) >= maxArrivals {
		return
	}
	v.arrived[c.Nonce] = arrival{now, now.Sub(c.issued())}
}

// Arrivals lists the tokens that came lately and forgets the older ones.
func (v *Verifier) Arrivals() []Arrival {
	v.mu.Lock()
	defer v.mu.Unlock()
	now := v.now()
	out := make([]Arrival, 0, len(v.arrived))
	for n, a := range v.arrived {
		if now.Sub(a.at) > arrivalKeep {
			delete(v.arrived, n)
			continue
		}
		out = append(out, Arrival{n, a.after})
	}
	return out
}
