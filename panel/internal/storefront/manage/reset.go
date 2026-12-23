package manage

import (
	"context"
	"errors"
	"net/http"
	"os"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
	"github.com/IPTVOS/iptvos/panel/internal/storefront"
)

// Reset: a storefront written again as if it were new, from a theme its
// owner picks – every page (the legal ones too), demo posts and reviews,
// colours, logo, browser icon, hero picture, site texts. What makes it a
// running shop stays: its name, address and domains, what it sells and at
// which prices, how it is paid, its orders, the reviews of its buyers and
// its counts. The default storefront is reset like any other; it cannot be
// deleted (it answers every host without a storefront of its own).

// reset: POST /storefronts/{id}/reset {"theme_id": "…", "name": "…"} – name
// is the storefront's name typed to confirm. The owner, a reseller above
// the owner and the team may reset it.
func (s *Service) reset(w http.ResponseWriter, r *http.Request) {
	f, a, ok := s.front(w, r, reset)
	if !ok {
		return
	}
	if f.Status == "disabled" {
		httpx.Error(w, r, s.b, http.StatusConflict, "error.conflict")
		return
	}
	var in struct {
		ThemeID string `json:"theme_id"`
		Name    string `json:"name"`
	}
	if err := decode(w, r, &in, 1<<12); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	if !storefront.ValidTheme(in.ThemeID) {
		s.bad(w, r, "theme_id: unknown theme")
		return
	}
	if !sameName(in.Name, f.Name) {
		s.bad(w, r, "name: type the storefront's name to confirm")
		return
	}
	ctx := r.Context()
	if err := s.resetFront(ctx, f, s.ownerActor(f, a), in.ThemeID); err != nil {
		s.failFill(w, r, err)
		return
	}
	if _, err := s.check(ctx, f); err != nil {
		s.log.Warn("log.request_failed", "method", r.Method, "path", r.URL.Path, "error", err.Error())
	}
	s.changed()
	s.answerDetail(w, r, f, nil) // what the editor loads: it starts again from it
}

// sameName: the typed confirmation matches the name (spaces and case aside).
func sameName(typed, name string) bool {
	norm := func(v string) string { return strings.Join(strings.Fields(v), " ") }
	return norm(typed) != "" && strings.EqualFold(norm(typed), norm(name))
}

// ownerActor is whose texts a storefront is written with: a reseller's
// storefront gets its owner's support address, whoever resets it.
func (s *Service) ownerActor(f *store.Storefront, a actor) actor {
	if f.OwnerID == nil {
		return a
	}
	id := *f.OwnerID
	return actor{id: &id, owner: &id, role: a.role}
}

// resetFront clears the content of a storefront and writes it again from
// theme (prefill, as for a new one).
func (s *Service) resetFront(ctx context.Context, f *store.Storefront, a actor, theme string) error {
	next := *f
	next.ThemeID, next.Landing, next.Tokens = theme, "ssr", nil
	next.Logo, next.LogoDark, next.Favicon, next.OGImage = "", "", "", ""
	next.SEO, next.Translations = store.SFSEO{}, nil
	next.Support.Hours = nil
	next.Legal.TermsURL, next.Legal.PrivacyURL, next.Legal.Refund = "", "", nil
	// a copy bank that cannot be read stops the reset before anything is gone
	if _, _, err := s.writerFor(ctx, &next, a); err != nil {
		return err
	}
	if err := s.st.ClearStorefrontContent(ctx, f.ID); err != nil {
		return err
	}
	if err := os.RemoveAll(s.mediaDir(f.Slug)); err != nil && !errors.Is(err, os.ErrNotExist) {
		return err
	}
	saved, err := s.st.SaveStorefront(ctx, &next)
	if err != nil {
		return err
	}
	*f = *saved
	return s.prefill(ctx, f, a, false)
}
