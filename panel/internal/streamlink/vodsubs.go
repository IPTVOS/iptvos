package streamlink

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/uplink"
	"github.com/IPTVOS/iptvos/panel/internal/subtitles"
)

// Subtitles added to a title after its import (package subtitles) reach its
// files on the stream servers: the list of files names each file's set
// (uplink.VODFile.SubsRev), and the file's home server reads a set it does
// not have from the link port (SubsURL). They belong to the title, so a file
// that replaces another gets them too. Needs an agent of subsProtocol.

const (
	subsProtocol = 28 // uplink.VODFile.SubsRev
	vodSubsLoad  = time.Minute
)

// titleKey is a movie (episode 0) or an episode.
type titleKey struct{ item, episode int64 }

func keyOf(f VODFile) (titleKey, bool) {
	switch {
	case f.ItemID == nil:
		return titleKey{}, false
	case f.EpisodeID != nil:
		return titleKey{*f.ItemID, *f.EpisodeID}, true
	}
	return titleKey{*f.ItemID, 0}, f.Kind == "movie"
}

// subsRev names a set of subtitles: the same subtitles, the same name.
func subsRev(subs []uplink.VODSub) string {
	if len(subs) == 0 {
		return ""
	}
	h := sha256.New()
	for _, s := range subs {
		fmt.Fprintf(h, "%s %s %t\n", s.Key, s.Language, s.Forced)
	}
	return hex.EncodeToString(h.Sum(nil)[:8])
}

// vodSubs loads the added subtitles of one title (with their text), or of
// all of them (without).
func (d db) vodSubs(ctx context.Context, only *titleKey) (map[titleKey][]uplink.VODSub, error) {
	text, where := "''::bytea", ""
	args := []any{}
	if only != nil {
		text, where, args = "vtt", " WHERE item_id = $1 AND COALESCE(episode_id, 0) = $2", []any{only.item, only.episode}
	}
	rows, err := d.pool.Query(ctx, `SELECT item_id, COALESCE(episode_id, 0), key, lang, forced, `+text+` FROM title_subtitles`+where+` ORDER BY lang, id`, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[titleKey][]uplink.VODSub{}
	for rows.Next() {
		var k titleKey
		var s uplink.VODSub
		var lang string
		var vtt []byte
		if err := rows.Scan(&k.item, &k.episode, &s.Key, &lang, &s.Forced, &vtt); err != nil {
			return nil, err
		}
		s.Language, s.VTT = subtitles.Track(lang), string(vtt)
		out[k] = append(out[k], s)
	}
	return out, rows.Err()
}

// SubsChanged: a title's added subtitles changed; the servers hear of it with
// the next list of files.
func (e *Engine) SubsChanged() {
	e.vod.mu.Lock()
	e.vod.subsAt = time.Time{}
	e.vod.mu.Unlock()
}

// vodSubRevs are the sets of added subtitles by title, read again after a
// change and now and then (a deleted title takes its subtitles along).
func (e *Engine) vodSubRevs(ctx context.Context, now time.Time) map[titleKey]string {
	v := &e.vod
	v.mu.Lock()
	revs, fresh := v.subRevs, now.Sub(v.subsAt) < vodSubsLoad
	if !fresh {
		v.subsAt = now // a change from here on is read at the next tick
	}
	v.mu.Unlock()
	if fresh {
		return revs
	}
	all, err := e.d.vodSubs(ctx, nil)
	if err != nil {
		e.SubsChanged()
		return revs
	}
	revs = make(map[titleKey]string, len(all))
	for k, subs := range all {
		revs[k] = subsRev(subs)
	}
	v.mu.Lock()
	v.subRevs = revs
	v.mu.Unlock()
	return revs
}

func (e *Engine) vodSubsURL(id int64) string {
	return e.mainURL + "/lb/v1/vod-subs/" + strconv.FormatInt(id, 10)
}

// serveVODSubs: GET /lb/v1/vod-subs/{id} on the link port: the subtitles
// added to file id's title, for the file's home server (its link certificate).
func (e *Engine) serveVODSubs(w http.ResponseWriter, r *http.Request) {
	id, err := strconv.ParseInt(r.PathValue("id"), 10, 64)
	if err != nil || r.TLS == nil || len(r.TLS.VerifiedChains) == 0 || len(r.TLS.PeerCertificates) == 0 {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	lb, ok := uplink.LBFromCert(r.TLS.PeerCertificates[0])
	if !ok || !(registry{e}).Allowed(lb, r.TLS.PeerCertificates[0]) {
		http.Error(w, "forbidden", http.StatusForbidden)
		return
	}
	f, err := e.d.vodFile(r.Context(), id)
	if err != nil || f.Home == nil || *f.Home != lb {
		http.NotFound(w, r)
		return
	}
	set := uplink.VODSubs{Subtitles: []uplink.VODSub{}}
	if k, ok := keyOf(f); ok {
		all, err := e.d.vodSubs(r.Context(), &k)
		if err != nil {
			http.Error(w, "read error", http.StatusInternalServerError)
			return
		}
		if len(all[k]) > 0 {
			set.Subtitles = all[k]
		}
	}
	if set.Rev = subsRev(set.Subtitles); set.Rev == "" {
		http.NotFound(w, r) // none any more: the next list of files says so
		return
	}
	w.Header().Set("Content-Type", "application/json")
	w.Header().Set("Cache-Control", "no-store")
	_ = json.NewEncoder(w).Encode(set)
}

// SubtitlesNeedUpdate names the home server of the title's file when its
// agent is too old to take added subtitles ("": it can, or the title has no
// file on a connected server).
func (e *Engine) SubtitlesNeedUpdate(itemID, episodeID int64) string {
	num := uint64(vodMovieOffset + itemID)
	if episodeID > 0 {
		num = uint64(vodEpisodeOffset + episodeID)
	}
	e.vod.mu.Lock()
	f, ok := e.vod.byNum[num]
	e.vod.mu.Unlock()
	if !ok || f.Home == nil {
		return ""
	}
	e.mu.Lock()
	defer e.mu.Unlock()
	if l := e.live[*f.Home]; l != nil && !l.repAt.IsZero() && l.rep.Protocol < subsProtocol {
		return e.servers[*f.Home].Name
	}
	return ""
}
