package streamlink

import (
	"context"
	"encoding/json"
	"errors"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"
)

// The arrival statistics in the database (migration 0335).

// saveReach writes closed quarters and the names of their networks. Rows of
// a server that was removed meanwhile are left out.
func (d db) saveReach(ctx context.Context, rows []reachRow, names map[int64]string) error {
	n := len(rows)
	srv, asn, cc, at := make([]int32, n), make([]int64, n), make([]string, n), make([]time.Time, n)
	sent, arrived, delay, held := make([]int32, n), make([]int32, n), make([]int64, n), make([]bool, n)
	for i, r := range rows {
		srv[i], asn[i], cc[i], at[i] = int32(r.Server), r.ASN, r.Country, r.Quarter
		sent[i], arrived[i], delay[i], held[i] = int32(r.Sent), int32(r.Arrived), r.DelayMS, r.Held
	}
	var nets []int64
	var text []string
	for a, name := range names {
		nets, text = append(nets, a), append(text, strings.ToValidUTF8(name, ""))
	}
	return pgx.BeginFunc(ctx, d.pool, func(tx pgx.Tx) error {
		// a quarter is there already when the panel was restarted in it
		if _, err := tx.Exec(ctx, `INSERT INTO reach_quarters AS q (server_id, asn, country, quarter, sent, arrived, delay_ms, held)
			SELECT x.s, x.a, x.c, x.t, sum(x.n), sum(x.ok), sum(x.d), bool_or(x.h)
			  FROM unnest($1::int[], $2::bigint[], $3::text[], $4::timestamptz[], $5::int[], $6::int[], $7::bigint[], $8::bool[]) AS x(s, a, c, t, n, ok, d, h)
			  JOIN engine_servers e ON e.id = x.s GROUP BY 1, 2, 3, 4
			ON CONFLICT (server_id, asn, country, quarter) DO UPDATE SET sent = q.sent + EXCLUDED.sent, arrived = q.arrived + EXCLUDED.arrived,
				delay_ms = q.delay_ms + EXCLUDED.delay_ms, held = q.held OR EXCLUDED.held`, srv, asn, cc, at, sent, arrived, delay, held); err != nil {
			return err
		}
		_, err := tx.Exec(ctx, `INSERT INTO reach_networks (asn, name) SELECT * FROM unnest($1::bigint[], $2::text[])
			ON CONFLICT (asn) DO UPDATE SET name = EXCLUDED.name, seen_at = now()`, nets, text)
		return err
	})
}

// pruneReach deletes what is older than before, and the oldest quarters
// beyond rows (the findings, which are few, stay their time).
func (d db) pruneReach(ctx context.Context, before time.Time, rows int64) error {
	quarters := before
	var oldest *time.Time
	if err := d.pool.QueryRow(ctx, `SELECT min(t) FROM (SELECT quarter AS t, sum(count(*)) OVER (ORDER BY quarter DESC) AS n
		FROM reach_quarters GROUP BY quarter) x WHERE n <= $1`, rows).Scan(&oldest); err != nil {
		return err
	}
	if oldest != nil && oldest.After(before) {
		quarters = *oldest
	}
	if _, err := d.pool.Exec(ctx, `DELETE FROM reach_quarters WHERE quarter < $1`, quarters); err != nil {
		return err
	}
	for _, q := range []string{`DELETE FROM reach_findings WHERE ended_at < $1`,
		`DELETE FROM reach_networks n WHERE seen_at < $1 AND NOT EXISTS (SELECT 1 FROM reach_quarters q WHERE q.asn = n.asn)`} {
		if _, err := d.pool.Exec(ctx, q, before); err != nil {
			return err
		}
	}
	return nil
}

