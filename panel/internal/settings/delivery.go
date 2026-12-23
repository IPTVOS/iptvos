package settings

import (
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Delivery is how a channel is sent to players: the formats for .ts and
// .m3u8 requests.
type Delivery struct {
	TSOutput string // ts | hls
	HLSMode  string // hls | llhls
}

// DeliveryFor resolves a channel's delivery: its own values, else the defaults.
func (v Values) DeliveryFor(d store.StreamDelivery) Delivery {
	out := Delivery{TSOutput: v.StreamTSOutput, HLSMode: v.StreamHLSMode}
	if d.TSOutput == "ts" || d.TSOutput == "hls" {
		out.TSOutput = d.TSOutput
	}
	if d.HLSMode == "hls" || d.HLSMode == "llhls" {
		out.HLSMode = d.HLSMode
	}
	if out.TSOutput == "" {
		out.TSOutput = "ts"
	}
	if out.HLSMode == "" {
		out.HLSMode = "hls"
	}
	return out
}

// Format is what a player gets for a request with this extension ("ts",
// "m3u8", or "" for none): "ts", "hls" or "llhls".
func (d Delivery) Format(ext string) string {
	if ext == "m3u8" {
		return d.HLSMode
	}
	if d.TSOutput == "hls" {
		return d.HLSMode
	}
	return "ts"
}
