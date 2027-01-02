package admin

import (
	"context"
	"errors"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/panel/internal/cards"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Cards over the picture (Customers & sales › On-screen messages): announcements and the renewal
// reminder that viewers see for a few seconds on top of a live channel.
//
//	GET    /api/admin/cards            {cards, settings, off, reminder: {viewers, shows}, servers: {can, cannot}, names}
//	POST   /api/admin/cards            an announcement
//	PUT    /api/admin/cards/{id}
//	DELETE /api/admin/cards/{id}
//	PUT    /api/admin/cards/settings   {settings, off: {lines: [username], packages: [id], resellers: [id]}}
//	GET    /api/admin/cards/channels   ?q= live channels by name, for an audience
//	GET    /api/admin/cards/preview    ?text=&address=&position= → a picture (PNG) of a channel with the card
//	POST   /api/admin/cards/show       {card (0: the reminder), line: username} → {id, watching, can}: the line sees it at its next chance
//	GET    /api/admin/cards/show/{id}  what became of it on line id {state, reason}
//	GET    /api/admin/cards/own        a reseller's own reminder text and address {allowed, texts, url, inherited: {texts, url, position}}
//	PUT    /api/admin/cards/own        {texts, url}

// CardEngine is what the cards page asks the stream engine.
type CardEngine interface {
	CardServers() (can, cannot int)
	CardWatching(line int64) (watching, can bool)
}

// SetCards enables the cards (engine nil: no stream engine).
func (h *Handler) SetCards(svc *cards.Service, engine CardEngine) {
	h.cards, h.cardEngine = svc, engine
}

func (h *Handler) registerCards(mux *http.ServeMux) {
	staff := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("viewer", f) }
	admin := func(f http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", f) }
	mux.HandleFunc("GET /api/admin/cards", staff(h.listCards))
	mux.HandleFunc("POST /api/admin/cards", admin(h.saveCard))
	mux.HandleFunc("PUT /api/admin/cards/{id}", admin(h.saveCard))
	mux.HandleFunc("DELETE /api/admin/cards/{id}", admin(h.deleteCard))
	mux.HandleFunc("PUT /api/admin/cards/settings", admin(h.saveCardSettings))
	mux.HandleFunc("GET /api/admin/cards/channels", staff(h.cardChannels))
	mux.HandleFunc("GET /api/admin/cards/preview", h.guard.ProtectAny(h.previewCard))
	mux.HandleFunc("POST /api/admin/cards/show", admin(h.showCard))
	mux.HandleFunc("GET /api/admin/cards/show/{id}", admin(h.shownCard))
	mux.HandleFunc("GET /api/admin/cards/own", h.guard.ProtectAny(h.ownCardReminder))
	mux.HandleFunc("PUT /api/admin/cards/own", h.guard.ProtectAny(h.saveOwnCardReminder))
}

type cardOffView struct {
	Lines     []store.Named `json:"lines"`
	Packages  []int64       `json:"packages"`
	Resellers []int64       `json:"resellers"`
}

type cardsView struct {
	Cards    []store.Card   `json:"cards"`
	Settings cards.Settings `json:"settings"`
	Off      cardOffView    `json:"off"`
	Reminder struct {
		Viewers int64 `json:"viewers"`
		Shows   int64 `json:"shows"`
	} `json:"reminder"`
	Own     []cardOwnView `json:"own"` // the resellers' reminders
	Servers struct {
		Can    int `json:"can"`
		Cannot int `json:"cannot"`
	} `json:"servers"`
	Max int `json:"max"` // announcements at most
	// Names for the pickers: every server and reseller, and the channels the announcements name.
	Names struct {
		Servers   []store.Named `json:"servers"`
		Resellers []store.Named `json:"resellers"`
		Channels  []store.Named `json:"channels"`
	} `json:"names"`
}

// cardOwnView is a reseller's own reminder as the operator sees it.
type cardOwnView struct {
	ID      int64             `json:"id"`
	Name    string            `json:"name"`
	Allowed bool              `json:"allowed"` // without the right its lines see the operator's
	Texts   map[string]string `json:"texts"`
	URL     string            `json:"url"`
}

// cardOwn lists the resellers' own reminders by name.
func (h *Handler) cardOwn(ctx context.Context, resellers []store.Named) ([]cardOwnView, error) {
	all, err := h.st.CardOwnReminders(ctx)
	if err != nil {
		return nil, err
	}
	out := []cardOwnView{}
	for _, n := range resellers {
		if o, ok := all[n.ID]; ok {
			if o.Texts == nil {
				o.Texts = map[string]string{}
			}
			out = append(out, cardOwnView{ID: n.ID, Name: n.Name, Allowed: h.cards.MayOwn(ctx, n.ID), Texts: o.Texts, URL: o.URL})
		}
	}
	return out, nil
}

func (h *Handler) cardsView(ctx context.Context) (*cardsView, error) {
	var v cardsView
	var err error
	if v.Cards, err = h.st.Cards(ctx); err != nil {
		return nil, err
	}
	if v.Settings, err = h.cards.Settings(ctx); err != nil {
		return nil, err
	}
	off, err := h.st.CardReminderOff(ctx)
	if err != nil {
		return nil, err
	}
	v.Off = cardOffView{Packages: off.Packages, Resellers: off.Resellers}
	if v.Off.Lines, err = h.st.LineNames(ctx, off.Lines); err != nil {
		return nil, err
	}
	if v.Names.Resellers, err = h.st.CardResellers(ctx); err != nil {
		return nil, err
	}
	if v.Own, err = h.cardOwn(ctx, v.Names.Resellers); err != nil {
		return nil, err
	}
	channels := []int64{}
	for _, c := range v.Cards {
		channels = append(channels, c.Audience.Channels...)
	}
	if v.Names.Channels, err = h.st.CardChannels(ctx, "", channels); err != nil {
		return nil, err
	}
	v.Names.Servers = []store.Named{}
	for id, name := range h.fpServerNames(ctx) {
		if n, err := strconv.ParseInt(id, 10, 64); err == nil {
			v.Names.Servers = append(v.Names.Servers, store.Named{ID: n, Name: name})
		}
	}
	slices.SortFunc(v.Names.Servers, func(a, b store.Named) int { return strings.Compare(a.Name, b.Name) })
	if v.Reminder.Viewers, v.Reminder.Shows, err = h.st.CardCount(ctx, cards.ReminderCard); err != nil {
		return nil, err
	}
	if h.cardEngine != nil {
		v.Servers.Can, v.Servers.Cannot = h.cardEngine.CardServers()
	}
	v.Max = store.CardsMax
	return &v, nil
}

func (h *Handler) listCards(w http.ResponseWriter, r *http.Request) {
	if h.cards == nil {
		http.NotFound(w, r)
		return
	}
	v, err := h.cardsView(r.Context())
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, v)
}

