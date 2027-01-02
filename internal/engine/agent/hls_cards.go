package agent

import "github.com/IPTVOS/iptvos/internal/engine/card"

// cardHLS is a show's part for HLS viewers.
type cardHLS struct{}

func (j *cardJob) hlsTee(*card.Merger) {}
func (j *cardJob) hlsEnd()             {}
