// Package emailblock refuses throwaway e-mail addresses: lists of their
// domains synced daily from their sources (plain text, one domain a line),
// the owner's own rules (block a domain, or allow it over every list), a
// small built-in list that always applies, and a check of the mail servers.
// Refused attempts are kept (domain and reason only) for the owner to see.
//
// Every panel runs one for its shop's free trial, in its own database (tables
// disposable_domains, email_rules, email_blocks). A sync is careful: an unchanged list is not
// fetched again (ETag), a list that shrank to less than half is refused (a
// broken download must not open the door) and the big mailbox providers are
// never taken from a list.
package emailblock

import (
	"bufio"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"regexp"
	"strings"
	"sync/atomic"
	"time"

	"github.com/jackc/pgx/v5"
	"github.com/jackc/pgx/v5/pgxpool"
)

// Source is a list to sync.
type Source struct {
	Name    string `json:"name"`
	URL     string `json:"url"`
	Enabled bool   `json:"enabled"`
}

// SourceState: how a source's last sync went.
type SourceState struct {
	Count     int        `json:"count"`
	ETag      string     `json:"etag,omitempty"`
	CheckedAt *time.Time `json:"checked_at,omitempty"` // the last attempt
	ChangedAt *time.Time `json:"changed_at,omitempty"` // the last time the list changed
	Skipped   int        `json:"skipped,omitempty"`    // lines that were no domain, or a protected provider
	Error     string     `json:"error,omitempty"`
}

// DefaultSources: the list every installation starts with.
var DefaultSources = []Source{
	{Name: "disposable-email", URL: "https://raw.githubusercontent.com/eramitgupta/disposable-email/main/disposable_email.txt", Enabled: true},
}

const (
	sourcesKey = "email.sources"
	stateKey   = "email.sources_state"
)

// Settings keep the sources and their state (the panel's settings table).
type Settings interface {
	Setting(ctx context.Context, key, def string) (string, error)
	SetSetting(ctx context.Context, key, value string) error
}

// Guard is one installation's blocking.
type Guard struct {
	pool    *pgxpool.Pool
	set     Settings
	onError func(source, err string) // a failed sync (logged by the owner of the guard)
	lists   atomic.Pointer[lists]
	syncing atomic.Bool
}

type lists struct {
	domains map[string]string // domain → its source (one of them)
	rules   map[string]string // domain → "block" | "allow"
}

func New(pool *pgxpool.Pool, set Settings, onError func(source, err string)) *Guard {
	if onError == nil {
		onError = func(string, string) {}
	}
	return &Guard{pool: pool, set: set, onError: onError}
}

var builtin = func() map[string]string {
	m := map[string]string{}
	for _, d := range strings.Fields(builtinList) {
		m[d] = "builtin"
	}
	return m
}()

// protected: the big mailbox providers – never taken from a list.
var protected = map[string]bool{}

func init() {
	for _, d := range strings.Fields(`gmail.com googlemail.com outlook.com outlook.de outlook.fr outlook.es hotmail.com hotmail.de hotmail.fr hotmail.es
		hotmail.co.uk live.com live.de live.fr msn.com yahoo.com yahoo.de yahoo.fr yahoo.es yahoo.co.uk ymail.com rocketmail.com icloud.com me.com mac.com
		aol.com proton.me protonmail.com pm.me tutanota.com tuta.io gmx.de gmx.net gmx.com gmx.at gmx.ch web.de t-online.de freenet.de mail.com zoho.com
		yandex.com yandex.ru yandex.com.tr mail.ru bk.ru inbox.ru list.ru rambler.ru qq.com 163.com 126.com naver.com libero.it orange.fr laposte.net
		free.fr sfr.fr seznam.cz wp.pl o2.pl interia.pl onet.pl fastmail.com hey.com duck.com`) {
		protected[d] = true
	}
}

// IsProtected: a big mailbox provider (never taken from a list).
func IsProtected(domain string) bool { return protected[domain] }

