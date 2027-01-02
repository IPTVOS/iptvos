package store

import (
	"context"
	"errors"
	"runtime"
	"sort"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"golang.org/x/sync/errgroup"
)

// Packages and lines of an XUI import. A package becomes one package here
// (XUI's trial variant of a package a second one); a line keeps its user
// name and password, its expiry, connections and bouquets. No credits are
// charged. A line of an XUI reseller goes to that reseller when it is
// imported too (now or earlier), else to the operator. A line an earlier run
// imported follows the changes XUI made to it since (syncLines).

// XUIPackage is an XUI package (its official or its trial variant).
type XUIPackage struct {
	XUIID          int
	Trial          bool // the trial variant (map kind package_trial)
	Name           string
	DurationDays   int
	TrialHours     int // trial variant: hours (1-720)
	Credits        credit.Amount
	MaxConnections int
	Enabled        bool
	Bouquets       []int // XUI bouquet ids
}

// XUILine is an XUI line.
type XUILine struct {
	XUIID           int64
	Username        string
	Password        string `json:"-"` // plain; hashed (XUICatalog.HashPassword) for the lines created only
	PasswordEnc     string `json:"-"` // sealed copy (playlist links)
	ExpDate         *time.Time
	Status          string // active, disabled, banned
	MaxConnections  int
	Trial           bool
	Bouquets        []int // XUI bouquet ids, in order
	PackageXUIID    int   // 0 none
	Kind            string
	MAC             string // MAG line: its box
	MACModel        string
	AllowedIPs      []string
	AllowedUAs      []string
	ISPLock         bool
	ISPASN          int64
	ISPName         string
	Notes           string // the reseller's notes and the contact
	AdminNotes      string // XUI's admin notes and the import line (the team only)
	CreatedAt       *time.Time
	ResellerLine    bool     // belongs to an XUI reseller
	MemberXUIID     int      // that reseller: the line goes to it when it is imported (now or earlier)
	RulesDropped    bool     // allowed IPs or user agents the panel does not take were left out
	SettingsDropped []string // settings the panel does not have (forced country …)
	ExtraBoxes      []string // MACs of further boxes: a MAG line has one here
}

// Map kinds of packages and lines.
const (
	XUIKindPackage      = "package"
	XUIKindPackageTrial = "package_trial"
	XUIKindLine         = "line"
)

func (w *xuiWriter) packages(ctx context.Context) error {
	const sec = "packages"
	if len(w.c.Packages) == 0 {
		return nil
	}
	// a package here of the same name and kind (trial or not) is the XUI one
	type key struct {
		name  string
		trial bool
	}
	byName := map[key]int64{}
	taken := map[string]bool{} // names here, any kind (packages.name is unique)
	rows, err := w.tx.Query(ctx, `SELECT id, name, is_trial, is_addon FROM packages`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var id int64
		var n string
		var trial, addon bool
		if err := rows.Scan(&id, &n, &trial, &addon); err != nil {
			rows.Close()
			return err
		}
		if !addon { // an add-on of the same name is no package of a line: the import makes its own
			byName[key{strings.ToLower(n), trial}] = id
		}
		taken[strings.ToLower(n)] = true
	}
	rows.Close()
	var xids, lids, txids, tlids []int64
	for _, p := range w.c.Packages {
		kind := XUIKindPackage
		if p.Trial {
			kind = XUIKindPackageTrial
		}
		if _, ok := w.local(kind, int64(p.XUIID)); ok {
			w.res.add(sec, "already", 1)
			continue
		}
		k := key{strings.ToLower(p.Name), p.Trial}
		id, merged := byName[k]
		if merged {
			w.res.add(sec, "merged", 1)
		} else {
			// the name is a package of the other kind here: a name of its own
			name := p.Name
			for i := 1; taken[strings.ToLower(name)]; i++ {
				name = p.Name + " (XUI)"
				if i > 1 {
					name = p.Name + " (XUI " + strconv.Itoa(i) + ")"
				}
			}
			if name != p.Name {
				w.res.add(sec, "renamed", 1)
				w.res.item(sec, "renamed", int64(p.XUIID), p.Name, name)
			}
			var hours *int
			if p.Trial {
				hours = &p.TrialHours
			}
			bqs, missing := w.bouquetIDs(p.Bouquets)
			w.res.add(sec, "bouquets_missing", missing)
			enabled := p.Enabled
			if len(bqs) == 0 && enabled {
				// a line created from a package without bouquets would see every channel
				enabled = false
				w.res.add(sec, "disabled_no_bouquets", 1)
				w.res.item(sec, "disabled_no_bouquets", int64(p.XUIID), p.Name, "")
			}
			if err := w.tx.QueryRow(ctx, `
				INSERT INTO packages (name, duration_days, max_connections, credits, is_trial, enabled, sort_order, trial_hours)
				VALUES ($1, $2, $3, $4, $5, $6, (SELECT COALESCE(max(sort_order), 0) + 1 FROM packages), $7) RETURNING id`,
				name, max(p.DurationDays, 1), max(p.MaxConnections, 0), max(p.Credits, 0), p.Trial, enabled, hours).Scan(&id); err != nil {
				return mapErr(err)
			}
			byName[k], taken[strings.ToLower(name)] = id, true
			w.res.add(sec, "created", 1)
			if len(bqs) > 0 {
				if _, err := w.tx.Exec(ctx, `INSERT INTO package_bouquets (package_id, bouquet_id)
					SELECT $1, unnest($2::int[]) ON CONFLICT DO NOTHING`, id, bqs); err != nil {
					return mapErr(err)
				}
			}
		}
		if p.Trial {
			txids, tlids = append(txids, int64(p.XUIID)), append(tlids, id)
		} else {
			xids, lids = append(xids, int64(p.XUIID)), append(lids, id)
		}
	}
	if err := w.keep(ctx, XUIKindPackage, xids, lids); err != nil {
		return err
	}
	return w.keep(ctx, XUIKindPackageTrial, txids, tlids)
}

