package store

import "context"

// The XUI server tree of a channel as its 2.0 stream server list (#52's
// engine_channels and engine_channel_servers, #53):
//
//   - the XUI servers mapped to a stream server, in the tree's priority
//     order; one XUI server per stream server (the first one wins);
//   - source_mode single when one server pulls from the source in XUI, multi
//     when several do; the first of them (the main server first) is
//     is_source;
//   - single mode: a server on level 3 or 4 is pinned to its XUI parent (on
//     level 2 it pulls from the source node anyway); multi mode: every server
//     pulls from the source itself, a deeper XUI tree is reported;
//   - XUI's catch-up server becomes the timeshift server when it is in the list.
//
// What does not fit is a report item: a tree none of whose servers is mapped
// (server_tree_not_applied), a server left out (server_tree_unmapped), a pin
// that cannot be kept (server_tree_pin_dropped), a deeper tree in multi mode
// (server_tree_multi).

// maxPinLevel: parent pins reach level 4 (K-219).
const maxPinLevel = 4

type createdTree struct {
	id int64
	ch XUIChannel
}

func (w *xuiWriter) serverLists(ctx context.Context, trees []createdTree) error {
	const sec = "live"
	if len(trees) == 0 {
		return nil
	}
	known := map[int]bool{} // stream servers that are not cancelled
	rows, err := w.tx.Query(ctx, `SELECT id FROM engine_servers WHERE status <> 'cancelled'`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int32
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return err
		}
		known[int(id)] = true
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, t := range trees {
		ch, tree := t.ch, t.ch.Tree
		type row struct {
			server, parent int
			source         bool
		}
		var list []row
		in := map[int]bool{}      // stream servers in the list
		engineOf := map[int]int{} // XUI server → its stream server in the list
		var left []string         // XUI servers mapped to no (known) stream server
		for _, s := range tree.Servers {
			if s.Engine <= 0 || !known[s.Engine] {
				left = append(left, s.Name)
				continue
			}
			if in[s.Engine] {
				engineOf[s.XUIServer] = s.Engine
				continue
			}
			in[s.Engine] = true
			engineOf[s.XUIServer] = s.Engine
			list = append(list, row{server: s.Engine})
		}
		if len(list) == 0 {
			if len(tree.Servers) > 1 || tree.Servers[0].Level != 1 {
				w.res.add(sec, "server_tree_not_applied", 1)
				w.res.item(sec, "server_tree_not_applied", ch.XUIID, ch.Name, tree.String())
			}
			continue
		}
		for _, n := range left {
			w.res.item(sec, "server_tree_unmapped", ch.XUIID, ch.Name, n)
		}
		mode := tree.SourceMode
		if mode != "multi" {
			mode = "single"
		}
		pos := map[int]int{}
		for i, r := range list {
			pos[r.server] = i
		}
		sourceSet, deeper := false, false
		for _, s := range tree.Servers {
			e, ok := engineOf[s.XUIServer]
			if !ok {
				continue
			}
			i := pos[e]
			if s.Level == 1 && !sourceSet {
				list[i].source, sourceSet = true, true
			}
			if s.Level < 2 || list[i].parent != 0 || list[i].source {
				continue
			}
			if mode == "multi" {
				deeper = true
				continue
			}
			if s.Level < 3 {
				continue // pulls from the source node anyway
			}
			p, ok := engineOf[s.Parent]
			if s.Level > maxPinLevel || !ok || p == e {
				w.res.item(sec, "server_tree_pin_dropped", ch.XUIID, ch.Name, s.Name)
				continue
			}
			list[i].parent = p
		}
		if deeper {
			w.res.item(sec, "server_tree_multi", ch.XUIID, ch.Name, tree.String())
		}
		var ts *int32
		if ch.TimeshiftServer > 0 && in[ch.TimeshiftServer] {
			v := int32(ch.TimeshiftServer)
			ts = &v
		}
		if _, err := w.tx.Exec(ctx, `INSERT INTO engine_channels (stream_id, source_mode, timeshift_server) VALUES ($1, $2, $3)`,
			t.id, mode, ts); err != nil {
			return mapErr(err)
		}
		for i, r := range list {
			var parent *int32
			if r.parent > 0 {
				v := int32(r.parent)
				parent = &v
			}
			if _, err := w.tx.Exec(ctx, `INSERT INTO engine_channel_servers (stream_id, server_id, position, is_source, parent_id)
				VALUES ($1, $2, $3, $4, $5)`, t.id, int32(r.server), i, r.source, parent); err != nil {
				return mapErr(err)
			}
		}
		w.res.add(sec, "server_tree_applied", 1)
		if len(left) > 0 {
			w.res.add(sec, "server_tree_partial", 1)
		}
	}
	return nil
}