var domainRe = regexp.MustCompile(`^[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?(\.[a-z0-9]([a-z0-9-]{0,61}[a-z0-9])?)+$`)

// ValidDomain: a domain name as the lists and rules hold them.
func ValidDomain(d string) bool { return domainRe.MatchString(d) }

// ---- the verdict ----

// Verdict of a domain: blocked (by a rule or a list) or not, and why.
type Verdict struct {
	Blocked bool   `json:"blocked"`
	Reason  string `json:"reason"`            // allow | rule | list | none
	Source  string `json:"source,omitempty"`  // the list (or "builtin")
	Matched string `json:"matched,omitempty"` // the name that matched (the domain or a parent)
}

func (g *Guard) current() *lists {
	if l := g.lists.Load(); l != nil {
		return l
	}
	return &lists{domains: map[string]string{}, rules: map[string]string{}}
}

// Lookup: a rule wins (allow over block, the nearest name first), then the
// lists and the built-in list; a domain matches with its parents.
func (g *Guard) Lookup(domain string) Verdict {
	domain = strings.TrimSuffix(strings.ToLower(strings.TrimSpace(domain)), ".")
	l := g.current()
	for d := domain; d != ""; d = parent(d) {
		switch l.rules[d] {
		case "allow":
			return Verdict{Reason: "allow", Matched: d}
		case "block":
			return Verdict{Blocked: true, Reason: "rule", Matched: d}
		}
	}
	for d := domain; d != ""; d = parent(d) {
		if src, ok := l.domains[d]; ok {
			return Verdict{Blocked: true, Reason: "list", Source: src, Matched: d}
		}
		if src, ok := builtin[d]; ok {
			return Verdict{Blocked: true, Reason: "list", Source: src, Matched: d}
		}
	}
	return Verdict{Reason: "none"}
}

func parent(d string) string {
	i := strings.IndexByte(d, '.')
	if i < 0 || !strings.Contains(d[i+1:], ".") {
		return "" // a bare TLD never matches
	}
	return d[i+1:]
}

// Refusal: why an address is refused.
type Refusal struct {
	Reason string // list | rule | mx | mx-list
	Detail string // the list and the matched name, or the mail server
	Domain string
	msg    string
}

func (r *Refusal) Error() string { return r.msg }

// MsgThrowaway is the refusal's text for a throwaway provider.
const MsgThrowaway = "throwaway e-mail addresses cannot be used – please use your real address"

// Check refuses throwaway providers and domains that cannot receive mail
// (also a throwaway provider behind a domain of its own: its mail servers).
func (g *Guard) Check(ctx context.Context, email string) error {
	at := strings.LastIndexByte(email, '@')
	if at < 1 || at == len(email)-1 {
		return errors.New("a valid e-mail address is needed")
	}
	domain := strings.ToLower(email[at+1:])
	v := g.Lookup(domain)
	if v.Blocked {
		return &Refusal{Reason: v.Reason, Detail: strings.TrimSpace(v.Source + " " + v.Matched), Domain: domain, msg: MsgThrowaway}
	}
	if v.Reason == "allow" { // the owner vouched for it
		return nil
	}
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	mx, err := net.DefaultResolver.LookupMX(ctx, domain)
	if err != nil || len(mx) == 0 || (len(mx) == 1 && (mx[0].Host == "." || mx[0].Host == "")) {
		var dnsErr *net.DNSError
		if errors.As(err, &dnsErr) && dnsErr.IsTimeout {
			return nil // a slow resolver is not the customer's fault
		}
		return &Refusal{Reason: "mx", Domain: domain, msg: "this e-mail domain cannot receive e-mail"}
	}
	for _, m := range mx {
		host := strings.TrimSuffix(strings.ToLower(m.Host), ".")
		if g.Lookup(host).Blocked {
			return &Refusal{Reason: "mx-list", Detail: host, Domain: domain, msg: MsgThrowaway}
		}
	}
	return nil
}

