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
)

// ErrTrialUsed: the customer (or this IP) had a free trial already.
var ErrTrialUsed = errors.New("trial already used")

// ErrTrialEmail: no free trial for a throwaway e-mail address.
var ErrTrialEmail = errors.New("no trial for this e-mail address")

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
		if credits > 0 {
			charge = &store.LineCharge{AccountID: *f.OwnerID, Credits: credits, Reason: "line_create"}
		}
	}
	if kind == "mag" && mac == "" {
		return nil, &InputError{"MAC address required"}
	}
	if kind != "mag" {
		kind, mac = "line", ""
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
	ipKey := "trial:ip:" + ip
	if _, used, _ := s.c.KVGet(ctx, ipKey); used {
		return nil, ErrTrialUsed
	}
	ok, err := s.st.ClaimTrial(ctx, c.ID)
	if err != nil {
		return nil, err
	}
	if !ok {
		return nil, ErrTrialUsed
	}
	pw := randomString(12, passChars)
	hash, err := auth.HashPassword(pw)
	if err != nil {
		_ = s.st.ReleaseTrial(ctx, c.ID)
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
		_ = s.st.ReleaseTrial(ctx, c.ID)
		return nil, err
	}
	_ = s.c.KVSet(ctx, ipKey, strconv.FormatInt(c.ID, 10), time.Duration(f.TrialIPDays())*24*time.Hour)
	s.log.Info("log.trial_created", "email", c.Email, "line", u.Username)
	s.hooks.Publish(ctx, "line.created", owner, map[string]any{"id": u.ID, "username": u.Username, "is_trial": true, "customer_id": c.ID})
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
