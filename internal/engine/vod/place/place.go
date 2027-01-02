// Package place chooses where a VOD file lives: its home node, by free
// capacity and region, and its mirrors. It is pure (no clock, network or
// randomness): the same nodes in any order give the same answer. Main runs
// it when a file is ready; the nodes only follow the result.
package place

import (
	"errors"
	"sort"
)

// Node is a server that can hold VOD files.
type Node struct {
	ID       string
	Region   string
	Online   bool
	Capacity int64 // bytes of its VOD storage
	Free     int64 // bytes free
}

// Request is a file to place.
type Request struct {
	Size    int64
	Region  string // where it should live (its viewers, or where it was uploaded); "" none
	Mirrors int    // how many mirrors besides the home node
}

// Placement is the home node and the mirrors, in the order they are tried.
type Placement struct {
	Home    string
	Mirrors []string
}

// Headroom is the share of a node's capacity that stays free.
const Headroom = 0.05

// CopiesShare is the share of a node's library disk that the prepared copies
// of 24/7 channels (package prepared) take at most.
const CopiesShare = 0.20

// ErrNoRoom is a file no online node has room for.
var ErrNoRoom = errors.New("place: no online node has room for the file")

func fits(n Node, size int64) bool {
	return n.Online && n.Free-size >= int64(float64(n.Capacity)*Headroom)
}

// sorted: most free space first, then by id.
func sorted(ns []Node) []Node {
	out := append([]Node(nil), ns...)
	sort.Slice(out, func(a, b int) bool {
		if out[a].Free != out[b].Free {
			return out[a].Free > out[b].Free
		}
		return out[a].ID < out[b].ID
	})
	return out
}

// Place chooses the home node (in the request's region when one there has
// room, else anywhere; the most free space wins) and the mirrors (first one
// per other region, then more by free space).
func Place(nodes []Node, req Request) (Placement, error) {
	var fit []Node
	for _, n := range nodes {
		if fits(n, req.Size) {
			fit = append(fit, n)
		}
	}
	if len(fit) == 0 {
		return Placement{}, ErrNoRoom
	}
	fit = sorted(fit)
	home := fit[0]
	for _, n := range fit {
		if req.Region != "" && n.Region == req.Region {
			home = n
			break
		}
	}
	p := Placement{Home: home.ID}
	used := map[string]bool{home.ID: true}
	regions := map[string]bool{home.Region: true}
	for _, n := range fit { // one per region not covered yet
		if len(p.Mirrors) >= req.Mirrors {
			break
		}
		if !used[n.ID] && !regions[n.Region] {
			p.Mirrors = append(p.Mirrors, n.ID)
			used[n.ID], regions[n.Region] = true, true
		}
	}
	for _, n := range fit {
		if len(p.Mirrors) >= req.Mirrors {
			break
		}
		if !used[n.ID] {
			p.Mirrors = append(p.Mirrors, n.ID)
			used[n.ID] = true
		}
	}
	return p, nil
}

// Origins is the order a node in region tries a file's copies: the home
// node, then mirrors in its own region, then the other mirrors (each group
// in placement order). The asking node itself is left out.
func Origins(p Placement, regionOf map[string]string, self, region string) []string {
	var out []string
	if p.Home != self {
		out = append(out, p.Home)
	}
	for _, near := range []bool{true, false} {
		for _, m := range p.Mirrors {
			if m != self && (regionOf[m] == region) == near {
				out = append(out, m)
			}
		}
	}
	return out
}