// MX: the mail servers of a domain (for the owner's check).
func MX(ctx context.Context, domain string) []string {
	ctx, cancel := context.WithTimeout(ctx, 4*time.Second)
	defer cancel()
	out := []string{}
	if mx, err := net.DefaultResolver.LookupMX(ctx, domain); err == nil {
		for _, m := range mx {
			out = append(out, strings.TrimSuffix(m.Host, "."))
		}
	}
	return out
}

// Note keeps a refused attempt (domain and reason only); where: signup, trial, shop …
func (g *Guard) Note(ctx context.Context, err error, where string) {
	var r *Refusal
	if !errors.As(err, &r) {
		return
	}
	_, _ = g.pool.Exec(ctx, `INSERT INTO email_blocks (domain, reason, detail, context) VALUES ($1, $2, $3, $4)`, r.Domain, r.Reason, r.Detail, where)
}

// ---- the lists ----

func (g *Guard) setting(ctx context.Context, key string) string {
	v, _ := g.set.Setting(ctx, key, "")
	return v
}

// Sources: the lists to sync.
func (g *Guard) Sources(ctx context.Context) []Source {
	out, _ := g.sources(ctx)
	return out
}

func (g *Guard) sources(ctx context.Context) ([]Source, error) {
	var out []Source
	v, err := g.set.Setting(ctx, sourcesKey, "")
	if err == nil && v != "" && json.Unmarshal([]byte(v), &out) == nil {
		return out, nil
	}
	return DefaultSources, err
}

// States: how each source's last sync went.
func (g *Guard) States(ctx context.Context) map[string]SourceState {
	out := map[string]SourceState{}
	_ = json.Unmarshal([]byte(g.setting(ctx, stateKey)), &out)
	return out
}

// SetSources replaces the lists; a removed one takes its domains with it.
func (g *Guard) SetSources(ctx context.Context, in []Source) error {
	names := map[string]bool{}
	for i, src := range in {
		in[i].Name = strings.TrimSpace(src.Name)
		if in[i].Name == "" || len(in[i].Name) > 40 || names[in[i].Name] || !strings.HasPrefix(src.URL, "https://") || len(src.URL) > 500 {
			return errors.New("each list: a unique name and an https:// address")
		}
		names[in[i].Name] = true
	}
	before, err := g.sources(ctx)
	if err != nil {
		return err
	}
	b, _ := json.Marshal(in)
	if err := g.set.SetSetting(ctx, sourcesKey, string(b)); err != nil {
		return err
	}
	if err := g.saveStates(ctx, g.States(ctx), before, in); err != nil {
		return err
	}
	return g.Load(ctx)
}

// saveStates keeps the states of the lists that are still as they were
// (synced: when the states were made). A list removed or with a new address
// starts afresh: what it had must neither count as unchanged (ETag) nor as
// its size before. A removed one takes its domains with it.
func (g *Guard) saveStates(ctx context.Context, states map[string]SourceState, synced, now []Source) error {
	urls := map[string]string{}
	keep := make([]string, 0, len(now))
	for _, src := range now {
		urls[src.Name] = src.URL
		keep = append(keep, src.Name)
	}
	for _, src := range synced {
		if u, ok := urls[src.Name]; !ok || u != src.URL {
			delete(states, src.Name)
		}
	}
	for name := range states {
		if _, ok := urls[name]; !ok {
			delete(states, name)
		}
	}
	if _, err := g.pool.Exec(ctx, `DELETE FROM disposable_domains WHERE NOT (source = ANY($1))`, keep); err != nil {
		return err
	}
	b, _ := json.Marshal(states)
	return g.set.SetSetting(ctx, stateKey, string(b))
}