// bouquetIDs maps XUI bouquet ids to bouquets here, in order, without
// duplicates; missing counts those not imported.
func (w *xuiWriter) bouquetIDs(xui []int) (ids []int32, missing int) {
	seen := map[int64]bool{}
	for _, x := range xui {
		id, ok := w.local(XUIKindBouquet, int64(x))
		if !ok {
			missing++
			continue
		}
		if !seen[id] {
			seen[id] = true
			ids = append(ids, int32(id))
		}
	}
	return ids, missing
}

func (w *xuiWriter) lines(ctx context.Context) error {
	const sec = "lines"
	if len(w.c.Lines) == 0 {
		return nil
	}
	exact := map[string]bool{} // users.username is unique as written
	rows, err := w.tx.Query(ctx, `SELECT username FROM users`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var n string
		if err := rows.Scan(&n); err != nil {
			rows.Close()
			return err
		}
		exact[n] = true
	}
	rows.Close()
	macs := map[string]bool{}
	rows, err = w.tx.Query(ctx, `SELECT mac FROM stb_devices`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var m string
		if err := rows.Scan(&m); err != nil {
			rows.Close()
			return err
		}
		macs[m] = true
	}
	rows.Close()

	lines := append([]XUILine(nil), w.c.Lines...)
	sort.SliceStable(lines, func(i, j int) bool { return lines[i].XUIID < lines[j].XUIID })
	// first the lines to create, so only their passwords are hashed
	type todo struct {
		l    XUILine
		bqs  []int32
		hash string
	}
	var create []todo
	var known []syncLine
	for _, l := range lines {
		if id, ok := w.local(XUIKindLine, l.XUIID); ok {
			known = append(known, syncLine{l: l, id: id})
			continue
		}
		if exact[l.Username] {
			w.res.add(sec, "username_taken", 1)
			w.res.item(sec, "username_taken", l.XUIID, l.Username, "")
			continue
		}
		if l.MAC != "" && macs[l.MAC] {
			w.res.add(sec, "mac_taken", 1)
			w.res.item(sec, "mac_taken", l.XUIID, l.Username, "")
			continue
		}
		bqs, _ := w.bouquetIDs(l.Bouquets)
		if len(bqs) == 0 {
			// no bouquet here means every channel: never for an imported line
			w.res.add(sec, "no_bouquets", 1)
			w.res.item(sec, "no_bouquets", l.XUIID, l.Username, "")
			continue
		}
		exact[l.Username] = true
		if l.MAC != "" {
			macs[l.MAC] = true
		}
		create = append(create, todo{l: l, bqs: bqs})
	}
	if err := w.hashLines(ctx, len(create), func(i int) *string { return &create[i].hash }, func(i int) string { return create[i].l.Password }); err != nil {
		return err
	}
	if err := w.syncLines(ctx, known); err != nil {
		return err
	}
	var xids, lids []int64
	var states []string
	for _, c := range create {
		l := c.l
		nu := NewUser{
			Username: l.Username, PasswordHash: c.hash, PasswordEnc: l.PasswordEnc, Status: l.Status,
			ExpDate: l.ExpDate, MaxConnections: max(l.MaxConnections, 0), IsTrial: l.Trial, Notes: l.Notes, AdminNotes: l.AdminNotes,
			AllowedIPs: l.AllowedIPs, AllowedUAs: l.AllowedUAs, Kind: l.Kind, BouquetIDs: make([]int, len(c.bqs)),
			AdultMode: w.c.LineAdultMode, LangPreference: w.c.LineLang,
			OwnRules: true, // an imported line keeps its own rules, whatever its package's defaults are
		}
		for i, b := range c.bqs {
			nu.BouquetIDs[i] = int(b)
		}
		if l.MAC != "" {
			nu.MACs = []string{l.MAC}
		}
		if id, ok := w.local(XUIKindReseller, int64(l.MemberXUIID)); ok && l.MemberXUIID > 0 {
			nu.OwnerID = &id
		}
		if pid, ok := w.linePackage(l); ok && pid > 0 {
			nu.PackageID = &pid
		}
		u, err := createUserTx(ctx, w.tx, nu, nil)
		if err != nil {
			return mapErr(err)
		}
		// the ISP lock is the line's own unless it is what its package gives (linerules.go); how the line
		// was used before is not known here: the deleting tools leave it (linetools.go)
		if _, err := w.tx.Exec(ctx, `UPDATE users SET created_at = COALESCE($2, created_at), isp_lock = $3, isp_asn = $4, isp_name = $5, use_tracked = false, trial_until = NULL,
			package_rules = array_remove(package_rules, 'isp_lock') || CASE WHEN $3 = COALESCE((SELECT p.isp_lock FROM packages p WHERE p.id = users.package_id), false)
				THEN ARRAY['isp_lock'] ELSE '{}'::text[] END
			WHERE id = $1`,
			u.ID, l.CreatedAt, l.ISPLock, l.ISPASN, l.ISPName); err != nil {
			return mapErr(err)
		}
		if l.MAC != "" && l.MACModel != "" {
			if _, err := w.tx.Exec(ctx, `UPDATE stb_devices SET model = $2 WHERE user_id = $1`, u.ID, l.MACModel); err != nil {
				return mapErr(err)
			}
		}
		if l.MAC != "" {
			w.res.add(sec, "mag", 1)
		}
		if l.Kind == "restream" {
			w.res.add(sec, "restream", 1)
		}
		if l.RulesDropped {
			w.res.add(sec, "rules_dropped", 1)
			w.res.item(sec, "rules_dropped", l.XUIID, l.Username, "")
		}
		if len(l.SettingsDropped) > 0 {
			w.res.add(sec, "settings_dropped", 1)
			w.res.item(sec, "settings_dropped", l.XUIID, l.Username, strings.Join(l.SettingsDropped, ", "))
		}
		if len(l.ExtraBoxes) > 0 {
			w.res.add(sec, "extra_boxes", 1)
			w.res.item(sec, "extra_boxes", l.XUIID, l.Username, strings.Join(l.ExtraBoxes, ", "))
		}
		switch {
		case nu.OwnerID != nil:
			w.res.add(sec, "for_reseller", 1)
		case l.ResellerLine:
			w.res.add(sec, "for_operator", 1)
		}
		w.res.add(sec, "created", 1)
		xids, lids = append(xids, l.XUIID), append(lids, u.ID)
		states = append(states, w.lineState(l))
	}
	if err := w.keep(ctx, XUIKindLine, xids, lids); err != nil {
		return err
	}
	return w.keepState(ctx, XUIKindLine, xids, states)
}

