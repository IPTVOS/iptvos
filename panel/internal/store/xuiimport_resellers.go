package store

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"net/url"
	"slices"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
)

// Resellers of an XUI import. XUI's reseller groups come first: a group
// here of the same name is the XUI one (used as it is), otherwise the group
// is created with XUI's permissions and packages. A reseller here with the
// same user name and e-mail address is the XUI one (its lines go to it,
// nothing of it changes, no credits are added); otherwise a reseller
// account is created under its parent as in XUI (any depth), in its XUI
// group, or without one in the preset group of its level (top: Master
// Reseller, then Reseller, below: Subreseller). Its password
// cannot move: the account gets an unusable one, and the operator sends it an
// invitation from the Resellers page. Its credits are booked as a grant
// with the note "XUI import". A later run books what XUI added or took since
// and follows XUI enabling or disabling it (syncReseller).

// XUIResellerGroup is an XUI member group of resellers (users_groups with
// is_reseller) and the permissions it becomes here.
type XUIResellerGroup struct {
	XUIID        int
	Name         string
	CreateSubs   bool
	SubGroups    []int // XUI groups it may create sub-resellers in
	TrialsPerDay *int  // nil: the panel's default
	DeleteLines  bool
	Brand, API   bool
	Packages     []int // XUI package ids it may sell; none: XUI lets it sell none
}

// XUIReseller is an XUI reseller account.
type XUIReseller struct {
	XUIID       int
	GroupXUIID  int // its XUI reseller group (XUIResellerGroup), 0 none
	Username    string
	Email       string // "" none or not usable: a placeholder address
	ParentXUIID int    // 0: top level
	Depth       int    // 1 = top, as in XUI
	Credits     credit.Amount
	Enabled     bool
	DNS         string  // scheme://host[:port] or ""
	DNSInvalid  bool    // XUI has one the panel does not take
	Notes       string  // XUI's notes and the import line
	Registered  int64   // unix time, 0 unknown
	Lines       []int64 // XUI ids of its lines (also those an earlier run imported)
}

// Map kinds of a reseller account and of a reseller group.
const (
	XUIKindReseller      = "reseller"
	XUIKindResellerGroup = "reseller_group"
)

// XUIEmailDomain is the placeholder domain of a reseller without a usable
// e-mail address (owner's decision: the address is changed before the invitation).
const XUIEmailDomain = "xui-import.invalid"

