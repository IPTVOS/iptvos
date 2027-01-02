package ts

// Grid is where an aligner stands in its stream's packets: what another one
// needs to go on with the very next byte.
type Grid struct {
	Stride int `json:"stride,omitempty"` // the distance between two packets; 0: not found
	Skip   int `json:"skip,omitempty"`   // bytes of the last packet's trailer that come first
}

// Grid is where the aligner stands.
func (a *Aligner) Grid() Grid { return Grid{Stride: a.stride, Skip: a.skip} }

// Resume makes a new aligner go on at g. A stride that no source sends is
// ignored: the grid is found again.
func (a *Aligner) Resume(g Grid) {
	for _, s := range strides {
		if g.Stride == s && g.Skip >= 0 && g.Skip < MaxStride {
			a.stride, a.skip = g.Stride, g.Skip
		}
	}
}
