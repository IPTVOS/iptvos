package access

import "time"

// The state an agent upgrade hands to the new process, so viewers keep
// their sessions and a used token or a revocation still counts.

// VerifierState is a Verifier's memory: used nonces and revocations.
type VerifierState struct {
	Used    map[uint64]time.Time `json:"used,omitempty"`
	Revoked map[uint64]time.Time `json:"revoked,omitempty"`
}

// Export returns the verifier's memory.
func (v *Verifier) Export() VerifierState {
	v.mu.Lock()
	defer v.mu.Unlock()
	s := VerifierState{Used: make(map[uint64]time.Time, len(v.used)), Revoked: make(map[uint64]time.Time, len(v.revoked))}
	for k, t := range v.used {
		s.Used[k] = t
	}
	for k, t := range v.revoked {
		s.Revoked[k] = t
	}
	return s
}

// Import adds s to the verifier's memory.
func (v *Verifier) Import(s VerifierState) {
	v.mu.Lock()
	defer v.mu.Unlock()
	for k, t := range s.Used {
		v.used[k] = t
		if _, ok := v.arrived[k]; !ok && len(v.arrived) < maxArrivals { // perhaps in no report yet
			v.arrived[k] = arrival{at: v.now()}
		}
	}
	for k, t := range s.Revoked {
		if at, ok := v.revoked[k]; !ok || t.After(at) {
			v.revoked[k] = t
		}
	}
}

// Restore puts exported sessions (Snapshot) back; ids already present are
// kept as they are.
func (s *Sessions) Restore(list []Session) {
	s.mu.Lock()
	defer s.mu.Unlock()
	for _, ss := range list {
		if _, ok := s.byID[ss.ID]; ok || ss.ID == "" {
			continue
		}
		cp := ss
		cp.IP = cp.IP.Unmap()
		if cp.Issued.IsZero() { // from an agent before 2.0.4: its token may be this old (Touch moves Started)
			cp.Issued = cp.Started.Add(-TokenTTL - ClockSkew)
		}
		s.byID[cp.ID] = &cp
	}
}