func (w *xuiWriter) resellers(ctx context.Context) error {
	const sec = "resellers"
	if len(w.c.Resellers) == 0 {
		return nil
	}
	type account struct {
		id     int64
		role   string
		parent *int64
		email  string
	}
	groups, err := w.xuiGroups(ctx)
	if err != nil {
		return err
	}
	xg, err := w.resellerGroups(ctx)
	if err != nil {
		return err
	}
	byName := map[string]account{} // lower(username)
	byID := map[int64]account{}
	emails := map[string]bool{}
	hosts := map[string]bool{}
	if h := hostOf(w.c.PanelURL); h != "" {
		hosts[h] = true
	}
	rows, err := w.tx.Query(ctx, `SELECT id, username, email, role, parent_id, dns FROM admins`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var a account
		var name, email, dns string
		if err := rows.Scan(&a.id, &name, &email, &a.role, &a.parent, &dns); err != nil {
			rows.Close()
			return err
		}
		a.email = email
		byName[strings.ToLower(name)], byID[a.id] = a, a
		emails[email] = true
		if h := hostOf(dns); h != "" {
			hosts[h] = true
		}
	}
	rows.Close()
	// the panel's other domains (customer, shop, resellers' login domains)
	rows, err = w.tx.Query(ctx, `SELECT host FROM domains`)
	if err != nil {
		return err
	}
	for rows.Next() {
		var h string
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return err
		}
		hosts[strings.ToLower(h)] = true
	}
	rows.Close()

	var xids, lids []int64
	var states []string
	var takers, owners []int64 // resellers new to this source (created or matched): they take their lines
	created := map[int64]bool{}
	var actor *int64
	if w.c.AdminID > 0 {
		actor = &w.c.AdminID
	}
	// one by one: a parent is created before its accounts
	for _, r := range w.c.Resellers {
		if id, ok := w.local(XUIKindReseller, int64(r.XUIID)); ok {
			st, err := w.syncReseller(ctx, r, id, actor)
			if err != nil {
				return err
			}
			xids, lids, states = append(xids, int64(r.XUIID)), append(lids, id), append(states, st)
			continue
		}
		if a, ok := byName[strings.ToLower(r.Username)]; ok {
			// the same reseller only with the same e-mail address too: a name
			// alone could hand XUI's customers to someone else
			if !IsResellerRole(a.role) || created[a.id] || r.Email == "" || a.email != r.Email {
				w.res.add(sec, "username_taken", 1)
				w.res.item(sec, "username_taken", int64(r.XUIID), r.Username, "")
				continue
			}
			w.res.add(sec, "matched", 1)
			w.res.item(sec, "matched", int64(r.XUIID), r.Username, "")
			w.remember(XUIKindReseller, int64(r.XUIID), a.id)
			xids, lids, states = append(xids, int64(r.XUIID)), append(lids, a.id), append(states, resellerState(r, true))
			takers, owners = append(takers, int64(r.XUIID)), append(owners, a.id)
			continue
		}
		// below the parent as it is here; its XUI group, else the level here picks the group
		role, parent, depth := RoleReseller, (*int64)(nil), 1
		if pid, ok := w.local(XUIKindReseller, int64(r.ParentXUIID)); ok && r.ParentXUIID > 0 && IsResellerRole(byID[pid].role) {
			parent = &pid
			for id := &pid; id != nil && depth < 10000; id = byID[*id].parent {
				depth++
			}
		}
		group, ok := xg[r.GroupXUIID]
		if !ok {
			group = groups.of(depth)
		}
		if depth != r.Depth {
			w.res.add(sec, "tier_changed", 1)
			w.res.item(sec, "tier_changed", int64(r.XUIID), r.Username, group.name)
		}
		email := r.Email
		if email == "" || emails[email] {
			email = strings.ToLower(r.Username) + "@" + XUIEmailDomain
			if emails[email] {
				w.res.add(sec, "email_taken", 1)
				w.res.item(sec, "email_taken", int64(r.XUIID), r.Username, email)
				continue
			}
			w.res.add(sec, "email_placeholder", 1)
		}
		dns := r.DNS
		if !group.brand && parent != nil {
			dns = "" // without the right to a brand it runs under the domain above
		}
		if h := hostOf(dns); h != "" && hosts[h] {
			dns = ""
		}
		if r.DNSInvalid || dns == "" && r.DNS != "" {
			w.res.add(sec, "dns_dropped", 1)
			w.res.item(sec, "dns_dropped", int64(r.XUIID), r.Username, r.DNS)
		}
		hash := "!"
		if !w.c.DryRun {
			if w.c.HashPassword == nil {
				return errors.New("xui import: no password hasher")
			}
			// nobody knows this password: the reseller sets one from the invitation
			if hash, err = w.c.HashPassword(randomToken()); err != nil {
				return err
			}
		}
		var createdAt *time.Time
		if r.Registered > 0 {
			t := time.Unix(r.Registered, 0).UTC()
			createdAt = &t
		}
		var id int64
		if err := w.tx.QueryRow(ctx, `
			INSERT INTO admins (username, email, password, role, lang_preference, parent_id, dns, notes, disabled, email_verified, created_at, group_id)
			VALUES ($1, $2, $3, $4, $5, $6, $7, $8, $9, true, COALESCE($10, now()), $11) RETURNING id`,
			r.Username, email, hash, role, w.c.LineLang, parent, dns, r.Notes, !r.Enabled, createdAt, group.id).Scan(&id); err != nil {
			return mapErr(err)
		}
		a := account{id: id, role: role, parent: parent}
		byName[strings.ToLower(r.Username)], byID[id], emails[email], created[id] = a, a, true, true
		if h := hostOf(dns); h != "" {
			hosts[h] = true
		}
		w.remember(XUIKindReseller, int64(r.XUIID), id)
		xids, lids, states = append(xids, int64(r.XUIID)), append(lids, id), append(states, resellerState(r, false))
		takers, owners = append(takers, int64(r.XUIID)), append(owners, id)
		w.res.add(sec, "created", 1)
		// the list to invite from: its address (a placeholder is changed first)
		w.res.item(sec, "created", int64(r.XUIID), r.Username, email)
		if !r.Enabled {
			w.res.add(sec, "disabled", 1)
		}
		if r.Credits > 0 {
			// booked by w.credits, last: the ledger lock is then held only for the bookings
			w.grants = append(w.grants, Booking{Account: id, Delta: r.Credits, Reason: "topup", Note: "XUI import", ActorID: actor, System: SysIssue})
		}
	}
	if err := w.keep(ctx, XUIKindReseller, xids, lids); err != nil {
		return err
	}
	if err := w.keepState(ctx, XUIKindReseller, xids, states); err != nil {
		return err
	}
	// lines an earlier run gave the operator go to a reseller new to this
	// source (a later run leaves the owners of lines alone)
	byXUI := map[int64]XUIReseller{}
	for _, r := range w.c.Resellers {
		byXUI[int64(r.XUIID)] = r
	}
	for i, xid := range takers {
		var ids []int64
		for _, l := range byXUI[xid].Lines {
			if id, ok := w.local(XUIKindLine, l); ok {
				ids = append(ids, id)
			}
		}
		if len(ids) == 0 {
			continue
		}
		tag, err := w.tx.Exec(ctx, `UPDATE users SET owner_id = $1 WHERE id = ANY($2) AND owner_id IS NULL`, owners[i], ids)
		if err != nil {
			return mapErr(err)
		}
		w.res.add(sec, "lines_assigned", int(tag.RowsAffected()))
	}
	return nil
}

