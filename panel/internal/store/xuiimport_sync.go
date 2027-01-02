package store

import (
	"context"
	"encoding/json"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// A later run of an XUI import (the last one usually on the day the DNS
// moves) brings the lines and resellers up to date. xui_import_map.state
// keeps the XUI values the last run saw; a value changes here only when XUI
// changed it since, so what the operator changed here meanwhile stays.
// A line imported without a state (before states were kept; never released)
// takes XUI's values where they differ; a reseller without one is left
// alone, as it may be an account that was here before. Nothing is deleted:
// a line XUI no longer has is only reported (linesGone).

// xuiLineState: what a line looked like in XUI at the last run.
type xuiLineState struct {
	PasswordEnc    string     `json:"password_enc"` // sealed, as users.password_enc
	ExpDate        *time.Time `json:"exp_date"`
	Status         string     `json:"status"`
	MaxConnections int        `json:"max_connections"`
	Trial          bool       `json:"trial"`
	Bouquets       []int      `json:"bouquets"` // XUI ids, those imported only
	Package        int        `json:"package"`  // XUI id; -1: not imported
}

// lineState is what a run keeps of a line. Bouquets and the package count as
// seen only when they are imported: one imported later is taken then.
func (w *xuiWriter) lineState(l XUILine) string {
	bqs := w.importedBouquets(l.Bouquets)
	pkg := l.PackageXUIID
	if _, ok := w.linePackage(l); !ok {
		pkg = -1
	}
	b, _ := json.Marshal(xuiLineState{PasswordEnc: l.PasswordEnc, ExpDate: l.ExpDate, Status: l.Status,
		MaxConnections: l.MaxConnections, Trial: l.Trial, Bouquets: bqs, Package: pkg})
	return string(b)
}

// importedBouquets: the XUI bouquet ids imported here, in order.
func (w *xuiWriter) importedBouquets(xui []int) []int {
	var out []int
	for _, x := range xui {
		if _, ok := w.local(XUIKindBouquet, int64(x)); ok {
			out = append(out, x)
		}
	}
	return out
}

// xuiResellerState: a reseller at the last run. Matched: an account that was
// here already; its credits are not XUI's to change. Tenths: Credits keeps
// XUI's tenths; a state without it was saved before credits had a decimal
// place (migration 0216) and holds XUI's balance rounded to whole credits.
type xuiResellerState struct {
	Credits credit.Amount `json:"credits"`
	Enabled bool          `json:"enabled"`
	Matched bool          `json:"matched,omitempty"`
	Tenths  bool          `json:"tenths,omitempty"`
}

func resellerState(r XUIReseller, matched bool) string {
	b, _ := json.Marshal(xuiResellerState{Credits: r.Credits, Enabled: r.Enabled, Matched: matched, Tenths: true})
	return string(b)
}

// keepState records the XUI values of records in xui_import_map (after keep).
func (w *xuiWriter) keepState(ctx context.Context, kind string, xids []int64, states []string) error {
	if len(xids) == 0 {
		return nil
	}
	_, err := w.tx.Exec(ctx, `
		UPDATE xui_import_map m SET state = u.s::jsonb
		  FROM unnest($3::bigint[], $4::text[]) AS u(x, s)
		 WHERE m.source = $1 AND m.kind = $2 AND m.xui_id = u.x`,
		w.c.Source, kind, xids, states)
	return err
}

type syncLine struct {
	l  XUILine
	id int64
}

// syncLines brings lines an earlier run imported up to date: password,
// expiry, status, connections, trial, bouquets and package.
func (w *xuiWriter) syncLines(ctx context.Context, known []syncLine) error {
	const sec = "lines"
	if len(known) == 0 {
		return nil
	}
	ids := make([]int64, len(known))
	for i, k := range known {
		ids[i] = k.id
	}
	type current struct {
		passEnc  *string
		exp      *time.Time
		status   string
		maxConn  int
		trial    bool
		pkg      *int
		bouquets []int32
	}
	cur := make(map[int64]current, len(known))
	rows, err := w.tx.Query(ctx, `
		SELECT u.id, u.password_enc, u.exp_date, u.status, u.max_connections, u.is_trial, u.package_id,
		       COALESCE((SELECT array_agg(b.bouquet_id ORDER BY b.bouquet_id) FROM user_bouquets b WHERE b.user_id = u.id), '{}')
		  FROM users u WHERE u.id = ANY($1)`, ids)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var c current
		if err := rows.Scan(&id, &c.passEnc, &c.exp, &c.status, &c.maxConn, &c.trial, &c.pkg, &c.bouquets); err != nil {
			rows.Close()
			return err
		}
		cur[id] = c
	}
	rows.Close()
	open := func(sealed string) (string, bool) {
		if sealed == "" || w.c.OpenPassword == nil {
			return "", false
		}
		p, err := w.c.OpenPassword(sealed)
		return p, err == nil
	}

	type change struct {
		k       syncLine
		fields  []string
		pass    bool
		exp     bool
		status  *string
		maxConn *int
		trial   *bool
		pkg     bool
		pkgID   *int
		bqs     []int32
		hash    string
	}
	var todo []change
	var xids []int64
	var states []string
	for _, k := range known {
		l := k.l
		c, ok := cur[k.id]
		if !ok {
			continue // removed meanwhile (loadMap saw it); the next run creates it again
		}
		xids, states = append(xids, l.XUIID), append(states, w.lineState(l))
		var prev *xuiLineState
		if raw := w.state[XUIKindLine][l.XUIID]; raw != nil {
			var s xuiLineState
			if json.Unmarshal(raw, &s) == nil {
				prev = &s
			}
		}
		// a field changes when XUI changed it since the last run (or the last
		// run kept no state) and it differs here
		ch := change{k: k}
		if prev == nil || !samePass(open, prev.PasswordEnc, l) {
			if c.passEnc == nil || !samePass(open, *c.passEnc, l) {
				ch.pass, ch.fields = true, append(ch.fields, "password")
			}
		}
		if (prev == nil || !sameTime(prev.ExpDate, l.ExpDate)) && !sameTime(c.exp, l.ExpDate) {
			ch.exp, ch.fields = true, append(ch.fields, "expiry")
		}
		if (prev == nil || prev.Status != l.Status) && c.status != l.Status {
			ch.status, ch.fields = &l.Status, append(ch.fields, "status")
		}
		n := max(l.MaxConnections, 0)
		if l.Kind == "mag" {
			n = 1 // a box has one connection here (users_mag_one_connection)
		}
		if (prev == nil || prev.MaxConnections != l.MaxConnections) && c.maxConn != n {
			ch.maxConn, ch.fields = &n, append(ch.fields, "connections")
		}
		if (prev == nil || prev.Trial != l.Trial) && c.trial != l.Trial {
			ch.trial, ch.fields = &l.Trial, append(ch.fields, "trial")
		}
		if prev == nil || !slices.Equal(prev.Bouquets, w.importedBouquets(l.Bouquets)) {
			bqs, _ := w.bouquetIDs(l.Bouquets)
			sorted := slices.Clone(bqs)
			slices.Sort(sorted)
			// none imported: never no bouquets (that is every channel)
			if len(bqs) > 0 && !slices.Equal(sorted, c.bouquets) {
				ch.bqs, ch.fields = bqs, append(ch.fields, "bouquets")
			}
		}
		// a trial line takes the trial variant of the package
		if prev == nil || prev.Package != l.PackageXUIID || prev.Trial != l.Trial {
			if pid, ok := w.linePackage(l); ok {
				var want *int
				if pid > 0 {
					want = &pid
				}
				if deref(want) != deref(c.pkg) || (want == nil) != (c.pkg == nil) {
					ch.pkg, ch.pkgID, ch.fields = true, want, append(ch.fields, "package")
				}
			}
		}
		if len(ch.fields) == 0 {
			w.res.add(sec, "already", 1)
			continue
		}
		todo = append(todo, ch)
	}
	// only the new passwords are hashed
	var pw []int
	for i := range todo {
		if todo[i].pass {
			pw = append(pw, i)
		}
	}
	if err := w.hashLines(ctx, len(pw), func(i int) *string { return &todo[pw[i]].hash }, func(i int) string { return todo[pw[i]].k.l.Password }); err != nil {
		return err
	}
	for _, ch := range todo {
		l := ch.k.l
		var hash, enc *string
		if ch.pass && ch.hash != "" { // a dry run does not hash
			hash = &ch.hash
			if l.PasswordEnc != "" {
				enc = &l.PasswordEnc
			}
		}
		if ch.exp {
			// An end that comes with an import was not paid for here:
			// the line's add-ons keep the end they were paid to.
			if _, err := w.tx.Exec(ctx, `
				UPDATE line_addons la SET ends_at = u.exp_date FROM users u
				 WHERE la.user_id = $1 AND u.id = la.user_id AND la.ends_at IS NULL AND u.exp_date IS NOT NULL
				   AND u.exp_date IS DISTINCT FROM $2::timestamptz`, ch.k.id, l.ExpDate); err != nil {
				return err
			}
		}
		if _, err := w.tx.Exec(ctx, `
			UPDATE users SET
				password        = COALESCE($2, password),
				password_enc    = COALESCE($3, password_enc),
				exp_date        = CASE WHEN $4 THEN $5 ELSE exp_date END,
				status          = COALESCE($6, status),
				max_connections = COALESCE($7, max_connections),
				is_trial        = COALESCE($8, is_trial),
				package_id      = CASE WHEN $9 THEN $10 ELSE package_id END,
				updated_at      = now()
			 WHERE id = $1`,
			ch.k.id, hash, enc, ch.exp, l.ExpDate, ch.status, ch.maxConn, ch.trial, ch.pkg, ch.pkgID); err != nil {
			return mapErr(err)
		}
		if ch.bqs != nil {
			ids := make([]int, len(ch.bqs))
			for i, b := range ch.bqs {
				ids[i] = int(b)
			}
			if err := setUserBouquets(ctx, w.tx, ch.k.id, ids); err != nil {
				return err
			}
		}
		w.res.add(sec, "changed", 1)
		w.res.item(sec, "changed", l.XUIID, l.Username, strings.Join(ch.fields, ", "))
	}
	return w.keepState(ctx, XUIKindLine, xids, states)
}