// reachBase is what is usual since: per server and network, the quarters
// without a finding.
func (d db) reachBase(ctx context.Context, since time.Time) (map[reachPairKey]reachBase, error) {
	rows, err := d.pool.Query(ctx, `SELECT server_id, asn, country, sum(sent), sum(arrived) FROM reach_quarters
		WHERE quarter >= $1 AND NOT held GROUP BY 1, 2, 3`, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[reachPairKey]reachBase{}
	for rows.Next() {
		var k reachPairKey
		var id int32
		var b reachBase
		if err := rows.Scan(&id, &k.net.asn, &k.net.cc, &b.sent, &b.arrived); err != nil {
			return nil, err
		}
		k.lb = uint32(id)
		out[k] = b
	}
	return out, rows.Err()
}

// ---- findings ---------------------------------------------------------------------

const findingCols = `f.id, f.server_id, f.asn, f.country, f.network, f.state, f.since, f.found_at, f.ended_at, f.ended_why, f.sent, f.arrived,
	f.lines, f.line_count, f.others, f.checks`

func scanFinding(row pgx.Row) (ReachFindingRow, error) {
	var f ReachFindingRow
	var id int32
	var others, checks []byte
	err := row.Scan(&f.ID, &id, &f.ASN, &f.Country, &f.Network, &f.State, &f.Since, &f.FoundAt, &f.EndedAt, &f.EndedWhy, &f.Sent, &f.Arrived,
		&f.Lines, &f.LineCount, &others, &checks)
	if errors.Is(err, pgx.ErrNoRows) {
		return f, errNotFound
	}
	if err != nil {
		return f, err
	}
	f.Server = uint32(id)
	_ = json.Unmarshal(others, &f.Others)
	if checks != nil {
		_ = json.Unmarshal(checks, &f.Checks)
	}
	return f, nil
}

func (d db) findings(ctx context.Context, where string, args ...any) ([]ReachFindingRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT `+findingCols+` FROM reach_findings f `+where, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReachFindingRow
	for rows.Next() {
		f, err := scanFinding(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, f)
	}
	return out, rows.Err()
}

// openReachFindings are the findings open from before the start.
func (d db) openReachFindings(ctx context.Context) ([]*reachOpen, error) {
	list, err := d.findings(ctx, `WHERE f.ended_at IS NULL`)
	if err != nil {
		return nil, err
	}
	var out []*reachOpen
	for _, f := range list {
		o := &reachOpen{id: f.ID, key: reachPairKey{f.Server, netKey{f.ASN, f.Country}}, network: f.Network, state: f.State, since: f.Since,
			found: f.FoundAt, sent: f.Sent, arrived: f.Arrived, lines: map[uint64]struct{}{}, full: f.LineCount > len(f.Lines), others: f.Others, checks: f.Checks}
		for _, l := range f.Lines {
			o.lines[uint64(l)] = struct{}{}
		}
		out = append(out, o)
	}
	return out, nil
}

func othersJSON(list []ReachOther) []byte {
	if len(list) == 0 {
		return []byte("[]")
	}
	b, _ := json.Marshal(list)
	return b
}

func (d db) insertReachFinding(ctx context.Context, f ReachFindingRow) (int64, error) {
	var id int64
	err := d.pool.QueryRow(ctx, `INSERT INTO reach_findings (server_id, asn, country, network, state, since, found_at, sent, arrived, lines, line_count, others)
		VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, $10, $11, $12) RETURNING id`, int32(f.Server), f.ASN, f.Country, strings.ToValidUTF8(f.Network, ""), f.State,
		f.Since, f.FoundAt, f.Sent, f.Arrived, f.Lines, f.LineCount, othersJSON(f.Others)).Scan(&id)
	return id, err
}

func (d db) updateReachFinding(ctx context.Context, f ReachFindingRow) error {
	_, err := d.pool.Exec(ctx, `UPDATE reach_findings SET state = $2, sent = $3, arrived = $4, lines = $5, line_count = $6, others = $7 WHERE id = $1`,
		f.ID, f.State, f.Sent, f.Arrived, f.Lines, f.LineCount, othersJSON(f.Others))
	return err
}

func (d db) endReachFinding(ctx context.Context, id int64, at time.Time, why string) error {
	_, err := d.pool.Exec(ctx, `UPDATE reach_findings SET ended_at = $2, ended_why = $3 WHERE id = $1 AND ended_at IS NULL`, id, at, why)
	return err
}

func (d db) saveReachChecks(ctx context.Context, id int64, c *ReachChecks) error {
	b, err := json.Marshal(c)
	if err != nil {
		return err
	}
	_, err = d.pool.Exec(ctx, `UPDATE reach_findings SET checks = $2 WHERE id = $1`, id, b)
	return err
}

// ---- the views --------------------------------------------------------------------

// reachSums sums the quarters since per server and network.
func (d db) reachSums(ctx context.Context, since time.Time, server uint32) (map[reachPairKey]reachRow, error) {
	rows, err := d.pool.Query(ctx, `SELECT server_id, asn, country, sum(sent), sum(arrived), sum(delay_ms) FROM reach_quarters
		WHERE quarter >= $1 AND ($2 = 0 OR server_id = $2) GROUP BY 1, 2, 3`, since, int32(server))
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[reachPairKey]reachRow{}
	for rows.Next() {
		var id int32
		var r reachRow
		if err := rows.Scan(&id, &r.ASN, &r.Country, &r.Sent, &r.Arrived, &r.DelayMS); err != nil {
			return nil, err
		}
		r.Server = uint32(id)
		out[reachPairKey{r.Server, netKey{r.ASN, r.Country}}] = r
	}
	return out, rows.Err()
}

// ReachPoint is a part of a history: the lines sent in it, and those that
// arrived.
type ReachPoint struct {
	T       time.Time `json:"t"`
	Sent    int       `json:"sent"`
	Arrived int       `json:"arrived"`
}

func (d db) reachHistory(ctx context.Context, since time.Time, step int, server uint32, net netKey) ([]ReachPoint, error) {
	rows, err := d.pool.Query(ctx, `SELECT to_timestamp(floor(extract(epoch FROM quarter) / $2) * $2) AS t, sum(sent), sum(arrived) FROM reach_quarters
		WHERE quarter >= $1 AND ($3 = 0 OR server_id = $3) AND asn = $4 AND country = $5 GROUP BY 1 ORDER BY 1`, since, step, int32(server), net.asn, net.cc)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ReachPoint
	for rows.Next() {
		var p ReachPoint
		if err := rows.Scan(&p.T, &p.Sent, &p.Arrived); err != nil {
			return nil, err
		}
		out = append(out, p)
	}
	return out, rows.Err()
}

func (d db) reachNames(ctx context.Context) (map[int64]string, error) {
	rows, err := d.pool.Query(ctx, `SELECT asn, name FROM reach_networks`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := map[int64]string{}
	for rows.Next() {
		var a int64
		var n string
		if err := rows.Scan(&a, &n); err != nil {
			return nil, err
		}
		out[a] = n
	}
	return out, rows.Err()
}