type xuiGroup struct {
	id    int
	name  string
	brand bool
}

// resellerGroups writes XUI's reseller groups (w.c.ResellerGroups) and gives
// the group here of each, by XUI id: the one an earlier run created or
// matched, a group of the same name (used as it is: the operator's
// settings stay), else a new group with XUI's permissions.
func (w *xuiWriter) resellerGroups(ctx context.Context) (map[int]xuiGroup, error) {
	const sec = "resellers"
	out := map[int]xuiGroup{}
	if len(w.c.ResellerGroups) == 0 {
		return out, nil
	}
	here := map[string]xuiGroup{} // lower(name)
	byID := map[int]xuiGroup{}
	rows, err := w.tx.Query(ctx, `SELECT id, name, COALESCE(rights->>'brand', 'false') = 'true' FROM reseller_groups`)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var g xuiGroup
		if err := rows.Scan(&g.id, &g.name, &g.brand); err != nil {
			rows.Close()
			return nil, err
		}
		here[strings.ToLower(g.name)], byID[g.id] = g, g
	}
	rows.Close()
	var xids, lids []int64
	created := map[int]XUIResellerGroup{} // local id → XUI group, for its sub-groups
	for _, x := range w.c.ResellerGroups {
		if id, ok := w.local(XUIKindResellerGroup, int64(x.XUIID)); ok {
			if g, ok := byID[int(id)]; ok {
				out[x.XUIID] = g
				continue
			}
		}
		if g, ok := here[strings.ToLower(x.Name)]; ok {
			out[x.XUIID] = g
			w.res.add(sec, "groups_matched", 1)
			w.res.item(sec, "groups_matched", int64(x.XUIID), x.Name, g.name)
		} else {
			// the packages here XUI's became (both kinds); XUI's group sells
			// none of them: all here, as a group without a list
			pkgs := []int{}
			for _, p := range x.Packages {
				for _, kind := range []string{XUIKindPackage, XUIKindPackageTrial} {
					if id, ok := w.local(kind, int64(p)); ok && !slices.Contains(pkgs, int(id)) {
						pkgs = append(pkgs, int(id))
					}
				}
			}
			if len(pkgs) == 0 {
				w.res.add(sec, "group_all_packages", 1)
				w.res.item(sec, "group_all_packages", int64(x.XUIID), x.Name, "")
			}
			rights := map[string]any{"create_subs": x.CreateSubs, "sub_groups": []int{}, "packages": pkgs,
				"trials_per_day": x.TrialsPerDay, "trials_max_active": nil, "brand": x.Brand, "api": x.API, "delete_lines": x.DeleteLines}
			b, err := json.Marshal(rights)
			if err != nil {
				return nil, err
			}
			g := xuiGroup{name: x.Name, brand: x.Brand}
			if err := w.tx.QueryRow(ctx, `INSERT INTO reseller_groups (name, sort, rights)
				VALUES ($1, (SELECT COALESCE(max(sort), 0) + 1 FROM reseller_groups), $2) RETURNING id`, x.Name, b).Scan(&g.id); err != nil {
				return nil, mapErr(err)
			}
			here[strings.ToLower(x.Name)], byID[g.id], out[x.XUIID], created[g.id] = g, g, g, x
			w.res.add(sec, "groups_created", 1)
			w.res.item(sec, "groups_created", int64(x.XUIID), x.Name, "")
		}
		xids, lids = append(xids, int64(x.XUIID)), append(lids, int64(out[x.XUIID].id))
	}
	// a new group's sub-resellers: in the groups here of XUI's
	for id, x := range created {
		subs := []int{}
		for _, s := range x.SubGroups {
			if g, ok := out[s]; ok && !slices.Contains(subs, g.id) {
				subs = append(subs, g.id)
			}
		}
		if len(subs) == 0 {
			continue
		}
		b, _ := json.Marshal(subs)
		if _, err := w.tx.Exec(ctx, `UPDATE reseller_groups SET rights = jsonb_set(rights, '{sub_groups}', $2) WHERE id = $1`, id, b); err != nil {
			return nil, mapErr(err)
		}
	}
	return out, w.keep(ctx, XUIKindResellerGroup, xids, lids)
}

