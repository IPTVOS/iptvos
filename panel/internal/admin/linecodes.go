package admin

import (
	"crypto/rand"
	"errors"
	"net/http"
	"regexp"
	"runtime"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

const (
	maxLineCodes     = 200 // in one go: each password is hashed
	defaultCodeDays  = 365 // by then a code has to be used
	maxCodeDays      = 1095
	maxCodeNoteRunes = 500
)

var codePrefixRe = regexp.MustCompile(`^([a-zA-Z0-9][a-zA-Z0-9-]{0,11})?$`)

// codeChars are easy to tell apart and to type on a remote control.
const codeChars = "abcdefghjkmnpqrstuvwxyz23456789"

// codeText returns n random characters.
func codeText(n int) string {
	out := make([]byte, 0, n)
	buf := make([]byte, 2*n)
	for len(out) < n {
		_, _ = rand.Read(buf)
		for _, b := range buf {
			if int(b) < 256-256%len(codeChars) && len(out) < n { // no character more often than another
				out = append(out, codeChars[int(b)%len(codeChars)])
			}
		}
	}
	return string(out)
}

type lineCode struct {
	ID       int64  `json:"id"`
	Username string `json:"username"`
	Password string `json:"password"`
}

// createLineCodes makes activation codes: lines of a package with a login each,
// whose time starts when they are first played. A reseller pays for all of
// them now; nothing is made when its credits do not reach.
func (h *Handler) createLineCodes(w http.ResponseWriter, r *http.Request) {
	p := principal(r)
	var in struct {
		PackageID *int   `json:"package_id"`
		Count     int    `json:"count"`
		Prefix    string `json:"prefix"`
		ValidDays int    `json:"valid_days"` // to be used within (0: a year)
		Notes     string `json:"notes"`
		OwnerID   *int64 `json:"owner_id"` // staff: the account the lines belong to
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.Notes = strings.TrimSpace(in.Notes)
	if in.ValidDays == 0 {
		in.ValidDays = defaultCodeDays
	}
	switch {
	case in.PackageID == nil:
		h.badRequest(w, r, "package_id is required")
		return
	case in.Count < 1 || in.Count > maxLineCodes:
		h.badRequest(w, r, "count must be 1-"+strconv.Itoa(maxLineCodes))
		return
	case in.ValidDays < 1 || in.ValidDays > maxCodeDays:
		h.badRequest(w, r, "valid_days must be 1-"+strconv.Itoa(maxCodeDays))
		return
	case !codePrefixRe.MatchString(in.Prefix):
		h.badRequest(w, r, "prefix must match "+codePrefixRe.String())
		return
	case len([]rune(in.Notes)) > maxCodeNoteRunes:
		h.badRequest(w, r, "notes: at most "+strconv.Itoa(maxCodeNoteRunes)+" characters")
		return
	case in.OwnerID != nil && !p.IsStaff():
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.reseller_line_fields")
		return
	}
	pkg, ok := h.loadPackage(w, r, in.PackageID, p)
	if !ok {
		return
	}
	if pkg.IsTrial || pkg.DurationDays <= 0 { // tests have their own limits per day
		httpx.Error(w, r, h.b, http.StatusConflict, "error.codes_no_trial")
		return
	}
	if !pkg.AllowsKind("line") { // codes are lines with a user name and a password
		httpx.Error(w, r, h.b, http.StatusConflict, "error.package_line_kind")
		return
	}
	owner := in.OwnerID
	if owner != nil && *owner == 0 {
		owner = nil
	}
	var plan *store.AccountPlan
	if !p.IsStaff() {
		id := p.ID()
		owner = &id
		if plan, ok = h.planAccess(w, r, id, true); !ok {
			return
		}
		if plan != nil && plan.LinesActive+in.Count > plan.Plan.MaxLines {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.plan_line_limit", "n", strconv.Itoa(plan.Plan.MaxLines))
			return
		}
	}
	charge, err := h.chargeFor(r, p, pkg, plan != nil, "line_create")
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if charge != nil && !charge.Free { // before the work; what counts is the booking
		a, err := h.st.AdminByID(r.Context(), charge.AccountID)
		if err == nil && a.Credits < charge.Credits*credit.Amount(in.Count) {
			err = store.ErrInsufficientCredits
		}
		if err != nil {
			h.failCredits(w, r, err)
			return
		}
	}
	passwords, hashes, err := codePasswords(in.Count)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	until := time.Now().AddDate(0, 0, in.ValidDays)
	list := make([]store.NewUser, in.Count)
	for i := range list {
		list[i] = store.NewUser{
			PasswordHash: hashes[i], PasswordEnc: h.guard.SealPassword(passwords[i]), Status: "active", Kind: "line",
			ExpDate: &until, StartHours: pkg.DurationDays * 24, MaxConnections: pkg.MaxConnections, PackageID: &pkg.ID, BouquetIDs: pkg.BouquetIDs,
			LangPreference: h.b.Default(), AdultMode: h.set.Get().DefaultAdultMode, Notes: in.Notes, OwnerID: owner,
		}
	}
	var lines []store.User
	for try := 0; ; try++ {
		for i := range list {
			list[i].Username = in.Prefix + codeText(8)
		}
		if lines, err = h.st.CreateUsers(r.Context(), list, charge, plan); !errors.Is(err, store.ErrUsernameTaken) || try == 3 {
			break
		}
	}
	if errors.Is(err, store.ErrPlanLineLimit) {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.plan_line_limit", "n", strconv.Itoa(plan.Plan.MaxLines))
		return
	}
	if err != nil {
		h.failCredits(w, r, err)
		return
	}
	if charge != nil {
		all := *charge // the balance went down by all of them
		all.Credits *= credit.Amount(in.Count)
		h.creditsCharged(r.Context(), &all)
	}
	out := make([]lineCode, len(lines))
	for i := range lines {
		out[i] = lineCode{lines[i].ID, lines[i].Username, passwords[i]}
		h.hooks.Publish(r.Context(), "line.created", lines[i].OwnerID, webhooks.LineData(&lines[i]))
	}
	base, err := h.lineBase(r, &lines[0])
	if err != nil { // the codes are there and paid for: the address is on each line, too
		base = ""
	}
	httpx.JSON(w, http.StatusCreated, map[string]any{"codes": out, "server": base, "days": pkg.DurationDays, "use_by": until})
}

// hashing limits the passwords hashed at the same time to half of the
// processors, over all requests: the rest stays with the viewers.
var hashing = make(chan struct{}, max(1, runtime.GOMAXPROCS(0)/2))

// codePasswords returns n passwords and their hashes.
func codePasswords(n int) (passwords, hashes []string, err error) {
	passwords, hashes = make([]string, n), make([]string, n)
	errs := make([]error, n)
	var wg sync.WaitGroup
	for i := range n {
		passwords[i] = codeText(8)
		hashing <- struct{}{}
		wg.Go(func() {
			defer func() { <-hashing }()
			hashes[i], errs[i] = auth.HashPassword(passwords[i])
		})
	}
	wg.Wait()
	return passwords, hashes, errors.Join(errs...)
}
