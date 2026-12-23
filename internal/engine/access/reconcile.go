package access

import (
	"math/rand/v2"
	"sort"
	"time"
)

// Closing is a session Main asks an LB to end softly.
type Closing struct {
	Session string
	LB      uint32
	At      time.Time
}

// OpenSession is a session as LBs report it to Main.
type OpenSession struct {
	Session string
	LB      uint32
	Line    uint64
	Started time.Time
}

// Reconcile picks, per line, the newest sessions over the line's limit
// (Main side, after an outage). A line missing from maxConn has limit 0
// (deleted or disabled while Main was away): all its sessions close. Each closes softly at a random moment 30 to
// 90 s from now, so a burst of closes does not hit at once.
func Reconcile(sessions []OpenSession, maxConn map[uint64]int, now time.Time) []Closing {
	byLine := map[uint64][]OpenSession{}
	for _, s := range sessions {
		byLine[s.Line] = append(byLine[s.Line], s)
	}
	var out []Closing
	for line, ss := range byLine {
		over := len(ss) - maxConn[line]
		if over <= 0 {
			continue
		}
		sort.Slice(ss, func(i, j int) bool { return ss[i].Started.After(ss[j].Started) })
		for _, s := range ss[:over] {
			out = append(out, Closing{Session: s.Session, LB: s.LB, At: now.Add(30*time.Second + rand.N(60*time.Second))})
		}
	}
	return out
}
