package store

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/db"
)

func refusalStore(t *testing.T) (*Store, context.Context) {
	t.Helper()
	dbURL := os.Getenv("IPTVOS_TEST_DATABASE_URL")
	if dbURL == "" {
		t.Skip("IPTVOS_TEST_DATABASE_URL is not set")
	}
	ctx := context.Background()
	pool, err := db.Connect(ctx, db.PoolOptions{URL: dbURL, MaxConns: 2})
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(pool.Close)
	if _, err := db.Migrate(ctx, pool); err != nil {
		t.Fatal(err)
	}
	return New(pool), ctx
}

func testLine(t *testing.T, s *Store, name string) *User {
	t.Helper()
	_, _ = s.pool.Exec(context.Background(), `DELETE FROM users WHERE username = $1`, name)
	u, err := s.CreateUser(context.Background(), NewUser{Username: name, PasswordHash: "x", Status: "active", MaxConnections: 1, LangPreference: "en", Kind: "line", AdultMode: "allow"}, nil)
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _, _ = s.pool.Exec(context.Background(), `DELETE FROM users WHERE id = $1`, u.ID) })
	return u
}

// Refusals are counts per hour: the same key adds up, the lists sum the
// hours, and the filters find a reason, an address, a line and a network.
func TestRefusals(t *testing.T) {
	s, ctx := refusalStore(t)
	const net = "198.18.77." // addresses of this test only
	clean := func() { _, _ = s.pool.Exec(context.Background(), `DELETE FROM refusals WHERE ip LIKE $1 || '%'`, net) }
	clean()
	t.Cleanup(clean)
	u := testLine(t, s, "refusals-line-a")
	now := time.Now().UTC()
	hour := now.Truncate(time.Hour)
	add := func(rows ...Refusal) {
		t.Helper()
		if err := s.AddRefusals(ctx, rows); err != nil {
			t.Fatal(err)
		}
	}
	add(Refusal{Hour: hour, Reason: "wrong_password", Line: u.ID, IP: net + "1", ASN: 64500, Country: "DE", Hits: 3, Last: now.Add(-time.Minute)},
		Refusal{Hour: hour, Reason: "unknown_line", IP: net + "2", ASN: 64501, Country: "FR", Hits: 40, Last: now.Add(-30 * time.Second)})
	add(Refusal{Hour: hour, Reason: "wrong_password", Line: u.ID, IP: net + "1", Hits: 2, Last: now}, // the same hour: added up, the network stays
		Refusal{Hour: hour.Add(-2 * time.Hour), Reason: "wrong_password", Line: u.ID, IP: net + "1", ASN: 64500, Country: "DE", Hits: 5, Last: now.Add(-2 * time.Hour)},
		Refusal{Hour: hour.Add(-50 * time.Hour), Reason: "expired", Line: u.ID, IP: net + "3", ASN: 64500, Hits: 7, Last: now.Add(-50 * time.Hour)})
	if keys, err := s.RefusalHourKeys(ctx, hour); err != nil || len(keys) < 2 {
		t.Errorf("rows of the hour: %d %v", len(keys), err)
	}

	day := RefusalFilter{Since: now.Add(-24 * time.Hour), Text: net}
	list, err := s.Refusals(ctx, day, 50)
	if err != nil || len(list) != 3 {
		t.Fatalf("a day: %+v %v", list, err)
	}
	// the latest hour first, in it the latest refusal
	if r := list[0]; r.Hits != 5 || r.ASN != 64500 || r.Country != "DE" || r.Username != u.Username || !r.Last.Equal(now.Truncate(time.Microsecond)) || !r.Hour.Equal(hour) {
		t.Errorf("the same hour added up: %+v", r)
	}
	if r := list[1]; r.Reason != "unknown_line" || r.Hits != 40 || r.Username != "" || r.Line != 0 {
		t.Errorf("without a line: %+v", r)
	}
	if r := list[2]; r.Hits != 5 || !r.Hour.Equal(hour.Add(-2*time.Hour)) {
		t.Errorf("an earlier hour: %+v", r)
	}
	if short, err := s.Refusals(ctx, day, 2); err != nil || len(short) != 2 || short[1].Reason != "unknown_line" {
		t.Errorf("the newest two: %+v %v", short, err)
	}
	reasons, err := s.RefusalReasons(ctx, RefusalFilter{Since: day.Since, Text: net, Reason: "expired"})
	if err != nil || reasons["wrong_password"] != 10 || reasons["unknown_line"] != 40 || len(reasons) != 2 {
		t.Errorf("reasons of a day (its reason filter does not count): %v %v", reasons, err)
	}
	for name, c := range map[string]struct {
		f    RefusalFilter
		want int
	}{
		"30 days":          {RefusalFilter{Since: now.AddDate(0, 0, -30), Text: net}, 4},
		"a reason":         {RefusalFilter{Since: now.AddDate(0, 0, -30), Text: net, Reason: "expired"}, 1},
		"an address":       {RefusalFilter{Since: day.Since, Text: net + "2"}, 1},
		"a user name":      {RefusalFilter{Since: day.Since, Text: "FUSALS-LINE-A"}, 2},
		"a network":        {RefusalFilter{Since: now.AddDate(0, 0, -30), Text: "as64500"}, 3},
		"no wildcards":     {RefusalFilter{Since: day.Since, Text: "198.18.77._"}, 0},
		"nothing that old": {RefusalFilter{Since: now.Add(time.Hour), Text: net}, 0},
	} {
		if got, err := s.Refusals(ctx, c.f, 50); err != nil || len(got) != c.want {
			t.Errorf("%s: %d rows, want %d (%v)", name, len(got), c.want, err)
		}
	}
	ips, err := s.RefusalTopIPs(ctx, day, 10)
	if err != nil || len(ips) != 2 || ips[0].IP != net+"2" || ips[0].Hits != 40 || ips[1].Hits != 10 {
		t.Errorf("top addresses: %+v %v", ips, err)
	}
	nets, err := s.RefusalTopNetworks(ctx, RefusalFilter{Since: now.AddDate(0, 0, -30), Text: net}, 10)
	if err != nil || len(nets) != 2 || nets[0].ASN != 64501 || nets[1].ASN != 64500 || nets[1].Hits != 17 {
		t.Errorf("top networks: %+v %v", nets, err)
	}
	by, err := s.RefusalsByNetwork(ctx, now.AddDate(0, 0, -30))
	if err != nil || by[64500] < 17 || by[64501] < 40 {
		t.Errorf("by network: %v %v", by, err)
	}

	// the retention takes whole hours
	var table LogTable
	for _, x := range LogTables {
		if x.Key == "refusals" {
			table = x
		}
	}
	if _, err := s.PruneLog(ctx, table, now.Add(-48*time.Hour)); err != nil {
		t.Fatal(err)
	}
	if got, _ := s.Refusals(ctx, RefusalFilter{Since: now.AddDate(0, 0, -30), Text: net}, 50); len(got) != 3 {
		t.Errorf("after the cleanup: %d rows", len(got))
	}
}

