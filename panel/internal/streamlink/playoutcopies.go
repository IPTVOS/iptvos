package streamlink

import (
	"cmp"
	"context"
	"crypto/sha256"
	"encoding/json"
	"slices"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The prepared copies of 24/7 channels (store/playoutmix.go): a title whose
// codecs differ from its channel's format plays as a copy its server makes
// once, in the background. The panel tells every server the copies it
// should keep (the whole list: what is not on it is deleted there), and the
// servers tell how far they are.

// copiesResync is how often the table of wanted copies is written though the
// lists did not change (a row may have gone with its file).
const copiesResync = 5 * time.Minute

// playoutWants notes the copies the channels need now (in the order they are
// needed): the table follows when they changed, and the servers are sent their
// lists by the next tick.
func (e *Engine) playoutWants(ctx context.Context, wants []store.PlayoutCopyWant, now time.Time) {
	byID := func(a, b store.PlayoutCopyWant) int {
		return cmp.Or(cmp.Compare(a.Row, b.Row), cmp.Compare(a.Key, b.Key))
	}
	// the ready ones behind the others and in a fixed order: the lists do not
	// change just because another title is on air
	wants = slices.Clone(wants)
	slices.SortStableFunc(wants, func(a, b store.PlayoutCopyWant) int {
		switch {
		case a.Ready && b.Ready:
			return byID(a, b)
		case a.Ready:
			return 1
		case b.Ready:
			return -1
		}
		return 0
	})
	per := map[uint32][]uplink.VODCopy{}
	ids := make([]copySeen, len(wants))
	for i, w := range wants {
		ids[i] = copySeen{w.Row, w.Key}
		per[uint32(w.Server)] = append(per[uint32(w.Server)], uplink.VODCopy{File: w.FileID, Key: w.Key, Video: w.Video, Audio: w.Audio, Tracks: w.Tracks, Have: w.Ready})
	}
	slices.SortFunc(ids, func(a, b copySeen) int { return cmp.Or(cmp.Compare(a.Row, b.Row), cmp.Compare(a.Key, b.Key)) })
	b, _ := json.Marshal(ids)
	h := sha256.Sum256(b)
	v := &e.vod
	v.mu.Lock()
	v.init()
	same := v.copiesKnown && v.copiesHash == h && now.Sub(v.copiesAt) < copiesResync
	v.mu.Unlock()
	if !same {
		if err := store.SyncPlayoutCopies(ctx, e.d.pool, wants); err != nil {
			if ctx.Err() == nil {
				e.log.Warn("prepared copies of 24/7 channels not noted", "err", err)
			}
			return // the servers keep the list they have
		}
	}
	v.mu.Lock()
	v.copies, v.copiesKnown, v.copiesHash = per, true, h
	if !same {
		v.copiesAt = now
		// a copy that is not needed has no row any more: what its server said
		// about it is noted anew when it is needed again
		v.copiesWant = make(map[copySeen]bool, len(ids))
		for _, id := range ids {
			v.copiesWant[id] = true
		}
		for id := range v.copiesSeen {
			if !v.copiesWant[id] {
				delete(v.copiesSeen, id)
			}
		}
	}
	v.mu.Unlock()
}

// copiesTick sends the servers that make copies their lists (when one
// changed, or again after vodResend) and notes what they say about them.
// known: each server's files by their id; home: each file's server.
func (e *Engine) copiesTick(ctx context.Context, srv map[uint32]vodSrv, known map[uint32]map[string]int64, home map[int64]uint32, now time.Time) {
	v := &e.vod
	v.mu.Lock()
	v.init()
	ready, per := v.copiesKnown, v.copies
	v.mu.Unlock()
	if !ready {
		return // the lists are not made yet: nothing is sent, nothing deleted
	}
	for id, s := range srv {
		if !s.connected || s.st == nil || s.st.Copies == nil {
			continue // an older agent: its titles with other codecs are left out
		}
		want := per[id]
		if want == nil {
			want = []uplink.VODCopy{}
		}
		b, _ := json.Marshal(want)
		h := sha256.Sum256(b)
		v.mu.Lock()
		last, ok := v.copiesSent[id]
		send := !ok || last.hash != h || now.Sub(last.at) >= vodResend
		if send {
			v.copiesSent[id] = watchSent{h, now}
		}
		v.mu.Unlock()
		if send && !e.hub.Send(id, uplink.Message{Type: uplink.MsgVODCopies, VODCopies: &uplink.VODCopies{Copies: want}}) {
			v.mu.Lock()
			delete(v.copiesSent, id)
			v.mu.Unlock()
		}
		if use := [2]int64{s.st.Copies.Used, s.st.Copies.Limit}; use[1] > 0 {
			v.mu.Lock()
			same := v.copiesUse[id] == use
			v.mu.Unlock()
			if !same {
				if _, err := e.d.pool.Exec(ctx, `UPDATE engine_servers SET copies_used = $2, copies_room = $3 WHERE id = $1
					AND (copies_used, copies_room) IS DISTINCT FROM ($2, $3)`, id, max(use[0], 0), use[1]); err == nil {
					v.mu.Lock()
					v.copiesUse[id] = use
					v.mu.Unlock()
				}
			}
		}
		for _, st := range s.st.Copies.States {
			row, ok := known[id][st.File]
			if !ok || home[row] != id {
				continue
			}
			k := copySeen{row, st.Key}
			v.mu.Lock()
			same, wanted := v.copiesSeen[k] == st, v.copiesWant[k]
			v.mu.Unlock()
			if same || !wanted {
				continue
			}
			state := st.State
			switch state {
			case "ready", "failed", "building", "no_room":
			default:
				state = "queued"
			}
			if noted, err := store.SetPlayoutCopy(ctx, e.d.pool, row, st.Key, state, min(max(st.Percent, 0), 100), st.Size, st.DurationMS, st.Error); err != nil {
				if ctx.Err() == nil {
					e.log.Warn("prepared copy not noted", "lb", id, "file", st.File, "err", err)
				}
				continue
			} else if !noted { // no row yet: it is said again
				continue
			}
			v.mu.Lock()
			v.copiesSeen[k] = st
			v.mu.Unlock()
		}
	}
}

type copySeen struct {
	Row int64
	Key string
}

// watchDirs notes in which directory of their Watch Folder the servers'
// files lie (24/7 channels can play one directory of a folder), when what a
// server says about it changed.
func (e *Engine) watchDirs(ctx context.Context, srv map[uint32]vodSrv, known map[uint32]map[string]int64, home map[int64]uint32) {
	for id, s := range srv {
		var rows []int64
		var dirs []string
		for _, r := range s.ready {
			if row, ok := known[id][r.ID]; ok && r.Folder > 0 && home[row] == id {
				rows, dirs = append(rows, row), append(dirs, r.FolderDir)
			}
		}
		if len(rows) == 0 {
			continue
		}
		b, _ := json.Marshal(struct {
			R []int64
			D []string
		}{rows, dirs})
		h := sha256.Sum256(b)
		v := &e.vod
		v.mu.Lock()
		v.init()
		same := v.dirsHash[id] == h
		v.mu.Unlock()
		if same {
			continue
		}
		if _, err := e.d.pool.Exec(ctx, `UPDATE engine_vod_files f SET watch_dir = t.dir FROM unnest($1::bigint[], $2::text[]) AS t(id, dir)
			WHERE f.id = t.id AND f.watch_folder IS NOT NULL AND f.watch_dir <> t.dir`, rows, dirs); err != nil {
			if ctx.Err() == nil {
				e.log.Warn("directories of Watch Folder files not noted", "lb", id, "err", err)
			}
			continue
		}
		v.mu.Lock()
		v.dirsHash[id] = h
		v.mu.Unlock()
	}
}
