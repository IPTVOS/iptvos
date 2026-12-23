package backup

import (
	"slices"
	"strings"
	"testing"
)

func TestPGEnv(t *testing.T) {
	t.Setenv("PGHOST", "inherited.invalid")
	t.Setenv("PGPORT", "4321")
	t.Setenv("PGSERVICE", "inherited")
	for _, tc := range []struct {
		name, url, host, port string
	}{
		{"socket", "postgres://postgres@/db?host=%2Ftmp%2Fpg%20test&port=5433", "/tmp/pg test", "5433"},
		{"socket overrides host", "postgresql://postgres@localhost:5432/db?host=/tmp/pg&port=5434", "/tmp/pg", "5434"},
		{"tcp", "postgres://postgres@127.0.0.1:5432/db", "127.0.0.1", "5432"},
		{"ipv6", "postgres://postgres@[::1]/db", "::1", ""},
	} {
		t.Run(tc.name, func(t *testing.T) {
			sep := "?"
			if strings.Contains(tc.url, "?") {
				sep = "&"
			}
			env, err := pgEnv(tc.url + sep + "sslmode=disable")
			if err != nil {
				t.Fatal(err)
			}
			want := []string{"PGHOST=" + tc.host, "PGDATABASE=db", "PGUSER=postgres", "PGSSLMODE=disable"}
			if tc.port != "" {
				want = append(want, "PGPORT="+tc.port)
			}
			for _, entry := range env {
				if !strings.HasPrefix(entry, "PG") {
					continue
				}
				i := slices.Index(want, entry)
				if i < 0 {
					t.Fatalf("unexpected PostgreSQL variable %q", strings.SplitN(entry, "=", 2)[0])
				}
				want = slices.Delete(want, i, i+1)
			}
			if len(want) != 0 {
				t.Fatalf("missing variables: %v", want)
			}
		})
	}
	if _, err := pgEnv("postgres://localhost/db?host=%zz"); err == nil {
		t.Fatal("invalid socket path must not silently fall back to localhost")
	}
}