// The networks of the IP history, the lines a country rule would have
// refused, and the networks filled in for rows from before they were kept.
func TestLineNetworksAndCountryRule(t *testing.T) {
	s, ctx := refusalStore(t)
	a, b, c := testLine(t, s, "netline-a"), testLine(t, s, "netline-b"), testLine(t, s, "netline-c")
	if _, err := s.pool.Exec(ctx, `UPDATE users SET allowed_countries = '{XB}' WHERE id = $1`, c.ID); err != nil {
		t.Fatal(err)
	}
	asn := func(n int64) *int64 { return &n }
	since := time.Now().Add(-time.Hour)
	_, activeBefore, err := s.CountryRuleWouldRefuse(ctx, since, CountryRule{Block: true, Countries: []string{"XA"}})
	if err != nil {
		t.Fatal(err)
	}
	// XA, XB: countries of this test only; 4200000001…: networks of this test only
	const n1, n2 = 4200000001, 4200000002
	for _, x := range []struct {
		u       *User
		ip, cc  string
		network *int64
	}{
		{a, "198.18.78.1", "XA", asn(n1)}, {a, "198.18.78.2", "XA", asn(n1)}, {a, "198.18.78.3", "XB", asn(n2)},
		{b, "198.18.78.4", "XA", asn(n1)}, {b, "198.18.78.5", "", nil},
		{c, "198.18.78.6", "XA", asn(n2)},
	} {
		if err := s.TouchLineIP(ctx, x.u.ID, x.ip, x.cc, "", x.network); err != nil {
			t.Fatal(err)
		}
	}
	nets, err := s.LineNetworks(ctx, since, 100000)
	if err != nil {
		t.Fatal(err)
	}
	lines := map[int64]int{}
	for _, n := range nets {
		lines[n.ASN] = n.Lines
	}
	if lines[n1] != 2 || lines[n2] != 2 {
		t.Errorf("lines per network: %d and %d, want 2 and 2", lines[n1], lines[n2])
	}

	would := func(name string, rule CountryRule, want int) {
		t.Helper()
		refused, active, err := s.CountryRuleWouldRefuse(ctx, since, rule)
		if err != nil {
			t.Fatalf("%s: %v", name, err)
		}
		if rule.Block && refused != want { // the counts of "allow only" hold other tests' lines too
			t.Errorf("%s: %d lines refused, want %d", name, refused, want)
		}
		if !rule.Block && refused < want {
			t.Errorf("%s: %d lines refused, want at least %d", name, refused, want)
		}
		if active != activeBefore+3 {
			t.Errorf("%s: %d active lines, want %d", name, active, activeBefore+3)
		}
	}
	// line c has countries of its own: the panel's rule does not count for it
	would("block XA", CountryRule{Block: true, Countries: []string{"XA"}}, 2)
	would("block XB", CountryRule{Block: true, Countries: []string{"XB"}}, 1)
	would("block XC", CountryRule{Block: true, Countries: []string{"XC"}}, 0)
	would("allow only XB", CountryRule{Countries: []string{"XB"}}, 2)
	would("never block a network", CountryRule{Block: true, Countries: []string{"XA"}, AllowASNs: []int64{n1}}, 0)
	would("never block an address", CountryRule{Block: true, Countries: []string{"XA"}, AllowIPs: []string{"198.18.78.4"}}, 1)
	would("never block a range", CountryRule{Block: true, Countries: []string{"XA"}, AllowIPs: []string{"198.18.78.0/30"}}, 1)

	// the row without a network is found and filled, once
	// … but only when it was seen in the time asked for: an old row stays untouched
	if _, err := s.pool.Exec(ctx, `INSERT INTO line_ips (user_id, ip, first_seen, last_seen) VALUES ($1, '198.18.78.6', now() - interval '90 days', now() - interval '60 days')`, b.ID); err != nil {
		t.Fatal(err)
	}
	var found []LineIPKey
	since = time.Now().AddDate(0, 0, -30)
	for range 100000 {
		keys, next, err := s.LineIPsWithoutNetwork(ctx, since, 500)
		if err != nil {
			t.Fatal(err)
		}
		if len(keys) == 0 {
			break
		}
		asns := make([]int64, len(keys))
		for i, k := range keys {
			if k.UserID == b.ID {
				found = append(found, k)
				asns[i] = n2
			}
		}
		// rows of other tests get 0 (unknown), as a lookup without a result would
		if n, err := s.SetLineIPNetworks(ctx, keys, asns); err != nil || n == 0 {
			t.Fatalf("fill: %d %v", n, err)
		}
		since = next
	}
	if len(found) != 1 || found[0].IP != "198.18.78.5" {
		t.Fatalf("rows without a network: %+v", found)
	}
	if n, err := s.SetLineIPNetworks(ctx, found, []int64{1}); err != nil || n != 0 { // filled rows are not written again
		t.Errorf("a second fill: %d %v", n, err)
	}
	var old *int64
	if err := s.pool.QueryRow(ctx, `SELECT asn FROM line_ips WHERE user_id = $1 AND ip = '198.18.78.6'`, b.ID).Scan(&old); err != nil || old != nil {
		t.Errorf("the old row was written: %v %v", old, err)
	}
	if err := s.TouchLineIP(ctx, b.ID, "198.18.78.5", "", "", nil); err != nil { // seen again without a lookup: the network stays
		t.Fatal(err)
	}
	var got *int64
	if err := s.pool.QueryRow(ctx, `SELECT asn FROM line_ips WHERE user_id = $1 AND ip = '198.18.78.5'`, b.ID).Scan(&got); err != nil || got == nil || *got != n2 {
		t.Errorf("network after the fill: %v %v", got, err)
	}
}