func (h *Handler) cardChannels(w http.ResponseWriter, r *http.Request) {
	list, err := h.st.CardChannels(r.Context(), strings.TrimSpace(r.URL.Query().Get("q")), nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, list)
}

// cardTexts checks the texts of a card: known languages, plain text of a
// length and with characters the card can show, that fit on it together
// with address. false = answered.
func (h *Handler) cardTexts(w http.ResponseWriter, r *http.Request, texts map[string]string, address string, needOne bool) (map[string]string, bool) {
	out := map[string]string{}
	for lang, t := range texts {
		if !slices.Contains(cards.Languages, lang) {
			h.badRequest(w, r, "texts: unknown language "+lang)
			return nil, false
		}
		t = store.CleanBoxText(t)
		if t == "" {
			continue
		}
		if utf8.RuneCountInString(t) > cards.TextMax {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_text_length", "n", strconv.Itoa(cards.TextMax))
			return nil, false
		}
		if m := cards.Missing(t); m != "" {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_text_glyphs", "chars", m)
			return nil, false
		}
		if _, err := cards.Draw(strings.ReplaceAll(t, "{days}", "30"), address); err != nil {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_text_long")
			return nil, false
		}
		out[lang] = t
	}
	if needOne && len(out) == 0 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_text_missing")
		return nil, false
	}
	return out, true
}

