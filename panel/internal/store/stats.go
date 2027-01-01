package store

import (
	"context"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// StatSample is one server's 5-minute sample.
type StatSample struct {
	T       time.Time
	Server  string
	Name    string
	Viewers int
	Lines   int
	VOD     int
	TxKbps  int
	RxKbps  int
	CPU     float64
}

func (s *Store) InsertStatSamples(ctx context.Context, list []StatSample) error {
	for _, x := range list {
		if _, err := s.pool.Exec(ctx, `INSERT INTO stat_samples (t, server, name, viewers, lines, vod, tx_kbps, rx_kbps, cpu)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9) ON CONFLICT (t, server) DO NOTHING`,
			x.T, x.Server, x.Name, x.Viewers, x.Lines, x.VOD, x.TxKbps, x.RxKbps, x.CPU); err != nil {
			return err
		}
	}
	return nil
}

// AddChannelMinutes adds viewer minutes and starts per stream slug for a day
// and keeps the peak.
func (s *Store) AddChannelMinutes(ctx context.Context, day time.Time, minutes, peaks, starts map[string]int) error {
	for slug, m := range minutes {
		if _, err := s.pool.Exec(ctx, `INSERT INTO stat_channels (day, stream_id, viewer_minutes, peak, starts)
			SELECT $1::date, id, $3, $4, $5 FROM streams WHERE stream_slug = $2
			ON CONFLICT (day, stream_id) DO UPDATE SET viewer_minutes = stat_channels.viewer_minutes + EXCLUDED.viewer_minutes,
				peak = GREATEST(stat_channels.peak, EXCLUDED.peak), starts = stat_channels.starts + EXCLUDED.starts`, day, slug, m, peaks[slug], starts[slug]); err != nil {
			return err
		}
	}
	return nil
}

// AddChannelHour adds viewer minutes per stream slug to the hour of at and
// keeps the peak; hours older than two days go.
func (s *Store) AddChannelHour(ctx context.Context, at time.Time, minutes, peaks map[string]int) error {
	hour := at.UTC().Truncate(time.Hour)
	var slugs []string
	var mins, tops []int
	for slug, m := range minutes {
		slugs, mins, tops = append(slugs, slug), append(mins, m), append(tops, peaks[slug])
	}
	if _, err := s.pool.Exec(ctx, `INSERT INTO stat_channel_hours (hour, stream_id, viewer_minutes, peak)
		SELECT $1, st.id, x.minutes, x.peak FROM unnest($2::text[], $3::int[], $4::int[]) x(slug, minutes, peak) JOIN streams st ON st.stream_slug = x.slug
		ON CONFLICT (hour, stream_id) DO UPDATE SET viewer_minutes = stat_channel_hours.viewer_minutes + EXCLUDED.viewer_minutes,
			peak = GREATEST(stat_channel_hours.peak, EXCLUDED.peak)`, hour, slugs, mins, tops); err != nil {
		return err
	}
	_, err := s.pool.Exec(ctx, `DELETE FROM stat_channel_hours WHERE hour < $1`, hour.Add(-48*time.Hour))
	return err
}

// StatPoint is one bucket of a server's series.
type StatPoint struct {
	T       time.Time `json:"t"`
	Viewers int       `json:"viewers"`
	Lines   int       `json:"lines"`
	VOD     int       `json:"vod"`
	TxKbps  int       `json:"tx_kbps"`
	CPU     float64   `json:"cpu"`
}

// StatSeries returns per server the bucketed samples since a time.
func (s *Store) StatSeries(ctx context.Context, since time.Time, bucket time.Duration) (map[string][]StatPoint, map[string]string, error) {
	rows, err := s.pool.Query(ctx, `SELECT server, max(name), date_bin(make_interval(secs => $2), t, TIMESTAMPTZ '2000-01-01') AS b,
			max(viewers), max(lines), max(vod), avg(tx_kbps)::int, avg(cpu)::real
		FROM stat_samples WHERE t >= $1 GROUP BY server, b ORDER BY b`, since, bucket.Seconds())
	if err != nil {
		return nil, nil, err
	}
	defer rows.Close()
	out, names := map[string][]StatPoint{}, map[string]string{}
	for rows.Next() {
		var server, name string
		var p StatPoint
		var cpu float32
		if err := rows.Scan(&server, &name, &p.T, &p.Viewers, &p.Lines, &p.VOD, &p.TxKbps, &cpu); err != nil {
			return nil, nil, err
		}
		p.CPU = float64(cpu)
		out[server] = append(out[server], p)
		names[server] = name
	}
	return out, names, rows.Err()
}

// StatTotals is a period on the main server.
type StatTotals struct {
	PeakViewers int     `json:"peak_viewers"`
	PeakAt      *string `json:"peak_at"`
	AvgViewers  float64 `json:"avg_viewers"`
	PeakLines   int     `json:"peak_lines"`
	DataOutGB   float64 `json:"data_out_gb"` // all servers
	PeakTxKbps  int     `json:"peak_tx_kbps"`
}

// StatDayBefore summarises the 24 hours before since; nil when they were not
// counted nearly whole (samples come every 5 minutes): a comparison would mislead.
func (s *Store) StatDayBefore(ctx context.Context, since time.Time) (*StatTotals, error) {
	from := since.Add(-24 * time.Hour)
	var n int
	if err := s.pool.QueryRow(ctx, `SELECT count(*) FROM stat_samples WHERE server = 'main' AND t >= $1 AND t < $2`, from, since).Scan(&n); err != nil || n < 24*12*9/10 {
		return nil, err
	}
	t, err := s.StatTotals(ctx, from, since)
	return &t, err
}

// StatTotals summarises the samples from since until before until.
func (s *Store) StatTotals(ctx context.Context, since, until time.Time) (StatTotals, error) {
	var t StatTotals
	err := s.pool.QueryRow(ctx, `SELECT COALESCE(max(viewers), 0), COALESCE(avg(viewers), 0), COALESCE(max(lines), 0),
			(SELECT to_char(t AT TIME ZONE 'UTC', 'YYYY-MM-DD"T"HH24:MI:SS"Z"') FROM stat_samples WHERE server = 'main' AND t >= $1 AND t < $2 ORDER BY viewers DESC, t DESC LIMIT 1)
		FROM stat_samples WHERE server = 'main' AND t >= $1 AND t < $2`, since, until).Scan(&t.PeakViewers, &t.AvgViewers, &t.PeakLines, &t.PeakAt)
	if err != nil {
		return t, err
	}
	// kbit/s averaged over 5 minutes -> GB: kbps * 300 s / 8 / 1e6
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(sum(tx_kbps)::float8 * 300 / 8 / 1e6, 0) FROM stat_samples WHERE t >= $1 AND t < $2`, since, until).Scan(&t.DataOutGB)
	if err != nil {
		return t, err
	}
	err = s.pool.QueryRow(ctx, `SELECT COALESCE(max(total), 0) FROM (SELECT sum(tx_kbps) AS total FROM stat_samples WHERE t >= $1 AND t < $2 GROUP BY t) x`, since, until).Scan(&t.PeakTxKbps)
	return t, err
}

// TopChannel is a channel ranked by viewing time.
type TopChannel struct {
	ID            int64  `json:"id"`
	Name          string `json:"name"`
	Logo          string `json:"logo_url"`
	ViewerMinutes int    `json:"viewer_minutes"`
	Peak          int    `json:"peak"`
}

func (s *Store) TopChannels(ctx context.Context, sinceDay time.Time, limit int) ([]TopChannel, error) {
	return s.topChannels(ctx, `stat_channels c JOIN streams st ON st.id = c.stream_id WHERE c.day >= $1::date`, sinceDay, limit)
}

// TopChannelsDay ranks the 24 hours before now (whole hours). While the hours
// are counted only since today (dayStart, the day of the update), it is today.
func (s *Store) TopChannelsDay(ctx context.Context, now, dayStart time.Time, limit int) ([]TopChannel, error) {
	var first *time.Time
	if err := s.pool.QueryRow(ctx, `SELECT min(hour) FROM stat_channel_hours`).Scan(&first); err != nil {
		return nil, err
	}
	if first == nil || !first.Before(dayStart) {
		return s.TopChannels(ctx, dayStart, limit)
	}
	return s.topChannels(ctx, `stat_channel_hours c JOIN streams st ON st.id = c.stream_id WHERE c.hour >= $1`, now.UTC().Truncate(time.Hour).Add(-24*time.Hour), limit)
}

func (s *Store) topChannels(ctx context.Context, from string, since time.Time, limit int) ([]TopChannel, error) {
	rows, err := s.pool.Query(ctx, `SELECT st.id, st.name, st.logo_url, sum(c.viewer_minutes)::int, max(c.peak)
		FROM `+from+` GROUP BY st.id ORDER BY 4 DESC LIMIT $2`, since, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []TopChannel{}
	for rows.Next() {
		var c TopChannel
		if err := rows.Scan(&c.ID, &c.Name, &c.Logo, &c.ViewerMinutes, &c.Peak); err != nil {
			return nil, err
		}
		out = append(out, c)
	}
	return out, rows.Err()
}

// DayCount is a value per calendar day.
type DayCount struct {
	Day   string        `json:"day"` // YYYY-MM-DD
	Lines int           `json:"lines"`
	Spent credit.Amount `json:"credits"`
}

// BusinessDays counts new lines and the resellers' credits spent on lines per
// calendar day in tz. Each table is read once: the page covers 90 days, and a
// big panel has a credit log of hundreds of thousands of rows.
func (s *Store) BusinessDays(ctx context.Context, sinceDay time.Time, tz string) ([]DayCount, error) {
	rows, err := s.pool.Query(ctx, `WITH days AS (
			SELECT generate_series(($1::timestamptz AT TIME ZONE $2)::date, (now() AT TIME ZONE $2)::date, '1 day')::date AS d
		), made AS (
			SELECT (created_at AT TIME ZONE $2)::date AS d, count(*) AS n FROM users WHERE created_at >= $1 GROUP BY 1
		), spent AS (
			SELECT (created_at AT TIME ZONE $2)::date AS d, -sum(delta) AS n FROM credit_log
			WHERE created_at >= $1 AND account_id IS NOT NULL AND reason IN ('line_create', 'line_extend', 'line_package', 'line_refund') GROUP BY 1
		)
		SELECT to_char(d, 'YYYY-MM-DD'), COALESCE(made.n, 0)::int, COALESCE(spent.n, 0)::bigint
		FROM days LEFT JOIN made USING (d) LEFT JOIN spent USING (d) ORDER BY d`, sinceDay, tz)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []DayCount{}
	for rows.Next() {
		var d DayCount
		if err := rows.Scan(&d.Day, &d.Lines, &d.Spent); err != nil {
			return nil, err
		}
		out = append(out, d)
	}
	return out, rows.Err()
}

// StreamSlugsByID maps stream ids to their slugs (the 2.0 engine names
// channels by id, the statistics and the connection list by slug).
func (s *Store) StreamSlugsByID(ctx context.Context, ids []int64) (map[int64]string, error) {
	out := map[int64]string{}
	if len(ids) == 0 {
		return out, nil
	}
	rows, err := s.pool.Query(ctx, `SELECT id, stream_slug FROM streams WHERE id = ANY($1)`, ids)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var slug string
		if err := rows.Scan(&id, &slug); err != nil {
			return nil, err
		}
		out[id] = slug
	}
	return out, rows.Err()
}
