package cache

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strconv"
	"strings"
	"time"

	"github.com/redis/go-redis/v9"
)

// ---- VOD viewers ------------------------------------------------------------------------
//
// A line that plays a library movie or episode is redirected to the file on a
// load balancer; the main server does not see the bytes. So each redirect
// gets a session tag (the same one again for the same line, address and
// title while it is fresh) that rides along on the file link. The agent on the
// load balancer reports the activity of each tag (package node) and the VOD
// watcher (package vodwatch) keeps the playing sessions alive here:
//
//	vs:<tag>                       the session (JSON)
//	vsk:<uid>:<ip>:<item>:<ep>     -> tag (re-requests and seeks keep the session)
//	vsw:<uid>:<ip>:<work>          -> tag (the last session on any version of a work,
//	                               xtream/vodsession.go)
//	vsl                            sorted set tag -> last activity (unix ms): who is watching now
//	vsx:<tag>                      the session was ended (kicked / replaced); the watcher tells its agent
//
// Every session is also a connection of the line ("vod-<tag>|<ip>" in
// conn:<uid>), so VOD counts against max_connections like a channel.

const (
	vodKeep      = 15 * time.Minute // a paused or stopped session keeps its tag this long
	vodEndedKeep = 9 * time.Hour    // an ended tag is refused by the agent for as long as its link lives
	// VODMemberPrefix marks VOD sessions in a line's connection set.
	VODMemberPrefix = "vod-"
)

// VODSession is a line playing a library title.
type VODSession struct {
	Tag       string `json:"tag"`
	UserID    int64  `json:"user_id"`
	IP        string `json:"ip"`
	UserAgent string `json:"user_agent,omitempty"`
	ItemID    int64  `json:"item_id"`              // the movie, or the series of an episode
	EpisodeID int64  `json:"episode_id,omitempty"` // 0 = a movie
	// Work: what the title is a version of – its work, for an episode with its
	// season and number ("12", "12:1:3"); "": the title is alone, or the line
	// lists every language as its own entry.
	Work    string `json:"work,omitempty"`
	NodeID  int    `json:"node_id"` // load balancer holding the file
	Started int64  `json:"started"` // unix ms
	Last    int64  `json:"last"`    // unix ms, last activity
	Bytes   int64  `json:"bytes"`   // delivered (as the agent reports)
}

// Member is the session's entry in its line's connection set.
func (s VODSession) Member() string { return VODMemberPrefix + s.Tag + "|" + s.IP }

func vodKey(tag string) string { return "vs:" + tag }
func vodLookupKey(uid int64, ip string, item, ep int64) string {
	return "vsk:" + strconv.FormatInt(uid, 10) + ":" + ip + ":" + strconv.FormatInt(item, 10) + ":" + strconv.FormatInt(ep, 10)
}
func vodWorkKey(uid int64, ip, work string) string {
	return "vsw:" + strconv.FormatInt(uid, 10) + ":" + ip + ":" + work
}
func vodEndedKey(tag string) string { return "vsx:" + tag }

const vodLiveKey = "vsl"

// VODSessionFor returns the line's fresh session for the title from ip, or a
// new one (not stored yet: StartVODSession does that after the limit check).
func (c *Cache) VODSessionFor(ctx context.Context, s VODSession) (VODSession, bool, error) {
	if tag, err := c.rdb.Get(ctx, vodLookupKey(s.UserID, s.IP, s.ItemID, s.EpisodeID)).Result(); err == nil {
		if cur, ok, err := c.VODSessionByTag(ctx, tag); err == nil && ok {
			return cur, true, nil
		}
	} else if !errors.Is(err, redis.Nil) {
		return s, false, err
	}
	b := make([]byte, 9)
	if _, err := rand.Read(b); err != nil {
		return s, false, err
	}
	s.Tag = hex.EncodeToString(b)
	s.Started = time.Now().UnixMilli()
	return s, false, nil
}

// VODWorkSession is the session that last played any version of work for
// the line from ip ("" work: none).
func (c *Cache) VODWorkSession(ctx context.Context, userID int64, ip, work string) (VODSession, bool) {
	if work == "" {
		return VODSession{}, false
	}
	tag, err := c.rdb.Get(ctx, vodWorkKey(userID, ip, work)).Result()
	if err != nil {
		return VODSession{}, false
	}
	s, ok, err := c.VODSessionByTag(ctx, tag)
	return s, ok && err == nil
}

// StartVODSession stores the session (new or again requested) as watching now.
func (c *Cache) StartVODSession(ctx context.Context, s VODSession) error {
	s.Last = time.Now().UnixMilli()
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	p := c.rdb.TxPipeline()
	p.Set(ctx, vodKey(s.Tag), data, vodKeep)
	p.Set(ctx, vodLookupKey(s.UserID, s.IP, s.ItemID, s.EpisodeID), s.Tag, vodKeep)
	if s.Work != "" {
		p.Set(ctx, vodWorkKey(s.UserID, s.IP, s.Work), s.Tag, vodKeep)
	}
	p.ZAdd(ctx, vodLiveKey, redis.Z{Score: float64(s.Last), Member: s.Tag})
	_, err = p.Exec(ctx)
	return err
}

// VODSessionByTag reads a session.
func (c *Cache) VODSessionByTag(ctx context.Context, tag string) (VODSession, bool, error) {
	var s VODSession
	data, err := c.rdb.Get(ctx, vodKey(tag)).Bytes()
	if errors.Is(err, redis.Nil) {
		return s, false, nil
	}
	if err != nil {
		return s, false, err
	}
	if json.Unmarshal(data, &s) != nil {
		return s, false, nil
	}
	return s, true, nil
}