// samePass: a sealed password is the line's (sealing is not repeatable:
// the same sealed text, or what it opens to).
func samePass(open func(string) (string, bool), sealed string, l XUILine) bool {
	if sealed != "" && sealed == l.PasswordEnc {
		return true
	}
	p, ok := open(sealed)
	return ok && p == l.Password
}

func sameTime(a, b *time.Time) bool {
	if a == nil || b == nil {
		return a == nil && b == nil
	}
	return a.Equal(*b)
}

// linesGone reports the lines an earlier run imported that the backup no
// longer has (deleted in XUI). They are not deleted here: the operator decides.
func (w *xuiWriter) linesGone(ctx context.Context) error {
	const sec = "lines"
	if !slices.Contains(w.c.Sections, sec) || len(w.mapped[XUIKindLine]) == 0 {
		return nil
	}
	// every line of the backup, also those that do not move now
	in := make(map[int64]bool, len(w.c.LineIDs)+len(w.c.Lines))
	for _, id := range w.c.LineIDs {
		in[id] = true
	}
	for _, l := range w.c.Lines {
		in[l.XUIID] = true
	}
	byLocal := map[int64]int64{}
	var ids []int64
	for xid, lid := range w.mapped[XUIKindLine] {
		if !in[xid] {
			byLocal[lid] = xid
			ids = append(ids, lid)
		}
	}
	if len(ids) == 0 {
		return nil
	}
	rows, err := w.tx.Query(ctx, `SELECT id, username FROM users WHERE id = ANY($1) ORDER BY id`, ids)
	if err != nil {
		return err
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var name string
		if err := rows.Scan(&id, &name); err != nil {
			return err
		}
		w.res.add(sec, "gone", 1)
		w.res.item(sec, "gone", byLocal[id], name, "")
	}
	return rows.Err()
}

