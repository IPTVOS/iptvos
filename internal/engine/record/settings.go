package record

import (
	"errors"
	"fmt"
	"time"
)

// Settings are a channel's recording settings (in the channel's config).
type Settings struct {
	Record        bool   `json:"record,omitempty"`         // record the channel (catch-up)
	TimeshiftDays int    `json:"timeshift_days,omitempty"` // how long the recording is kept (1–365)
	MinuteDelay   int    `json:"minute_delay,omitempty"`   // live plays this many minutes behind, from the recording
	DelayFallback string `json:"delay_fallback,omitempty"` // "live" (default) or "stop": what viewers get when the recording cannot serve the delay
	RecordNode    string `json:"record_node,omitempty"`    // the node that records ("": every agent that has the channel; LB mode: the LB id)
	// RecordMinutes: the recording is kept this long instead of
	// TimeshiftDays (a planned recording on a channel without catch-up).
	// Yields: the recording pauses when Main asks for the channel's provider
	// connection.
	RecordMinutes int  `json:"record_minutes,omitempty"`
	Yields        bool `json:"record_yields,omitempty"`
}

// Fallbacks of a delayed channel.
const (
	FallbackLive = "live"
	FallbackStop = "stop"
)

// Validate checks the settings.
func (s Settings) Validate() error {
	switch {
	case s.TimeshiftDays < 0 || s.TimeshiftDays > 365:
		return fmt.Errorf("timeshift_days %d: 1 to 365", s.TimeshiftDays)
	case s.Record && s.TimeshiftDays == 0:
		return errors.New("record needs timeshift_days")
	case !s.Record && s.TimeshiftDays > 0:
		return errors.New("timeshift_days needs record")
	case s.MinuteDelay < 0:
		return errors.New("minute_delay is negative")
	case s.MinuteDelay > 0 && !s.Record:
		return errors.New("minute_delay needs recording (record and timeshift_days)")
	case s.MinuteDelay > 0 && s.MinuteDelay >= s.TimeshiftDays*24*60:
		return errors.New("minute_delay must be shorter than the timeshift")
	case s.DelayFallback != "" && s.DelayFallback != FallbackLive && s.DelayFallback != FallbackStop:
		return fmt.Errorf("delay_fallback %q: live or stop", s.DelayFallback)
	case s.RecordNode != "" && !s.Record:
		return errors.New("record_node needs record")
	case s.RecordMinutes < 0:
		return errors.New("record_minutes is negative")
	case (s.RecordMinutes > 0 || s.Yields) && !s.Record:
		return errors.New("record_minutes and record_yields need record")
	}
	return nil
}

// Fallback is the effective fallback.
func (s Settings) Fallback() string {
	if s.DelayFallback == "" {
		return FallbackLive
	}
	return s.DelayFallback
}

// XtreamTimeLayout is the start time of an Xtream timeshift URL.
const XtreamTimeLayout = "2006-01-02:15-04"

// ParseXtreamStart parses the start of an Xtream timeshift URL
// (YYYY-MM-DD:HH-MM) in loc.
func ParseXtreamStart(s string, loc *time.Location) (time.Time, error) {
	return time.ParseInLocation(XtreamTimeLayout, s, loc)
}
