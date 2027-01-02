package xtream

import (
	"net/http"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/cards"
	"github.com/IPTVOS/iptvos/panel/internal/clientip"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Cards over the picture for players that draw them themselves: the web
// player, the box portal, and apps that use the line API.
//
//	GET /api/line/cards?channel=<id>   → {"card": null | {id, text, address?, seconds, position}}
//
// A player asks when a live channel starts and about once a minute while it
// plays, and shows the text it gets for `seconds` at `position` (bottom, top,
// center, top-left, top-right, bottom-left, bottom-right) without touching
// playback. A card is handed out once: it counts as seen. While a line's
// player asks, the stream servers do not move that line to a copy of the
// channel for the same card.

// SetCards enables the cards of the line API; country returns the country of
// an address ("" when unknown, nil: never known).
func (h *Handler) SetCards(svc *cards.Service, country func(ip string) string) {
	h.cards, h.cardCountry = svc, country
}

func (h *Handler) lineCards(w http.ResponseWriter, r *http.Request, u *store.User) {
	var c *cards.PlayerCard
	if h.cards != nil {
		where := cards.Where{Channel: atoi64(r.Form.Get("channel"))}
		if h.cardCountry != nil {
			where.Country = h.cardCountry(clientip.From(r).IP)
		}
		c = h.cards.ForPlayer(r.Context(), u.ID, where, time.Now())
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"card": c})
}
