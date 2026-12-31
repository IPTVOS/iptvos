package store

import (
	"context"
	"fmt"

	"github.com/jackc/pgx/v5"
)

// The stream servers an import names for its live channels (#132): an
// import's server ids are 2.0 stream servers (engine_servers); the ones of
// enrolled servers become the channel's server list, the others are
// dropped.

// channelList is the stream server list an import gives a channel.
type channelList struct {
	servers   []int // in order, the priority
	timeshift int   // the server that records its catch-up (0: the engine picks)
}

// enrolledStreamServers are the ids of the enrolled (active) stream servers.
func enrolledStreamServers(ctx context.Context, tx pgx.Tx) (map[int]bool, error) {
	rows, err := tx.Query(ctx, `SELECT id FROM engine_servers WHERE status = 'active'`)
	if err != nil {
		return nil, err
	}
	ids, err := pgx.CollectRows(rows, pgx.RowTo[int32])
	if err != nil {
		return nil, err
	}
	out := make(map[int]bool, len(ids))
	for _, id := range ids {
		out[int(id)] = true
	}
	return out, nil
}

// newChannelList keeps of d's servers the enrolled ones, in order and once
// each; the catch-up server only when it is one of them and the channel
// has catch-up.
func newChannelList(d ImportDelivery, enrolled map[int]bool) channelList {
	var l channelList
	seen := map[int]bool{}
	for _, id := range d.ServerIDs {
		if enrolled[id] && !seen[id] {
			seen[id] = true
			l.servers = append(l.servers, id)
		}
	}
	if d.ArchiveDays > 0 && seen[d.ArchiveServerID] {
		l.timeshift = d.ArchiveServerID
	}
	return l
}

// enrolledIDs keeps the enrolled servers of ids, in order and once each.
func enrolledIDs(ids []int, enrolled map[int]bool) []int32 {
	out := []int32{}
	for _, id := range newChannelList(ImportDelivery{ServerIDs: ids}, enrolled).servers {
		out = append(out, int32(id))
	}
	return out
}

// importedServers are the enrolled stream servers an import gives a film or
// episode to play through (empty: none chosen).
func importedServers(e ImportEntry, opt ImportOptions, enrolled map[int]bool) []int {
	if e.Delivery != nil {
		return newChannelList(*e.Delivery, enrolled).servers
	}
	return newChannelList(ImportDelivery{ServerIDs: opt.ServerIDs}, enrolled).servers
}

// setURLServers gives the library's films with these URLs their servers: a
// playlist imported again with other servers chosen.
func setURLServers(ctx context.Context, tx pgx.Tx, servers map[string][]int) error {
	lists := map[string][]string{} // the same list for many films: one statement
	of := map[string][]int32{}
	for u, ids := range servers {
		k := fmt.Sprint(ids)
		lists[k] = append(lists[k], u)
		if of[k] == nil {
			for _, id := range ids {
				of[k] = append(of[k], int32(id))
			}
		}
	}
	for k, urls := range lists {
		if _, err := tx.Exec(ctx, `UPDATE vod_files SET server_ids = $1 WHERE root_id IS NULL AND episode_id IS NULL AND (source_url = ANY($2) OR (playlist_url <> '' AND playlist_url = ANY($2)))`, of[k], urls); err != nil {
			return mapErr(err)
		}
	}
	return nil
}

// setChannelList replaces the channel's stream server list (the Servers
// card's list, engine_channels and engine_channel_servers); a server that
// stays in it keeps its source flag and its parent while that parent stays
// too; the other settings there (source mode, distribution) stay, a
// timeshift or thumbnail server that left the list is cleared.
func setChannelList(ctx context.Context, tx pgx.Tx, id int64, l channelList) error {
	var ts *int32
	if l.timeshift > 0 {
		v := int32(l.timeshift)
		ts = &v
	}
	ids := make([]int32, len(l.servers))
	for i, s := range l.servers {
		ids[i] = int32(s)
	}
	// a timeshift server set before stays while it is in the new list
	if _, err := tx.Exec(ctx, `INSERT INTO engine_channels (stream_id, timeshift_server) VALUES ($1, $2)
		ON CONFLICT (stream_id) DO UPDATE SET timeshift_server = CASE
			WHEN EXCLUDED.timeshift_server IS NOT NULL THEN EXCLUDED.timeshift_server
			WHEN engine_channels.timeshift_server = ANY($3::int[]) THEN engine_channels.timeshift_server END,
			thumbnail_server = CASE WHEN engine_channels.thumbnail_server = ANY($3::int[]) THEN engine_channels.thumbnail_server END,
			updated_at = now()`, id, ts, ids); err != nil {
		return mapErr(err)
	}
	_, err := tx.Exec(ctx, `WITH old AS (DELETE FROM engine_channel_servers WHERE stream_id = $1 RETURNING server_id, is_source, parent_id)
		INSERT INTO engine_channel_servers (stream_id, server_id, position, is_source, parent_id)
		SELECT $1, x.s, x.p::int - 1, COALESCE(o.is_source, false), CASE WHEN o.parent_id = ANY($2::int[]) THEN o.parent_id END
		FROM unnest($2::int[]) WITH ORDINALITY AS x(s, p) LEFT JOIN old o ON o.server_id = x.s`, id, ids)
	return mapErr(err)
}

// SetChannelStreamServers gives a live channel the enrolled stream servers
// of ids as its server list (an API's server_ids); when none of them is an
// enrolled stream server nothing changes. It reports whether the list was set.
func (s *Store) SetChannelStreamServers(ctx context.Context, id int64, ids []int) (bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return false, err
	}
	defer tx.Rollback(ctx)
	enrolled, err := enrolledStreamServers(ctx, tx)
	if err != nil {
		return false, err
	}
	l := newChannelList(ImportDelivery{ServerIDs: ids}, enrolled)
	if len(l.servers) == 0 {
		return false, nil
	}
	if err := setChannelList(ctx, tx, id, l); err != nil {
		return false, err
	}
	return true, tx.Commit(ctx)
}

// EnrolledStreamServers are the ids of the enrolled (active) stream servers.
func (s *Store) EnrolledStreamServers(ctx context.Context) (map[int]bool, error) {
	tx, err := s.pool.Begin(ctx)
	if err != nil {
		return nil, err
	}
	defer tx.Rollback(ctx)
	return enrolledStreamServers(ctx, tx)
}
