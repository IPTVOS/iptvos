package hqlink

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"
)

// The IPTV OS store as the panel shows it (K-229 / plan 22 WP4). Only a linked
// panel asks: the modules IPTV OS offers this panel (who sees which module is
// IPTV OS's choice, K-114), the account's modules on this panel and those on
// no panel, the free trial and moving a module here. Buying is on the site
// (K-112): the panel never handles a payment, it links to the account's
// Modules page. Prices and texts are IPTV OS's, passed on as they come (K-47);
// the panel writes no feature of its own (CLAUDE.md rule 3).
//
// What runs on this panel is not read from here but from the signed
// entitlement (entitlement.go): the store's answer only says what can be bought,
// started or moved. After a trial or a move the caller fetches a new document.

// StoreText is a module's text in one language.
type StoreText struct {
	Name        string   `json:"name"`
	Tagline     string   `json:"tagline,omitempty"`
	Description string   `json:"description,omitempty"`
	Features    []string `json:"features,omitempty"`
}

// StoreModule is a module IPTV OS offers this panel.
type StoreModule struct {
	ID        int                  `json:"id"`
	Key       string               `json:"key"`
	Texts     map[string]StoreText `json:"texts"`
	Prices    map[string]int       `json:"prices"` // months ("1", "12") -> cents incl. VAT
	Currency  string               `json:"currency"`
	Badge     string               `json:"badge,omitempty"`
	Quota     map[string]int       `json:"quota"`
	TrialDays int                  `json:"trial_days"`
	TrialOpen bool                 `json:"trial_open"` // this account may start the trial on this panel now
}

// StoreSub is one of the account's module subscriptions: on this panel, or on no panel.
type StoreSub struct {
	ID        int64          `json:"id"`
	ServiceID int            `json:"service_id"`
	Name      string         `json:"name"`
	Module    string         `json:"module"`
	Quota     map[string]int `json:"quota"`
	Here      bool           `json:"here"` // false: on no panel (this panel may place it)
	State     string         `json:"state"`
	PaidUntil *time.Time     `json:"paid_until"`
	Trial     bool           `json:"trial"`
	AutoRenew bool           `json:"auto_renew"`
	OpenOrder bool           `json:"open_order"`
}

// Catalogue is the store's answer.
type Catalogue struct {
	Modules       []StoreModule `json:"modules"`
	Subscriptions []StoreSub    `json:"subscriptions"`
	StoreURL      string        `json:"store_url"` // the account's Modules page on the site (buy, renew, manage)
	FetchedAt     time.Time     `json:"fetched_at"`
}

// StoreError is IPTV OS's refusal of a store request: its code (trial_used,
// trial_used_panel, unverified, already, no_trial, not_found, other_panel,
// moved_recently, taken, not_active, trial, trial_email, paused, rate_limited, …).
type StoreError struct {
	Status int
	Code   string
}

func (e *StoreError) Error() string { return "hq store: " + strconv.Itoa(e.Status) + " " + e.Code }

// ErrUnreachable: IPTV OS did not answer (the network, or a 5xx).
var ErrUnreachable = errors.New("hqlink: IPTV OS could not be reached")

// storeCall sends one store request for the linked panel. A 401 means the
// link was revoked on the site: the panel forgets it (as the report does).
func (s *Service) storeCall(ctx context.Context, path string, out any) error {
	_, err := s.storeCallAs(ctx, path, out)
	return err
}

// storeCallAs is storeCall that also returns the token the request went with.
func (s *Service) storeCallAs(ctx context.Context, path string, out any) (string, error) {
	s.mu.Lock()
	tok := s.token()
	s.mu.Unlock()
	if tok == "" {
		return "", ErrNotLinked // not linked: nothing is sent, ever (K-03, K-117)
	}
	return tok, s.storeErr(tok, s.call(ctx, path, tok, map[string]any{}, out))
}

// storeErr maps a store request's error (tok: the token it went with).
func (s *Service) storeErr(tok string, err error) error {
	var ae *apiError
	switch {
	case err == nil:
		return nil
	case errors.As(err, &ae) && ae.Status == http.StatusUnauthorized:
		s.mu.Lock()
		if s.token() == tok {
			s.forget()
			s.lastErr = "unlinked_remote"
		}
		s.mu.Unlock()
		return ErrNotLinked
	case errors.As(err, &ae) && ae.Status < 500 && ae.Code != "":
		return &StoreError{Status: ae.Status, Code: ae.Code}
	case errors.As(err, &ae) && ae.Status < 500:
		return &StoreError{Status: ae.Status, Code: "failed"}
	}
	return ErrUnreachable
}