// cardAddress checks a renewal address: short, one word, drawable. It is
// shown as text, nobody can follow it from the picture.
func (h *Handler) cardAddress(w http.ResponseWriter, r *http.Request, s string) (string, bool) {
	s = strings.TrimSpace(store.CleanBoxText(s))
	if utf8.RuneCountInString(s) > cards.AddressMax || strings.ContainsAny(s, " \n") || cards.Missing(s) != "" {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_address", "n", strconv.Itoa(cards.AddressMax))
		return "", false
	}
	if s != "" {
		if _, err := cards.Draw("", s); err != nil {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_address", "n", strconv.Itoa(cards.AddressMax))
			return "", false
		}
	}
	return s, true
}

func cardIDs(list []int64) bool {
	return len(list) <= 500 && !slices.ContainsFunc(list, func(id int64) bool { return id <= 0 })
}

func (h *Handler) saveCard(w http.ResponseWriter, r *http.Request) {
	if h.cards == nil {
		http.NotFound(w, r)
		return
	}
	var in store.Card
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	in.ID = 0
	if r.PathValue("id") != "" {
		id, ok := pathID(r)
		if !ok {
			h.badRequest(w, r, "invalid id")
			return
		}
		in.ID = id
	}
	in.Name = strings.TrimSpace(store.CleanBoxText(strings.ReplaceAll(in.Name, "\n", " ")))
	if n := utf8.RuneCountInString(in.Name); n == 0 || n > 80 {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_name")
		return
	}
	texts, ok := h.cardTexts(w, r, in.Texts, "", true)
	if !ok {
		return
	}
	in.Texts = texts
	a := &in.Audience
	for i, c := range a.Countries {
		a.Countries[i] = strings.ToUpper(strings.TrimSpace(c))
	}
	switch {
	case in.PerDay < 1 || in.PerDay > 24:
		h.badRequest(w, r, "per_day: 1 to 24")
	case in.Seconds < card.MinSeconds || in.Seconds > card.MaxSeconds:
		h.badRequest(w, r, "seconds: 5 to 30")
	case !slices.Contains(card.Positions, in.Position):
		h.badRequest(w, r, "position: "+strings.Join(card.Positions, ", "))
	case in.StartsAt != nil && in.EndsAt != nil && !in.EndsAt.After(*in.StartsAt):
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_times")
	case !cardIDs(a.Packages) || !cardIDs(a.Bouquets) || !cardIDs(a.Resellers) || !cardIDs(a.Servers) || !cardIDs(a.Channels):
		h.badRequest(w, r, "audience: ids above 0, at most 500 of a kind")
	case len(a.Countries) > 250 || slices.ContainsFunc(a.Countries, func(c string) bool {
		return len(c) != 2 || c[0] < 'A' || c[0] > 'Z' || c[1] < 'A' || c[1] > 'Z'
	}):
		h.badRequest(w, r, "audience.countries: ISO codes of two letters")
	default:
		c, err := h.st.SaveCard(r.Context(), &in)
		if errors.Is(err, store.ErrCardsFull) {
			httpx.Error(w, r, h.b, http.StatusConflict, "error.cards_full", "n", strconv.Itoa(store.CardsMax))
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		h.cards.Changed()
		status := http.StatusOK
		if in.ID == 0 {
			status = http.StatusCreated
		}
		httpx.JSON(w, status, c)
	}
}

func (h *Handler) deleteCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || h.cards == nil {
		http.NotFound(w, r)
		return
	}
	if err := h.st.DeleteCard(r.Context(), id); err != nil {
		h.fail(w, r, err)
		return
	}
	h.cards.Changed()
	w.WriteHeader(http.StatusNoContent)
}