// syncReseller brings a reseller an earlier run created up to date: the
// credits XUI added or took since (booked last, by w.credits) and whether it
// is enabled. It returns the state to keep.
func (w *xuiWriter) syncReseller(ctx context.Context, r XUIReseller, id int64, actor *int64) (string, error) {
	const sec = "resellers"
	raw := w.state[XUIKindReseller][int64(r.XUIID)]
	var prev xuiResellerState
	if raw == nil || json.Unmarshal(raw, &prev) != nil {
		// imported before states were kept (never released): it may be an
		// account that was here before, so it is left alone as one
		w.res.add(sec, "already", 1)
		return resellerState(r, true), nil
	}
	if prev.Matched {
		w.res.add(sec, "already", 1)
		return string(raw), nil
	}
	var fields []string
	d := r.Credits - prev.Credits
	if !prev.Tenths && prev.Credits%credit.One == 0 && d != 0 && d >= -credit.One/2 && d <= credit.One/2 {
		// saved before the decimal place: XUI's balance rounded to whole
		// credits. What rounds to it is the same balance, not a change of
		// ±0.x; the state takes XUI's tenths from this run on (no booking)
		d = 0
	}
	if d != 0 {
		reason := "topup"
		if d < 0 {
			reason = "adjust"
		}
		w.grants = append(w.grants, Booking{Account: id, Delta: d, Reason: reason, Note: "XUI import", ActorID: actor, System: SysIssue})
		fields = append(fields, "credits")
	}
	if r.Enabled != prev.Enabled {
		// written by w.credits, after the ledger lock (book's lock order: chain, then accounts)
		w.toggles = append(w.toggles, resellerToggle{id: id, disabled: !r.Enabled})
		fields = append(fields, "status")
	}
	if len(fields) == 0 {
		w.res.add(sec, "already", 1)
	} else {
		w.res.add(sec, "changed", 1)
		w.res.item(sec, "changed", int64(r.XUIID), r.Username, strings.Join(fields, ", "))
	}
	return resellerState(r, false), nil
}

