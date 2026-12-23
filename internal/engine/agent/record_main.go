package agent

// The recording as Main sees it (uplink protocol 5): the recorder's state
// in the reports (the disk level and each recorded channel's state, for
// Main's alarms), the start time as Unix seconds in Main's catch-up links
// and the Xtream /streaming/timeshift.php form.

import (
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/record"
	"github.com/IPTVOS/iptvos/internal/engine/uplink"
)

// recordReport is the recording for the report; nil when nothing is
// recorded or delayed here and there is no recording directory.
func (a *Agent) recordReport() *uplink.RecordReport {
	r := a.recr()
	if r == nil {
		return nil
	}
	set := r.set.Load()
	if r.store == nil && len(set.chans) == 0 && len(set.delay) == 0 {
		return nil
	}
	rep := &uplink.RecordReport{}
	if r.store != nil {
		d := r.store.Disk()
		rep.Disk, rep.UsedPct, rep.Free, rep.DiskErr = d.Level, d.UsedPct, d.Free, d.Err
		for _, arch := range r.store.Archives() {
			st := arch.Status()
			if st.Chunks == 0 {
				continue
			}
			for _, sp := range archiveRanges(st, r.minute.Milliseconds(), maxReportedRanges) {
				rep.Archives = append(rep.Archives, uplink.RecordArchive{Channel: arch.ID(), First: sp[0], Last: sp[1],
					Recording: set.chans[arch.ID()] != nil})
			}
		}
	}
	seen := map[string]bool{}
	add := func(c *recChan) {
		if seen[c.id] {
			return
		}
		seen[c.id] = true
		c.mu.Lock()
		rc := uplink.RecordChannel{Channel: c.id, State: c.state, Since: c.since, DelayFallbacks: c.fallbacks.Load()}
		c.mu.Unlock()
		rep.Channels = append(rep.Channels, rc)
	}
	for _, c := range set.chans {
		add(c)
	}
	for _, c := range set.delay {
		add(c)
	}
	return rep
}

// maxReportedRanges is how many ranges of one archive a report names.
const maxReportedRanges = 16

// archiveRanges splits an archive's span at its holes of minHole ms or
// more (a minute: catch-up starts on whole minutes), oldest first; when
// there are more than max ranges the oldest are reported as one.
func archiveRanges(st record.ArchiveStatus, minHole int64, max int) [][2]int64 {
	out := [][2]int64{{st.First, st.Last}}
	for _, h := range st.Holes {
		cur := &out[len(out)-1]
		if h.To-h.From < minHole || h.From <= cur[0] || h.To >= cur[1] {
			continue
		}
		end := cur[1]
		cur[1] = h.From
		out = append(out, [2]int64{h.To, end})
	}
	if len(out) > max {
		out[len(out)-max][0] = out[0][0] // the oldest ranges as one
		out = out[len(out)-max:]
	}
	return out
}

// parseStart reads a catch-up start: Xtream's YYYY-MM-DD:HH-MM in loc, or
// Unix seconds (Main's links: no time zone to agree on).
func parseStart(s string, loc *time.Location) (time.Time, error) {
	if n, err := strconv.ParseInt(s, 10, 64); err == nil && n > 1e9 {
		return time.Unix(n, 0), nil
	}
	return record.ParseXtreamStart(s, loc)
}

// serveTimeshiftPHP: GET /streaming/timeshift.php?username=&password=&stream=&start=&duration=
// answers 302 to the path form (/timeshift/…), keeping a token or session.
func (a *Agent) serveTimeshiftPHP(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	user, pass, stream, start, dur := q.Get("username"), q.Get("password"), q.Get("stream"), q.Get("start"), q.Get("duration")
	if user == "" || pass == "" || stream == "" || start == "" || dur == "" {
		http.Error(w, "missing parameter", http.StatusBadRequest)
		return
	}
	ext := ".ts"
	if f := q.Get("format"); f == "m3u8" || f == "hls" {
		ext = ".m3u8"
	}
	u := "/timeshift/" + url.PathEscape(user) + "/" + url.PathEscape(pass) + "/" + url.PathEscape(dur) + "/" +
		url.PathEscape(start) + "/" + url.PathEscape(stream) + ext
	keep := url.Values{}
	for _, k := range []string{"t", "s"} {
		if v := q.Get(k); v != "" {
			keep.Set(k, v)
		}
	}
	if len(keep) > 0 {
		u += "?" + keep.Encode()
	}
	w.Header().Set("Cache-Control", "no-store")
	http.Redirect(w, r, u, http.StatusFound)
}