// Load reads the synced domains and the rules into memory.
func (g *Guard) Load(ctx context.Context) error {
	l := &lists{domains: make(map[string]string, 150_000), rules: map[string]string{}}
	rows, err := g.pool.Query(ctx, `SELECT domain, min(source) FROM disposable_domains GROUP BY domain`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d, src string
		if rows.Scan(&d, &src) == nil {
			l.domains[d] = src
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil { // cut off: the list in use stays
		return err
	}
	rows, err = g.pool.Query(ctx, `SELECT domain, kind FROM email_rules`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var d, k string
		if rows.Scan(&d, &k) == nil {
			l.rules[d] = k
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	g.lists.Store(l)
	return nil
}

// Syncing: a sync runs now.
func (g *Guard) Syncing() bool { return g.syncing.Load() }

// Sync fetches every enabled source (force: also when synced within a day).
func (g *Guard) Sync(ctx context.Context, force bool) {
	if !g.syncing.CompareAndSwap(false, true) {
		return
	}
	defer g.syncing.Store(false)
	states := g.States(ctx)
	changed := false
	sources, err := g.sources(ctx)
	if err != nil {
		return
	}
	for _, src := range sources {
		if !src.Enabled {
			continue
		}
		st := states[src.Name]
		if !force && st.CheckedAt != nil && time.Since(*st.CheckedAt) < 23*time.Hour {
			continue
		}
		now := time.Now()
		st.CheckedAt = &now
		n, skipped, etag, err := g.syncSource(ctx, src, st)
		switch {
		case err != nil:
			st.Error = err.Error()
			g.onError(src.Name, err.Error())
		case n < 0: // unchanged (304)
			st.Error = ""
		default:
			st.Count, st.Skipped, st.ETag, st.Error, st.ChangedAt = n, skipped, etag, "", &now
			changed = true
		}
		states[src.Name] = st
	}
	if now, err := g.sources(ctx); err == nil { // the lists may have been changed meanwhile
		_ = g.saveStates(ctx, states, sources, now)
	}
	if changed {
		_ = g.Load(ctx)
	}
}

// syncSource: the list's domains replace the source's in the table. n < 0: unchanged.
func (g *Guard) syncSource(ctx context.Context, src Source, st SourceState) (n, skipped int, etag string, err error) {
	ctx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, src.URL, nil)
	if err != nil {
		return 0, 0, "", err
	}
	req.Header.Set("User-Agent", "iptvos (+https://iptv-os.com)")
	if st.ETag != "" && st.Count > 0 {
		req.Header.Set("If-None-Match", st.ETag)
	}
	res, err := http.DefaultClient.Do(req)
	if err != nil {
		return 0, 0, "", err
	}
	defer res.Body.Close()
	if res.StatusCode == http.StatusNotModified {
		return -1, 0, st.ETag, nil
	}
	if res.StatusCode != http.StatusOK {
		return 0, 0, "", fmt.Errorf("the list answered %s", res.Status)
	}
	list, skipped, err := ParseList(io.LimitReader(res.Body, 50<<20))
	if err != nil {
		return 0, 0, "", err
	}
	if len(list) < 100 || (st.Count > 0 && len(list) < st.Count/2) {
		return 0, 0, "", fmt.Errorf("refused: %d domains (was %d) – the list looks broken, the old one stays", len(list), st.Count)
	}
	tx, err := g.pool.Begin(ctx)
	if err != nil {
		return 0, 0, "", err
	}
	defer func() { _ = tx.Rollback(ctx) }()
	if _, err := tx.Exec(ctx, `CREATE TEMP TABLE dispo_new (domain TEXT PRIMARY KEY) ON COMMIT DROP`); err != nil {
		return 0, 0, "", err
	}
	rows := make([][]any, len(list))
	for i, d := range list {
		rows[i] = []any{d}
	}
	if _, err := tx.CopyFrom(ctx, pgx.Identifier{"dispo_new"}, []string{"domain"}, pgx.CopyFromRows(rows)); err != nil {
		return 0, 0, "", err
	}
	if _, err := tx.Exec(ctx, `DELETE FROM disposable_domains d WHERE d.source = $1 AND NOT EXISTS (SELECT 1 FROM dispo_new n WHERE n.domain = d.domain)`, src.Name); err != nil {
		return 0, 0, "", err
	}
	if _, err := tx.Exec(ctx, `INSERT INTO disposable_domains (domain, source) SELECT domain, $1 FROM dispo_new ON CONFLICT DO NOTHING`, src.Name); err != nil {
		return 0, 0, "", err
	}
	if err := tx.Commit(ctx); err != nil {
		return 0, 0, "", err
	}
	return len(list), skipped, res.Header.Get("ETag"), nil
}

// ParseList: one domain a line (comments and blanks ignored), lower case,
// each once; lines that are no domain and the protected providers count as
// skipped.
func ParseList(r io.Reader) (list []string, skipped int, err error) {
	seen := map[string]bool{}
	sc := bufio.NewScanner(r)
	sc.Buffer(make([]byte, 64<<10), 64<<10)
	for sc.Scan() {
		d := strings.TrimSuffix(strings.ToLower(strings.TrimSpace(sc.Text())), ".")
		if d == "" || strings.HasPrefix(d, "#") || strings.HasPrefix(d, "//") {
			continue
		}
		if !domainRe.MatchString(d) || protected[d] || seen[d] {
			skipped++
			continue
		}
		seen[d] = true
		list = append(list, d)
	}
	return list, skipped, sc.Err()
}

// ---- the owner's view ----

// Rule is an own rule.
type Rule struct {
	Domain    string    `json:"domain"`
	Kind      string    `json:"kind"` // block | allow
	Note      string    `json:"note"`
	By        string    `json:"by"`
	CreatedAt time.Time `json:"created_at"`
}

// Blocked is a refused attempt.
type Blocked struct {
	Domain  string    `json:"domain"`
	Reason  string    `json:"reason"`
	Detail  string    `json:"detail"`
	Context string    `json:"context"`
	At      time.Time `json:"at"`
}

// Top is a domain refused most often.
type Top struct {
	Domain string `json:"domain"`
	N      int    `json:"n"`
}

// ListedSource: a source with its state.
type ListedSource struct {
	Source
	SourceState
}

// Overview: everything the owner's page shows.
type Overview struct {
	Total   int            `json:"total"`   // domains in memory (lists + built-in)
	Builtin int            `json:"builtin"` // of the built-in list
	Syncing bool           `json:"syncing"`
	Sources []ListedSource `json:"sources"`
	Rules   []Rule         `json:"rules"`
	Recent  []Blocked      `json:"recent"`
	Top     []Top          `json:"top"`     // the most refused domains, 30 days
	Refused int            `json:"refused"` // refused attempts, 30 days
}

func (g *Guard) Overview(ctx context.Context) Overview {
	out := Overview{Sources: []ListedSource{}, Rules: []Rule{}, Recent: []Blocked{}, Top: []Top{}, Builtin: len(builtin), Syncing: g.Syncing()}
	l := g.current()
	out.Total = len(l.domains)
	for d := range builtin {
		if _, ok := l.domains[d]; !ok {
			out.Total++
		}
	}
	states := g.States(ctx)
	for _, src := range g.Sources(ctx) {
		out.Sources = append(out.Sources, ListedSource{src, states[src.Name]})
	}
	if rows, err := g.pool.Query(ctx, `SELECT domain, kind, note, created_by, created_at FROM email_rules ORDER BY kind, domain`); err == nil {
		for rows.Next() {
			var x Rule
			if rows.Scan(&x.Domain, &x.Kind, &x.Note, &x.By, &x.CreatedAt) == nil {
				out.Rules = append(out.Rules, x)
			}
		}
		rows.Close()
	}
	if rows, err := g.pool.Query(ctx, `SELECT domain, reason, detail, context, at FROM email_blocks ORDER BY at DESC LIMIT 100`); err == nil {
		for rows.Next() {
			var x Blocked
			if rows.Scan(&x.Domain, &x.Reason, &x.Detail, &x.Context, &x.At) == nil {
				out.Recent = append(out.Recent, x)
			}
		}
		rows.Close()
	}
	if rows, err := g.pool.Query(ctx, `SELECT domain, count(*) FROM email_blocks WHERE at > now() - interval '30 days' GROUP BY domain ORDER BY 2 DESC, 1 LIMIT 10`); err == nil {
		for rows.Next() {
			var x Top
			if rows.Scan(&x.Domain, &x.N) == nil {
				out.Top = append(out.Top, x)
			}
		}
		rows.Close()
	}
	_ = g.pool.QueryRow(ctx, `SELECT count(*) FROM email_blocks WHERE at > now() - interval '30 days'`).Scan(&out.Refused)
	return out
}

// SetRule adds or changes an own rule.
func (g *Guard) SetRule(ctx context.Context, domain, kind, note, by string) error {
	d := strings.ToLower(strings.TrimSpace(strings.TrimPrefix(strings.TrimSpace(domain), "@")))
	if !domainRe.MatchString(d) || (kind != "block" && kind != "allow") || len(note) > 200 {
		return errors.New("a domain, block or allow, and a short note")
	}
	if _, err := g.pool.Exec(ctx, `INSERT INTO email_rules (domain, kind, note, created_by) VALUES ($1, $2, $3, $4)
		ON CONFLICT (domain) DO UPDATE SET kind = EXCLUDED.kind, note = EXCLUDED.note, created_by = EXCLUDED.created_by, created_at = now()`,
		d, kind, strings.TrimSpace(note), by); err != nil {
		return err
	}
	return g.Load(ctx)
}

// DeleteRule removes an own rule.
func (g *Guard) DeleteRule(ctx context.Context, domain string) error {
	if _, err := g.pool.Exec(ctx, `DELETE FROM email_rules WHERE domain = $1`, strings.ToLower(domain)); err != nil {
		return err
	}
	return g.Load(ctx)
}

// Prune drops refusals older than 90 days.
func (g *Guard) Prune(ctx context.Context) {
	_, _ = g.pool.Exec(ctx, `DELETE FROM email_blocks WHERE at < now() - interval '90 days'`)
}

// ---- one person, however the address is written ----

// NormEmail: lower case, no +tag, and for Gmail without the dots (which
// Gmail ignores) on gmail.com.
func NormEmail(email string) string {
	email = strings.ToLower(strings.TrimSpace(email))
	local, domain, ok := strings.Cut(email, "@")
	if !ok {
		return email
	}
	local, _, _ = strings.Cut(local, "+")
	if domain == "gmail.com" || domain == "googlemail.com" {
		return strings.ReplaceAll(local, ".", "") + "@gmail.com"
	}
	return local + "@" + domain
}

// NormEmailSQL: NormEmail of a column in SQL.
func NormEmailSQL(col string) string {
	return `(CASE WHEN split_part(lower(` + col + `), '@', 2) IN ('gmail.com', 'googlemail.com')
	THEN replace(split_part(split_part(lower(` + col + `), '@', 1), '+', 1), '.', '') || '@gmail.com'
	ELSE split_part(split_part(lower(` + col + `), '@', 1), '+', 1) || '@' || split_part(lower(` + col + `), '@', 2) END)`
}

// ---- a panel's switches ----

// Config: whether the guard refuses at all.
type Config struct {
	Enabled bool `json:"enabled"`
}

const configKey = "email.guard"

// Config: on until the owner says otherwise.
func (g *Guard) Config(ctx context.Context) Config {
	c := Config{Enabled: true}
	_ = json.Unmarshal([]byte(g.setting(ctx, configKey)), &c)
	return c
}

func (g *Guard) SetConfig(ctx context.Context, c Config) error {
	b, _ := json.Marshal(c)
	return g.set.SetSetting(ctx, configKey, string(b))
}