// linePackage is the package here of an XUI line (0: none; ok false: XUI's
// package was not imported). A restream line renews by a restream package,
// which XUI does not have.
func (w *xuiWriter) linePackage(l XUILine) (int, bool) {
	if l.PackageXUIID <= 0 || l.Kind == "restream" {
		return 0, true
	}
	kind := XUIKindPackage
	if l.Trial {
		kind = XUIKindPackageTrial
	}
	id, ok := w.local(kind, int64(l.PackageXUIID))
	if !ok {
		id, ok = w.local(XUIKindPackage, int64(l.PackageXUIID))
	}
	return int(id), ok
}

// hashLines hashes n passwords with XUICatalog.HashPassword on half the
// cores (streaming keeps the rest). A dry run does not hash: nothing is kept.
func (w *xuiWriter) hashLines(ctx context.Context, n int, dst func(int) *string, pass func(int) string) error {
	if w.c.DryRun || n == 0 {
		return nil
	}
	if w.c.HashPassword == nil {
		return errors.New("xui import: no password hasher")
	}
	g, gctx := errgroup.WithContext(ctx)
	g.SetLimit(max(runtime.NumCPU()/2, 1))
	for i := range n {
		g.Go(func() error {
			if err := gctx.Err(); err != nil {
				return err
			}
			h, err := w.c.HashPassword(pass(i))
			*dst(i) = h
			return err
		})
	}
	return g.Wait()
}
