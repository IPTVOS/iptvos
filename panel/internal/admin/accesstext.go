package admin

import (
	"context"
	"net/http"
	"slices"
	"strconv"
	"strings"
	"time"
	"unicode"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The access text: what "Copy access" on a line gives to pass on to the
// customer, written once per language with placeholders. The team writes the
// panel's, a reseller can write its own; a language nobody wrote a text for
// has a built-in one. Plain text; nothing is sent by the panel.
//
//	GET  /api/admin/access-text                  {langs, texts, inherited, apps, placeholders, max, max_apps, own}
//	PUT  /api/admin/access-text/{lang}           {body}: the caller's text ("" = back to the inherited one);
//	                                             lang "apps": the panel's app links (the team)
//	POST /api/admin/access-text/{lang}/preview   {body, apps?} → {text}: filled in for an invented line (apps: the
//	                                             app links as typed, the team)
//
// The text of a line is part of GET /api/admin/lines/{id}/access, which
// decides who reads the line's password (lineAccess).
func (h *Handler) registerAccessText(mux *http.ServeMux) {
	mux.HandleFunc("GET /api/admin/access-text", h.guard.ProtectAny(h.getAccessText))
	mux.HandleFunc("PUT /api/admin/access-text/{lang}", h.guard.ProtectAny(h.putAccessText))
	mux.HandleFunc("POST /api/admin/access-text/{lang}/preview", h.guard.ProtectAny(h.previewAccessText))
}

const (
	maxAccessText = 2000 // characters
	maxAccessApps = 500
)

// accessPlaceholders are written {name} in the text.
var accessPlaceholders = []string{"server", "username", "password", "m3u", "portal", "expiry", "package", "apps"}

// fillAccess puts the values into the text. A line of the text that has
// placeholders and all of them are empty is left out: one text serves lines
// with a user name and MAG lines, with and without an end date.
func fillAccess(text string, vals map[string]string) string {
	pairs := make([]string, 0, 2*len(accessPlaceholders))
	for _, k := range accessPlaceholders {
		pairs = append(pairs, "{"+k+"}", vals[k])
	}
	fill := strings.NewReplacer(pairs...) // in one pass: a value is never read as a placeholder
	var out []string
	for _, line := range strings.Split(text, "\n") {
		used, filled := false, false
		for _, k := range accessPlaceholders {
			if strings.Contains(line, "{"+k+"}") {
				used, filled = true, filled || vals[k] != ""
			}
		}
		if !used || filled {
			out = append(out, strings.TrimRight(fill.Replace(line), " \t"))
		}
	}
	return strings.TrimSpace(strings.Join(out, "\n"))
}

// cleanAccessText: plain text of at most max characters; ok false: too long
// or not text.
func cleanAccessText(s string, max int) (string, bool) {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\r", ""))
	if !utf8.ValidString(s) || utf8.RuneCountInString(s) > max {
		return "", false
	}
	for _, c := range s {
		if unicode.IsControl(c) && c != '\n' && c != '\t' {
			return "", false
		}
	}
	return s, true
}

// accessAccount is whose text the caller writes and reads first: a
// reseller's own, the panel's (nil) for the team.
func accessAccount(r *http.Request) *int64 {
	if p := principal(r); !p.IsStaff() {
		id := p.ID()
		return &id
	}
	return nil
}

// accessLang is lang when the panel has it, else the panel's language.
func (h *Handler) accessLang(lang string) string {
	if slices.Contains(h.b.Supported(), lang) {
		return lang
	}
	return h.set.Get().DefaultLang
}

// accessTextFor is the text for account's lines in lang: its own, else the
// panel's, else the built-in one; and the panel's app links.
func (h *Handler) accessTextFor(ctx context.Context, account *int64, lang string) (text, apps string, err error) {
	panel, err := h.st.AccessTexts(ctx, nil)
	if err != nil {
		return "", "", err
	}
	if account != nil {
		own, err := h.st.AccessTexts(ctx, account)
		if err != nil {
			return "", "", err
		}
		text = own[lang]
	}
	if text == "" {
		text = panel[lang]
	}
	if text == "" {
		text = h.b.T(lang, "admin.at_default")
	}
	return text, panel[store.AccessApps], nil
}

func (h *Handler) getAccessText(w http.ResponseWriter, r *http.Request) {
	account := accessAccount(r)
	panel, err := h.st.AccessTexts(r.Context(), nil)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	texts := panel
	if account != nil {
		if texts, err = h.st.AccessTexts(r.Context(), account); err != nil {
			h.fail(w, r, err)
			return
		}
	}
	own, inherited := map[string]string{}, map[string]string{}
	for _, l := range h.b.Supported() {
		own[l] = texts[l]
		if inherited[l] = h.b.T(l, "admin.at_default"); account != nil && panel[l] != "" {
			inherited[l] = panel[l]
		}
	}
	out := map[string]any{"langs": h.b.Supported(), "texts": own, "inherited": inherited, "placeholders": accessPlaceholders,
		"max": maxAccessText, "max_apps": maxAccessApps, "own": account != nil}
	if account == nil {
		out["apps"] = panel[store.AccessApps]
	}
	httpx.JSON(w, http.StatusOK, out)
}

// accessTextIn reads {body} for the path's language, and for the preview
// {apps}: the app links as typed (the team). ok false: answered.
func (h *Handler) accessTextIn(w http.ResponseWriter, r *http.Request, preview bool) (lang, body string, apps *string, ok bool) {
	lang = r.PathValue("lang")
	max, team := maxAccessText, accessAccount(r) == nil
	switch {
	case lang == store.AccessApps && team && !preview:
		max = maxAccessApps
	case !slices.Contains(h.b.Supported(), lang):
		h.badRequest(w, r, "unknown language")
		return "", "", nil, false
	}
	var in struct {
		Body string  `json:"body"`
		Apps *string `json:"apps"`
	}
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return "", "", nil, false
	}
	body, fits := cleanAccessText(in.Body, max)
	if fits && in.Apps != nil && preview && team {
		var links string
		links, fits = cleanAccessText(*in.Apps, maxAccessApps)
		apps, max = &links, maxAccessApps
	}
	if !fits {
		httpx.Error(w, r, h.b, http.StatusBadRequest, "error.access_text", "max", strconv.Itoa(max))
		return "", "", nil, false
	}
	return lang, body, apps, true
}