// Catalogue asks IPTV OS what this panel may buy. The last good answer is
// kept in memory (LastCatalogue): the page shows the modules' names and
// prices while IPTV OS cannot be reached.
func (s *Service) Catalogue(ctx context.Context) (*Catalogue, error) {
	var in struct {
		Modules []struct {
			ID          int                  `json:"id"`
			ModuleKey   string               `json:"module_key"`
			Texts       map[string]StoreText `json:"texts"`
			Prices      map[string]int       `json:"prices"`
			Currency    string               `json:"currency"`
			Badge       string               `json:"badge"`
			ModuleQuota map[string]int       `json:"module_quota"`
			TrialDays   int                  `json:"trial_days"`
			TrialOpen   bool                 `json:"trial_open"`
		} `json:"modules"`
		Subscriptions []struct {
			ID        int64          `json:"id"`
			ServiceID int            `json:"service_id"`
			Name      string         `json:"name"`
			Module    string         `json:"module"`
			Quota     map[string]int `json:"quota"`
			PanelID   *string        `json:"panel_id"`
			State     string         `json:"state"`
			PaidUntil *time.Time     `json:"paid_until"`
			Trial     bool           `json:"trial"`
			AutoRenew bool           `json:"auto_renew"`
			OpenOrder bool           `json:"open_order"`
		} `json:"subscriptions"`
		StoreURL string `json:"store_url"`
	}
	tok, err := s.storeCallAs(ctx, "/api/panel/v1/catalogue", &in)
	if err != nil {
		return nil, err
	}
	s.mu.Lock()
	panelID := ""
	if s.id != nil {
		panelID = s.id.PanelID
	}
	s.mu.Unlock()
	c := &Catalogue{Modules: []StoreModule{}, Subscriptions: []StoreSub{}, StoreURL: s.hq + "/marketplace", FetchedAt: s.now().UTC()}
	// the page links there: only an address of IPTV OS itself, without a query of its own
	if u, err := url.Parse(in.StoreURL); err == nil && sameOrigin(s.hq, in.StoreURL) && u.RawQuery == "" && u.Fragment == "" && strings.HasPrefix(u.Path, "/") {
		c.StoreURL = s.hq + u.EscapedPath()
	}
	for _, m := range in.Modules {
		if m.ID <= 0 || m.ModuleKey == "" {
			continue
		}
		prices := map[string]int{}
		for k, v := range m.Prices {
			if (k == "1" || k == "12") && v > 0 {
				prices[k] = v
			}
		}
		texts := map[string]StoreText{}
		for lang, tx := range m.Texts {
			if tx.Name != "" || tx.Tagline != "" || tx.Description != "" || len(tx.Features) > 0 {
				texts[lang] = tx
			}
		}
		quota := m.ModuleQuota
		if quota == nil {
			quota = map[string]int{}
		}
		c.Modules = append(c.Modules, StoreModule{ID: m.ID, Key: m.ModuleKey, Texts: texts, Prices: prices, Currency: m.Currency, Badge: m.Badge,
			Quota: quota, TrialDays: max(m.TrialDays, 0), TrialOpen: m.TrialOpen && m.TrialDays > 0})
	}
	for _, x := range in.Subscriptions {
		here := x.PanelID != nil && strings.EqualFold(*x.PanelID, panelID)
		if x.PanelID != nil && !here { // IPTV OS sends only this panel's and those on no panel; anything else is not shown
			continue
		}
		q := x.Quota
		if q == nil {
			q = map[string]int{}
		}
		c.Subscriptions = append(c.Subscriptions, StoreSub{ID: x.ID, ServiceID: x.ServiceID, Name: x.Name, Module: x.Module, Quota: q, Here: here,
			State: x.State, PaidUntil: x.PaidUntil, Trial: x.Trial, AutoRenew: x.AutoRenew, OpenOrder: x.OpenOrder})
	}
	s.mu.Lock()
	if s.token() == tok { // unlinked or linked anew meanwhile: this answer is not kept
		s.lastCat = c
	}
	s.mu.Unlock()
	return c, nil
}

// LastCatalogue: the last good answer of Catalogue (nil: none since the
// start, or the panel was unlinked since). Makes no request.
func (s *Service) LastCatalogue() *Catalogue {
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.link == nil {
		return nil
	}
	return s.lastCat
}

// StartTrial starts the free trial of the module product id on this panel.
func (s *Service) StartTrial(ctx context.Context, id int) error {
	if id <= 0 {
		return &StoreError{Status: http.StatusNotFound, Code: "not_found"}
	}
	return s.storeCall(ctx, "/api/panel/v1/modules/"+strconv.Itoa(id)+"/trial", nil)
}

// MoveHere places the account's module subscription that runs on no panel on this one.
func (s *Service) MoveHere(ctx context.Context, subID int64) error {
	if subID <= 0 {
		return &StoreError{Status: http.StatusNotFound, Code: "not_found"}
	}
	return s.storeCall(ctx, "/api/panel/v1/module-subscriptions/"+strconv.FormatInt(subID, 10)+"/move", nil)
}
