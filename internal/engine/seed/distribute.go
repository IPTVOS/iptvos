package seed

// Distribution tells how new viewers are spread over a channel's servers.
type Distribution string

// Distributions.
const (
	// Weighted is a smooth weighted round-robin by free capacity
	// (capacity − current viewers): a server with twice the room gets twice
	// the new viewers, interleaved. The default.
	Weighted Distribution = "weighted"
	// StrictRR takes the servers in turn, one viewer each.
	StrictRR Distribution = "strict_rr"
)

// Target is one of the channel's assigned servers as the viewer
// distribution sees it.
type Target struct {
	ID       string
	Healthy  bool // online and healthy
	Capacity int  // viewers the server may hold
	Viewers  int  // viewers it holds now
}

func (t Target) free() int { return t.Capacity - t.Viewers }

// Cursor is one channel's distribution state between picks; the caller
// keeps it (one per channel) and passes it to every Pick. The zero value
// is the start. It is not safe for concurrent use.
type Cursor struct {
	Last    string         // strict_rr: the server picked last
	Current map[string]int // weighted: the round-robin counters
}

// Pick chooses the server for a new viewer among targets (the channel's
// assigned servers, in the channel's order). Only healthy servers with
// free capacity are candidates; a repeated id counts once. It returns
// false when there is none. Pick is deterministic: the same targets and
// cursor give the same server and the same next cursor. "" and an unknown
// distribution are Weighted. The caller counts the new viewer into the
// target's Viewers before the next Pick.
func Pick(d Distribution, targets []Target, cur *Cursor) (string, bool) {
	var uniq, cands []Target
	seen := map[string]bool{}
	for _, t := range targets {
		if seen[t.ID] {
			continue
		}
		seen[t.ID] = true
		uniq = append(uniq, t)
		if t.Healthy && t.free() > 0 {
			cands = append(cands, t)
		}
	}
	if len(cands) == 0 {
		return "", false
	}
	if d == StrictRR {
		return pickStrict(uniq, cands, cur), true
	}
	return pickWeighted(cands, cur), true
}

// pickStrict takes the first candidate after the last pick in the
// channel's order, wrapping around; without a last pick (or when it is no
// longer assigned) the first candidate.
func pickStrict(targets, cands []Target, cur *Cursor) string {
	ok := map[string]bool{}
	for _, c := range cands {
		ok[c.ID] = true
	}
	start := 0
	for i, t := range targets {
		if t.ID == cur.Last {
			start = i + 1
			break
		}
	}
	for i := range targets {
		if t := targets[(start+i)%len(targets)]; ok[t.ID] {
			cur.Last = t.ID
			return t.ID
		}
	}
	panic("seed: no candidate") // unreachable: cands is not empty
}

// pickWeighted is the smooth weighted round-robin: every candidate's
// counter grows by its free capacity, the highest counter wins (ties: the
// earlier one in the order) and drops by the sum of all free capacities.
func pickWeighted(cands []Target, cur *Cursor) string {
	next := make(map[string]int, len(cands))
	total, best := 0, ""
	for _, c := range cands {
		w := c.free()
		total += w
		next[c.ID] = cur.Current[c.ID] + w
		if best == "" || next[c.ID] > next[best] {
			best = c.ID
		}
	}
	next[best] -= total
	cur.Current = next // servers that are no longer candidates drop out
	cur.Last = best
	return best
}