func (h *Handler) putAccessText(w http.ResponseWriter, r *http.Request) {
	lang, body, _, ok := h.accessTextIn(w, r, false)
	if !ok {
		return
	}
	if err := h.st.SetAccessText(r.Context(), accessAccount(r), lang, body); err != nil {
		h.fail(w, r, err)
		return
	}
	w.WriteHeader(http.StatusNoContent)
}

// previewAccessText fills the text in for a line that does not exist.
func (h *Handler) previewAccessText(w http.ResponseWriter, r *http.Request) {
	lang, body, typed, ok := h.accessTextIn(w, r, true)
	if !ok {
		return
	}
	text, apps, err := h.accessTextFor(r.Context(), accessAccount(r), lang)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	if body != "" {
		text = body
	}
	if typed != nil {
		apps = *typed
	}
	base, err := h.lineBase(r, &store.User{OwnerID: accessAccount(r)})
	if err != nil {
		h.fail(w, r, err)
		return
	}
	v := h.set.Get()
	vals := map[string]string{"server": base, "username": "example-line", "password": "Example-Pass-123",
		"portal": v.MagPortalBase(base) + "/c/", "expiry": time.Now().In(v.Location()).AddDate(0, 0, 30).Format(time.DateOnly),
		"package": h.b.T(lang, "admin.at_example_package"), "apps": apps}
	vals["m3u"] = v.PlaylistURL(base, vals["username"], vals["password"], "m3u_plus", "ts")
	httpx.JSON(w, http.StatusOK, map[string]string{"text": fillAccess(text, vals)})
}

// lineAccessText is the access text of line u for the caller; vals are the
// line's server, login, list and portal as lineAccess gives them.
func (h *Handler) lineAccessText(r *http.Request, u *store.User, vals map[string]string) (string, error) {
	lang := h.accessLang(u.LangPreference)
	text, apps, err := h.accessTextFor(r.Context(), accessAccount(r), lang)
	if err != nil {
		return "", err
	}
	vals["apps"] = apps
	if u.ExpDate != nil {
		vals["expiry"] = u.ExpDate.In(h.set.Get().Location()).Format(time.DateOnly)
	}
	if u.PackageID != nil {
		if p, err := h.st.PackageByID(r.Context(), *u.PackageID); err == nil {
			vals["package"] = p.Name
		}
	}
	return fillAccess(text, vals), nil
}