// TouchVODSession records activity the agent reported: the session stays
// watching and counted as a connection of its line.
func (c *Cache) TouchVODSession(ctx context.Context, s VODSession, bytes int64) error {
	now := time.Now()
	s.Last = now.UnixMilli()
	if bytes > s.Bytes {
		s.Bytes = bytes
	}
	data, err := json.Marshal(s)
	if err != nil {
		return err
	}
	p := c.rdb.Pipeline()
	p.Set(ctx, vodKey(s.Tag), data, vodKeep)
	p.Expire(ctx, vodLookupKey(s.UserID, s.IP, s.ItemID, s.EpisodeID), vodKeep)
	if s.Work != "" {
		p.Expire(ctx, vodWorkKey(s.UserID, s.IP, s.Work), vodKeep)
	}
	p.ZAdd(ctx, vodLiveKey, redis.Z{Score: float64(s.Last), Member: s.Tag})
	p.ZAdd(ctx, connKey(s.UserID), redis.Z{Score: float64(s.Last), Member: s.Member()})
	p.PExpire(ctx, connKey(s.UserID), c.connWindow)
	_, err = p.Exec(ctx)
	return err
}

// WatchingVOD returns the sessions active within the connection window.
func (c *Cache) WatchingVOD(ctx context.Context) ([]VODSession, error) {
	now := time.Now()
	min := strconv.FormatInt(now.Add(-c.connWindow).UnixMilli(), 10)
	// forget long idle entries of the index
	c.rdb.ZRemRangeByScore(ctx, vodLiveKey, "-inf", strconv.FormatInt(now.Add(-vodKeep).UnixMilli(), 10))
	tags, err := c.rdb.ZRangeByScore(ctx, vodLiveKey, &redis.ZRangeBy{Min: min, Max: "+inf"}).Result()
	if err != nil || len(tags) == 0 {
		return nil, err
	}
	keys := make([]string, len(tags))
	for i, t := range tags {
		keys[i] = vodKey(t)
	}
	vals, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	out := make([]VODSession, 0, len(vals))
	for _, v := range vals {
		str, ok := v.(string)
		if !ok {
			continue
		}
		var s VODSession
		if json.Unmarshal([]byte(str), &s) == nil {
			out = append(out, s)
		}
	}
	return out, nil
}

// KnownVODSessions returns the stored sessions of the tags (missing ones are left out).
func (c *Cache) KnownVODSessions(ctx context.Context, tags []string) (map[string]VODSession, error) {
	out := map[string]VODSession{}
	if len(tags) == 0 {
		return out, nil
	}
	keys := make([]string, len(tags))
	for i, t := range tags {
		keys[i] = vodKey(t)
	}
	vals, err := c.rdb.MGet(ctx, keys...).Result()
	if err != nil {
		return nil, err
	}
	for _, v := range vals {
		if str, ok := v.(string); ok {
			var s VODSession
			if json.Unmarshal([]byte(str), &s) == nil {
				out[s.Tag] = s
			}
		}
	}
	return out, nil
}

// EndVODSession ends a session (kicked, replaced, account no longer valid):
// it stops counting and its agent is told to stop delivering (EndedVODTags).
func (c *Cache) EndVODSession(ctx context.Context, tag string) error {
	s, ok, err := c.VODSessionByTag(ctx, tag)
	if err != nil {
		return err
	}
	byWork := false // the work's entry still names this session (not the one that took its place)
	if ok && s.Work != "" {
		cur, _ := c.rdb.Get(ctx, vodWorkKey(s.UserID, s.IP, s.Work)).Result()
		byWork = cur == tag
	}
	p := c.rdb.TxPipeline()
	p.Del(ctx, vodKey(tag))
	p.ZRem(ctx, vodLiveKey, tag)
	p.Set(ctx, vodEndedKey(tag), "1", vodEndedKeep)
	if ok {
		p.Del(ctx, vodLookupKey(s.UserID, s.IP, s.ItemID, s.EpisodeID))
		if byWork {
			p.Del(ctx, vodWorkKey(s.UserID, s.IP, s.Work))
		}
		p.ZRem(ctx, connKey(s.UserID), s.Member())
	}
	_, err = p.Exec(ctx)
	return err
}

// VODEnded reports which of the tags were ended (the agent should refuse them).
func (c *Cache) VODEnded(ctx context.Context, tags []string) (map[string]bool, error) {
	out := map[string]bool{}
	if len(tags) == 0 {
		return out, nil
	}
	p := c.rdb.Pipeline()
	cmds := make([]*redis.IntCmd, len(tags))
	for i, t := range tags {
		cmds[i] = p.Exists(ctx, vodEndedKey(t))
	}
	if _, err := p.Exec(ctx); err != nil {
		return nil, err
	}
	for i, cmd := range cmds {
		if cmd.Val() > 0 {
			out[tags[i]] = true
		}
	}
	return out, nil
}

// VODTagOf returns the tag of a VOD member of a connection set ("" = not VOD).
func VODTagOf(member string) string {
	if !strings.HasPrefix(member, VODMemberPrefix) {
		return ""
	}
	tag := strings.TrimPrefix(member, VODMemberPrefix)
	if i := strings.LastIndex(tag, "|"); i >= 0 {
		tag = tag[:i]
	}
	return tag
}