func (h *Handler) saveCardSettings(w http.ResponseWriter, r *http.Request) {
	if h.cards == nil {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Settings cards.Settings `json:"settings"`
		Off      struct {
			Lines     []string `json:"lines"`
			Packages  []int64  `json:"packages"`
			Resellers []int64  `json:"resellers"`
		} `json:"off"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	set := in.Settings
	rem := &set.Reminder
	addr, ok := h.cardAddress(w, r, rem.URL)
	if !ok {
		return
	}
	rem.URL = addr
	if rem.Texts, ok = h.cardTexts(w, r, rem.Texts, addr, false); !ok {
		return
	}
	slices.Sort(rem.Days)
	rem.Days = slices.Compact(rem.Days)
	slices.Reverse(rem.Days)
	if rem.Days == nil {
		rem.Days = []int{}
	}
	switch {
	case len(rem.Days) > 6 || slices.ContainsFunc(rem.Days, func(d int) bool { return d < 1 || d > 60 }):
		h.badRequest(w, r, "days: up to 6 values from 1 to 60")
		return
	case rem.Enabled && len(rem.Days) == 0:
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_days")
		return
	case rem.Seconds < card.MinSeconds || rem.Seconds > card.MaxSeconds:
		h.badRequest(w, r, "seconds: 5 to 30")
		return
	case !slices.Contains(card.Positions, rem.Position):
		h.badRequest(w, r, "position: "+strings.Join(card.Positions, ", "))
		return
	case set.MaxVariants < 1 || set.MaxVariants > 8:
		h.badRequest(w, r, "max_variants: 1 to 8")
		return
	case !cardIDs(in.Off.Packages) || !cardIDs(in.Off.Resellers) || len(in.Off.Lines) > 500:
		h.badRequest(w, r, "off: at most 500 of a kind")
		return
	}
	lines := make([]int64, 0, len(in.Off.Lines))
	for _, name := range in.Off.Lines {
		u, err := h.st.UserByUsername(r.Context(), strings.TrimSpace(name))
		if errors.Is(err, store.ErrNotFound) {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_line_unknown", "name", name)
			return
		}
		if err != nil {
			h.fail(w, r, err)
			return
		}
		lines = append(lines, u.ID)
	}
	ctx := r.Context()
	for kind, ids := range map[string][]int64{"line": lines, "package": in.Off.Packages, "reseller": in.Off.Resellers} {
		if err := h.st.SetCardReminderOff(ctx, kind, ids); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if err := h.cards.SaveSettings(ctx, set); err != nil {
		h.fail(w, r, err)
		return
	}
	h.listCards(w, r)
}

// previewCard draws a card as a viewer sees it, over a sample picture.
func (h *Handler) previewCard(w http.ResponseWriter, r *http.Request) {
	q := r.URL.Query()
	in := struct{ Text, Address, Position string }{q.Get("text"), q.Get("address"), q.Get("position")}
	if !slices.Contains(card.Positions, in.Position) {
		in.Position = "bottom"
	}
	addr, ok := h.cardAddress(w, r, in.Address)
	if !ok {
		return
	}
	texts, ok := h.cardTexts(w, r, map[string]string{"en": in.Text}, addr, addr == "")
	if !ok {
		return
	}
	png, err := cards.Draw(strings.ReplaceAll(texts["en"], "{days}", "3"), addr)
	if err == nil {
		png, err = cards.Preview(png, in.Position)
	}
	if err != nil {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_text_long")
		return
	}
	w.Header().Set("Content-Type", "image/png")
	w.Header().Set("Cache-Control", "no-store")
	_, _ = w.Write(png)
}

// showCard makes a line see a card now: the operator's look at it on a
// line of its own. It is not counted.
func (h *Handler) showCard(w http.ResponseWriter, r *http.Request) {
	if h.cards == nil {
		http.NotFound(w, r)
		return
	}
	var in struct {
		Card int64  `json:"card"`
		Line string `json:"line"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	u, err := h.st.UserByUsername(r.Context(), strings.TrimSpace(in.Line))
	if errors.Is(err, store.ErrNotFound) {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.card_line_unknown", "name", in.Line)
		return
	}
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if in.Card != cards.ReminderCard {
		if _, err := h.st.Card(r.Context(), in.Card); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	if u.Kind == "restream" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.card_line_restream")
		return
	}
	if u.Status != "active" {
		httpx.Error(w, r, h.b, http.StatusConflict, "error.card_line_inactive")
		return
	}
	h.cards.Force(u.ID, in.Card, time.Now())
	out := struct {
		ID       int64 `json:"id"`
		Watching bool  `json:"watching"`
		Can      bool  `json:"can"` // the server it watches on can show cards
	}{ID: u.ID}
	if h.cardEngine != nil {
		out.Watching, out.Can = h.cardEngine.CardWatching(u.ID)
	}
	httpx.JSON(w, http.StatusOK, out)
}

// shownCard tells what became of "Show on a line now": waiting, sent, shown,
// clip, refused with the server's reason (card.Unfit…, card.Slow, "direct",
// "time", or FFmpeg's own words), or none.
func (h *Handler) shownCard(w http.ResponseWriter, r *http.Request) {
	id, ok := pathID(r)
	if !ok || h.cards == nil {
		http.NotFound(w, r)
		return
	}
	_, state, reason := h.cards.Look(id, time.Now())
	httpx.JSON(w, http.StatusOK, map[string]string{"state": state, "reason": reason})
}

type ownCardReminder struct {
	Allowed bool              `json:"allowed"`
	Texts   map[string]string `json:"texts"`
	URL     string            `json:"url"`
	// Inherited: what the account's lines see where it wrote nothing (no
	// address: they see none). For the page's preview.
	Inherited struct {
		Texts    map[string]string `json:"texts"`
		URL      string            `json:"url"`
		Position string            `json:"position"`
	} `json:"inherited"`
}

// inherit fills in what the operator's reminder gives a reseller's lines.
func (h *Handler) inherit(ctx context.Context, out *ownCardReminder) error {
	set, err := h.cards.Settings(ctx)
	if err != nil {
		return err
	}
	out.Inherited.Texts, out.Inherited.Position = set.Reminder.Texts, set.Reminder.Position
	if set.Reminder.URLForResellers {
		out.Inherited.URL = set.Reminder.URL
	}
	return nil
}

// cardsRight tells whether the caller is a reseller with the right "cards"
// and returns its account. false with account 0: not a reseller (answered).
func (h *Handler) cardsRight(w http.ResponseWriter, r *http.Request) (account int64, allowed, ok bool) {
	p := principal(r)
	if p.IsStaff() || p.Admin == nil || h.cards == nil { // the team writes the panel's reminder
		http.NotFound(w, r)
		return 0, false, false
	}
	rights, err := h.guard.Rights(r.Context(), p)
	if err != nil {
		h.fail(w, r, err)
		return 0, false, false
	}
	return p.Admin.ID, rights.Cards, true
}

func (h *Handler) ownCardReminder(w http.ResponseWriter, r *http.Request) {
	id, allowed, ok := h.cardsRight(w, r)
	if !ok {
		return
	}
	out := ownCardReminder{Allowed: allowed, Texts: map[string]string{}}
	if allowed {
		all, err := h.st.CardOwnReminders(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		if o, has := all[id]; has {
			out.URL = o.URL
			if o.Texts != nil {
				out.Texts = o.Texts
			}
		}
		if err := h.inherit(r.Context(), &out); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	httpx.JSON(w, http.StatusOK, out)
}

func (h *Handler) saveOwnCardReminder(w http.ResponseWriter, r *http.Request) {
	var in store.CardOwnReminder
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return
	}
	id, allowed, ok := h.cardsRight(w, r)
	if !ok {
		return
	}
	if !allowed {
		httpx.Error(w, r, h.b, http.StatusForbidden, "error.cards_right_off")
		return
	}
	addr, ok := h.cardAddress(w, r, in.URL)
	if !ok {
		return
	}
	texts, ok := h.cardTexts(w, r, in.Texts, addr, false)
	if !ok {
		return
	}
	if err := h.st.SetCardOwnReminder(r.Context(), id, store.CardOwnReminder{Texts: texts, URL: addr}); err != nil {
		h.fail(w, r, err)
		return
	}
	h.cards.Changed()
	out := ownCardReminder{Allowed: true, Texts: texts, URL: addr}
	if err := h.inherit(r.Context(), &out); err != nil {
		h.fail(w, r, err)
		return
	}
	httpx.JSON(w, http.StatusOK, out)
}
