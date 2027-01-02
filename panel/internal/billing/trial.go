package billing

import (
	"context"
	"errors"
	"strconv"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/auth"
	"github.com/IPTVOS/iptvos/panel/internal/emailblock"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
	"github.com/IPTVOS/iptvos/panel/internal/webhooks"
)

// ErrTrialUsed: the customer (or this IP) had a free trial already.
var ErrTrialUsed = errors.New("trial already used")

// ErrTrialEmail: no free trial for a throwaway e-mail address.
var ErrTrialEmail = errors.New("no trial for this e-mail address")

// ErrTrialsFull: the reseller's test lines of today, or those that may run at
// the same time, are used up.
var ErrTrialsFull = errors.New("no free trial left")

// trialRights are the test line limits of a storefront's reseller: its own,
// else the panel's (Settings › General). An account with fewer credits than
// its permissions ask for test lines (trial_min_credits) makes none, unless
// an unlimited plan covers it.
func (s *Service) trialRights(ctx context.Context, owner int64) (store.Effective, error) {
	a, err := s.st.AdminByID(ctx, owner)
	if err != nil {
		return store.Effective{}, err
	}
	v := s.set.Get()
	rights, err := s.st.EffectiveRights(ctx, a, store.TrialDefaults{PerDay: v.TrialsPerDay, MaxActive: v.TrialsMaxActive})
	if err != nil || a.Credits >= rights.TrialMinCredits {
		return rights, err
	}
	if plan, err := s.st.PlanFor(ctx, owner); err != nil {
		return rights, err
	} else if plan == nil { // on an unlimited plan the balance is not what a line costs
		rights.TrialsPerDay = 0
	}
	return rights, nil
}

// trialLeft checks these limits before a storefront's trial is created, as
// for test lines made in the panel. The team's storefronts have none.
func (s *Service) trialLeft(ctx context.Context, owner int64) error {
	rights, err := s.trialRights(ctx, owner)
	if err != nil {
		return err
	}
	now := time.Now().In(s.set.Get().Location())
	used, active, err := s.st.TrialUsage(ctx, owner, time.Date(now.Year(), now.Month(), now.Day(), 0, 0, 0, 0, now.Location()))
	if err != nil {
		return err
	}
	if used >= rights.TrialsPerDay || (rights.TrialsMaxActive > 0 && active >= rights.TrialsMaxActive) {
		return ErrTrialsFull
	}
	return nil
}

// Trial creates the one free trial line of a customer account (kind line,
// or mag with the box's MAC). One per person (account, the same address
// written another way) and per IP within the storefront's days (30 unless
// set), none for a throwaway e-mail address.
func (s *Service) Trial(ctx context.Context, c *store.Customer, kind, mac, ip string, packageID int) (*store.User, error) {
	// The storefront's trials: the one asked for, else its first. In a
	// reseller's storefront the line is the reseller's and costs it the
	// trial package's credits (nothing on an unlimited plan).
	f := storefront.From(ctx)
	var pkg *store.Package
	for _, p := range s.TrialPackages(ctx, f) {
		if packageID == 0 || p.ID == packageID {
			pkg = p
			break
		}
	}
	if pkg == nil || (f != nil && !s.OfferIn(ctx, f).Trial) {
		return nil, ErrNotOffered
	}
	var charge *store.LineCharge
	var owner *int64
	if f != nil && f.OwnerID != nil {
		credits, ok := s.sellerPrice(ctx, *f.OwnerID, pkg, true)
		if a, err := s.st.AdminByID(ctx, *f.OwnerID); !ok || err != nil || a.Credits < credits {
			return nil, ErrNotOffered
		}
		owner = f.OwnerID
		charge = &store.LineCharge{AccountID: *f.OwnerID, Credits: credits, Reason: "line_create", Free: credits <= 0}
	}
	if kind == "mag" && mac == "" {
		return nil, &InputError{"MAC address required"}
	}
	if kind != "mag" {
		kind, mac = "line", ""
	}
	if !pkg.AllowsKind(kind) { // a package for the other kind of line only
		return nil, ErrLineKind
	}
	if mac != "" {
		if _, err := s.st.DeviceByMAC(ctx, mac); err == nil {
			return nil, store.ErrConflict
		}
	}
	if s.emailCheck != nil && s.emailCheck(ctx, c.Email) != nil {
		return nil, ErrTrialEmail
	}
	// one person, however the address is written (a +tag, Gmail's dots)
	if twin, err := s.st.TrialByEmail(ctx, c.ID, emailblock.NormEmail(c.Email)); err == nil && twin {
		return nil, ErrTrialUsed
	}
	if owner != nil {
		s.trialMu.Lock()
		defer s.trialMu.Unlock()
		if err := s.trialLeft(ctx, *owner); err != nil {
			return nil, err
		}
	}
	// The address and the account are claimed before the line is made, and
	// given back when it is not.
	ipKey := "trial:ip:" + ip
	ok, err := s.c.KVSetNX(ctx, ipKey, strconv.FormatInt(c.ID, 10), time.Duration(f.TrialIPDays())*24*time.Hour)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrTrialUsed
	}
	done := false
	defer func() {
		if !done {
			_ = s.c.KVDel(context.WithoutCancel(ctx), ipKey)
		}
	}()
	if ok, err = s.st.ClaimTrial(ctx, c.ID); err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrTrialUsed
	}
	defer func() {
		if !done {
			_ = s.st.ReleaseTrial(context.WithoutCancel(ctx), c.ID)
		}
	}()
	pw := randomString(12, passChars)
	hash, err := auth.HashPassword(pw)
	if err != nil {
		return nil, err
	}
	exp := time.Now().Add(trialRuntime(pkg))
	nu := store.NewUser{
		Username: randomString(10, userChars), PasswordHash: hash, PasswordEnc: s.box.Seal(pw), Status: "active",
		ExpDate: &exp, MaxConnections: pkg.MaxConnections, LangPreference: s.b.Resolve(c.Lang), PackageID: &pkg.ID, IsTrial: true,
		Notes: "Trial · " + c.Email, AdultMode: s.set.Get().DefaultAdultMode, BouquetIDs: pkg.BouquetIDs, Kind: kind, CustomerID: &c.ID, OwnerID: owner,
	}
	if kind == "mag" {
		nu.MACs = []string{mac}
	}
	var u *store.User
	for try := 0; try < 3; try++ {
		if u, err = s.st.CreateUser(ctx, nu, charge); !errors.Is(err, store.ErrConflict) || kind == "mag" {
			break
		}
		nu.Username = randomString(10, userChars)
	}
	if err != nil {
		return nil, err
	}
	done = true
	s.log.Info("log.trial_created", "email", c.Email, "line", u.Username)
	s.hooks.Publish(ctx, "line.created", owner, webhooks.LineData(u))
	return u, nil
}

// trialRuntime is how long a trial line of the package runs: its hours when
// set (as a trial line made under Lines), else its days.
func trialRuntime(pkg *store.Package) time.Duration {
	if pkg.TrialHours != nil && *pkg.TrialHours > 0 {
		return time.Duration(*pkg.TrialHours) * time.Hour
	}
	return time.Duration(pkg.DurationDays) * 24 * time.Hour
}