// credits books the resellers' credits (the last step): those of the
// resellers created, and what XUI added or took since the last run. XUI
// taking more than the account has here takes what it has.
func (w *xuiWriter) credits(ctx context.Context) error {
	const sec = "resellers"
	if len(w.grants) == 0 && len(w.toggles) == 0 {
		return nil
	}
	// the chain lock first, as book takes it: then the accounts (no
	// deadlock with a booking meanwhile), and a balance stays as read
	if _, err := w.tx.Exec(ctx, `SELECT 1 FROM credit_chain FOR UPDATE`); err != nil {
		return err
	}
	for _, t := range w.toggles {
		if _, err := w.tx.Exec(ctx, `UPDATE admins SET disabled = $2 WHERE id = $1`, t.id, t.disabled); err != nil {
			return mapErr(err)
		}
	}
	for _, b := range w.grants {
		if b.Delta < 0 {
			var bal credit.Amount
			if err := w.tx.QueryRow(ctx, `SELECT credits FROM admins WHERE id = $1`, b.Account).Scan(&bal); err != nil {
				return err
			}
			b.Delta = -min(-b.Delta, max(bal, 0))
			if b.Delta == 0 {
				continue
			}
		}
		if _, err := book(ctx, w.tx, b); err != nil {
			return err
		}
		// the counts "credits" and "credits_taken" are in tenths (internal/credit; the page divides)
		if b.Delta > 0 {
			w.res.add(sec, "credits", int(b.Delta))
		} else {
			w.res.add(sec, "credits_taken", int(-b.Delta))
		}
	}
	return nil
}

// resellerToggle: XUI enabled or disabled a reseller since the last run.
type resellerToggle struct {
	id       int64
	disabled bool
}

// xuiReport is xui_imports.report.
type xuiReport struct {
	Counts   map[string]map[string]int `json:"counts"`
	Items    []XUIReportItem           `json:"items"`
	ItemsCut bool                      `json:"items_cut,omitempty"`
}

// XUIImportRun is an import run (not a dry run) and its report.
type XUIImportRun struct {
	ID        int                       `json:"id"`
	FileName  string                    `json:"file_name"`
	Sections  []string                  `json:"sections"`
	CreatedBy string                    `json:"created_by"`
	CreatedAt time.Time                 `json:"created_at"`
	Counts    map[string]map[string]int `json:"counts"`
	Items     []XUIReportItem           `json:"items,omitempty"`
	ItemsCut  bool                      `json:"items_cut,omitempty"`
}

// XUIImportRuns lists the latest import runs (without their items), newest first.
func (s *Store) XUIImportRuns(ctx context.Context, limit int) ([]XUIImportRun, error) {
	rows, err := s.pool.Query(ctx, `
		SELECT i.id, i.file_name, i.sections, COALESCE(a.username, ''), i.created_at,
		       CASE WHEN i.report ? 'items' THEN jsonb_build_object('counts', i.report->'counts') ELSE i.report END
		  FROM xui_imports i LEFT JOIN admins a ON a.id = i.created_by
		 ORDER BY i.id DESC LIMIT $1`, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []XUIImportRun{}
	for rows.Next() {
		r, err := scanXUIRun(rows)
		if err != nil {
			return nil, err
		}
		r.Items, r.ItemsCut = nil, false
		out = append(out, *r)
	}
	return out, rows.Err()
}

// XUIImportRun is one import run with its report's items.
func (s *Store) XUIImportRun(ctx context.Context, id int) (*XUIImportRun, error) {
	r, err := scanXUIRun(s.pool.QueryRow(ctx, `
		SELECT i.id, i.file_name, i.sections, COALESCE(a.username, ''), i.created_at, i.report
		  FROM xui_imports i LEFT JOIN admins a ON a.id = i.created_by WHERE i.id = $1`, id))
	if err != nil {
		return nil, mapErr(err)
	}
	return r, nil
}

func scanXUIRun(row interface{ Scan(...any) error }) (*XUIImportRun, error) {
	var r XUIImportRun
	var raw []byte
	if err := row.Scan(&r.ID, &r.FileName, &r.Sections, &r.CreatedBy, &r.CreatedAt, &raw); err != nil {
		return nil, err
	}
	var rep xuiReport
	if json.Unmarshal(raw, &rep) == nil && rep.Counts != nil {
		r.Counts, r.Items, r.ItemsCut = rep.Counts, rep.Items, rep.ItemsCut
	} else {
		// the first beta kept the counts alone
		_ = json.Unmarshal(raw, &r.Counts)
	}
	if r.Counts == nil {
		r.Counts = map[string]map[string]int{}
	}
	if r.Items == nil {
		r.Items = []XUIReportItem{}
	}
	return &r, nil
}