// xuiLevelGroups are the groups of the levels: 1 Master Reseller, 2
// Reseller, deeper Subreseller (a preset renamed or deleted: the default group).
type xuiLevelGroups [3]xuiGroup

func (g xuiLevelGroups) of(depth int) xuiGroup { return g[min(max(depth, 1), 3)-1] }

func (w *xuiWriter) xuiGroups(ctx context.Context) (xuiLevelGroups, error) {
	var out xuiLevelGroups
	for i, name := range []string{GroupMasterReseller, GroupReseller, GroupSubreseller} {
		err := w.tx.QueryRow(ctx, `SELECT id, name, COALESCE(rights->>'brand', 'false') = 'true' FROM reseller_groups
			ORDER BY lower(name) <> lower($1), name <> $2, sort, id LIMIT 1`, name, GroupMasterReseller).Scan(&out[i].id, &out[i].name, &out[i].brand)
		if err != nil {
			return out, mapErr(err)
		}
	}
	return out, nil
}

// hostOf is the lower-case host of a URL ("" none).
func hostOf(raw string) string {
	u, err := url.Parse(strings.TrimSpace(raw))
	if err != nil {
		return ""
	}
	return strings.ToLower(u.Hostname())
}

func randomToken() string {
	b := make([]byte, 24)
	_, _ = rand.Read(b)
	return hex.EncodeToString(b)
}
