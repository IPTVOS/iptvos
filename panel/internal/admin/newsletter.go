package admin

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"errors"
	"fmt"
	"html"
	"math/rand/v2"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"time"
	"unicode/utf8"

	"github.com/IPTVOS/iptvos/panel/internal/emailhtml"
	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The panel's newsletter: an e-mail – written in the editor or as plain text
// – to the panel's own customers who agreed to it, nobody else (no list can
// be brought in), each with a one-click unsubscribe link. Audiences narrow it
// (active lines, expired, trial only, no line yet); it goes out at once or at
// a time. The panel counts opens (a pixel) and clicks (its links lead through
// the panel) itself.
//
//	GET    /api/admin/newsletters                 list, the mail state
//	GET    /api/admin/newsletters/audience        ?lang=&audience= how many it reaches
//	GET    /api/admin/newsletters/{id}            one with its numbers
//	POST   /api/admin/newsletters                 new draft
//	PUT    /api/admin/newsletters/{id}            change a draft (a scheduled one goes back to draft)
//	DELETE /api/admin/newsletters/{id}            delete a draft
//	POST   /api/admin/newsletters/preview         the e-mail of a draft {…} with example values
//	POST   /api/admin/newsletters/{id}/test       to the signed-in admin's own address
//	POST   /api/admin/newsletters/{id}/send       start (or resume)
//	POST   /api/admin/newsletters/{id}/schedule   {at}
//	POST   /api/admin/newsletters/{id}/pause
//	GET    /api/n/o/{n}/{c}/{sig}                 the open pixel (public)
//	GET    /api/n/c/{n}/{c}/{sig}?u=              a tracked link (public, signed)
func (h *Handler) registerNewsletters(mux *http.ServeMux) {
	p := func(next http.HandlerFunc) http.HandlerFunc { return h.guard.Protect("admin", next) }
	mux.HandleFunc("GET /api/admin/newsletters", p(h.listNewsletters))
	mux.HandleFunc("GET /api/admin/newsletters/audience", p(func(w http.ResponseWriter, r *http.Request) {
		aud := r.URL.Query().Get("audience")
		if _, ok := store.NewsAudiences[aud]; !ok {
			aud = "all"
		}
		n, err := h.st.NewsAudience(r.Context(), r.URL.Query().Get("lang"), aud)
		if err != nil {
			h.fail(w, r, err)
			return
		}
		skipped, _ := h.st.NewsSkipped(r.Context(), r.URL.Query().Get("lang"), aud)
		httpx.JSON(w, http.StatusOK, map[string]int{"count": n, "skipped": skipped})
	}))
	mux.HandleFunc("GET /api/admin/newsletters/{id}", p(h.getNewsletter))
	mux.HandleFunc("POST /api/admin/newsletters", p(h.saveNewsletter))
	mux.HandleFunc("PUT /api/admin/newsletters/{id}", p(h.saveNewsletter))
	mux.HandleFunc("DELETE /api/admin/newsletters/{id}", p(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err := h.st.DeleteNewsletter(r.Context(), id); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/admin/newsletters/preview", p(func(w http.ResponseWriter, r *http.Request) {
		in, ok := h.readNewsletter(w, r)
		if !ok {
			return
		}
		n := &store.Newsletter{Subject: in.Subject, Body: in.Body, Format: in.Format, Preheader: in.Preheader}
		base := h.newsBase(r)
		msg := h.newsMessage(n, store.NewsRecipient{Email: "alex@example.com", Name: "Alex", Lang: i18n.LangFrom(r.Context())}, base, base+"/account/unsubscribe", "")
		httpx.JSON(w, http.StatusOK, map[string]string{"subject": msg.Subject, "html": msg.HTML, "text": msg.Text})
	}))
	mux.HandleFunc("POST /api/admin/newsletters/{id}/test", p(h.testNewsletter))
	mux.HandleFunc("POST /api/admin/newsletters/{id}/send", p(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if !h.mailOK() {
			httpx.Error(w, r, h.b, http.StatusBadRequest, "error.bad_request", "detail", "e-mail is not set up")
			return
		}
		if err := h.st.StartNewsletter(r.Context(), id, h.newsBase(r)); err != nil {
			h.fail(w, r, err)
			return
		}
		h.newsKick()
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/admin/newsletters/{id}/schedule", p(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		var in struct {
			At time.Time `json:"at"`
		}
		if err := decode(w, r, &in); err != nil || in.At.Before(time.Now().Add(time.Minute)) || in.At.After(time.Now().AddDate(0, 6, 0)) {
			h.badRequest(w, r, "a time from now to six months ahead")
			return
		}
		if !h.mailOK() {
			h.badRequest(w, r, "e-mail is not set up")
			return
		}
		if err := h.st.ScheduleNewsletter(r.Context(), id, in.At, h.newsBase(r)); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	mux.HandleFunc("POST /api/admin/newsletters/{id}/pause", p(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err := h.st.PauseNewsletter(r.Context(), id, "paused by "+principalName(r)); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	// the panel's own templates: a newsletter saved to start the next ones from
	mux.HandleFunc("GET /api/admin/newsletter-templates", p(func(w http.ResponseWriter, r *http.Request) {
		list, err := h.st.NewsletterTemplates(r.Context())
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusOK, list)
	}))
	mux.HandleFunc("POST /api/admin/newsletter-templates", p(func(w http.ResponseWriter, r *http.Request) {
		var in struct {
			Name      string `json:"name"`
			Subject   string `json:"subject"`
			Preheader string `json:"preheader"`
			Body      string `json:"body"`
			Format    string `json:"format"`
		}
		if err := decode(w, r, &in); err != nil {
			h.badRequest(w, r, err.Error())
			return
		}
		in.Name = strings.TrimSpace(in.Name)
		if in.Name == "" || utf8.RuneCountInString(in.Name) > 80 || strings.TrimSpace(in.Body) == "" || len(in.Body) > 300_000 || utf8.RuneCountInString(in.Subject) > 200 || utf8.RuneCountInString(in.Preheader) > 200 {
			h.badRequest(w, r, "a name (at most 80 characters) and a text are needed")
			return
		}
		if in.Format != "text" {
			in.Format = "html"
		}
		id, err := h.st.SaveNewsletterTemplate(r.Context(), store.NewsletterTemplate{Name: in.Name, Subject: strings.TrimSpace(in.Subject), Preheader: strings.TrimSpace(in.Preheader),
			Body: in.Body, Format: in.Format, CreatedBy: principalName(r)})
		if err != nil {
			h.fail(w, r, err)
			return
		}
		httpx.JSON(w, http.StatusCreated, map[string]int64{"id": id})
	}))
	mux.HandleFunc("DELETE /api/admin/newsletter-templates/{id}", p(func(w http.ResponseWriter, r *http.Request) {
		id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
		if err := h.st.DeleteNewsletterTemplate(r.Context(), id); err != nil {
			h.fail(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	}))
	// tracking: public, signed with a key of the panel's own
	mux.HandleFunc("GET /api/n/o/{n}/{c}/{sig}", h.newsPixel)
	mux.HandleFunc("GET /api/n/c/{n}/{c}/{sig}", h.newsClick)
}

func principalName(r *http.Request) string {
	if p := principal(r); p != nil && p.Admin != nil {
		return p.Admin.Username
	}
	return "api"
}

// newsBase: the panel address for the links of a newsletter.
func (h *Handler) newsBase(r *http.Request) string {
	if h.cfg.PublicURL != "" {
		return h.cfg.PublicURL
	}
	if u := strings.TrimRight(h.set.Get().PanelURL, "/"); u != "" {
		return u
	}
	return httpx.Scheme(r) + "://" + r.Host
}

func (h *Handler) listNewsletters(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	list, err := h.st.Newsletters(ctx)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	all, _ := h.st.NewsAudience(ctx, "", "all")
	httpx.JSON(w, http.StatusOK, map[string]any{"newsletters": list, "audience": map[string]int{"": all}, "mail": h.mailOK(), "langs": h.b.Supported()})
}

// getNewsletter: one with its numbers.
func (h *Handler) getNewsletter(w http.ResponseWriter, r *http.Request) {
	ctx := r.Context()
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err := h.st.NewsletterByID(ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	stats, err := h.st.NewsletterStats(ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	unsent, err := h.st.NewsletterUnsent(ctx, id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	audience, _ := h.st.NewsAudience(ctx, n.Lang, n.Audience)
	httpx.JSON(w, http.StatusOK, map[string]any{"newsletter": n, "stats": stats, "unsent": unsent, "audience": audience})
}

type newsInput struct {
	Subject   string `json:"subject"`
	Body      string `json:"body"`
	Lang      string `json:"lang"`
	Format    string `json:"format"`
	Preheader string `json:"preheader"`
	Audience  string `json:"audience"`
	Track     *bool  `json:"track"`
}

func (h *Handler) readNewsletter(w http.ResponseWriter, r *http.Request) (store.NewsletterInput, bool) {
	var in newsInput
	if err := decode(w, r, &in); err != nil {
		h.badRequest(w, r, err.Error())
		return store.NewsletterInput{}, false
	}
	out := store.NewsletterInput{Subject: strings.TrimSpace(in.Subject), Body: strings.TrimSpace(in.Body), Lang: in.Lang, Format: in.Format,
		Preheader: strings.TrimSpace(in.Preheader), Audience: in.Audience, Track: in.Track == nil || *in.Track}
	if out.Format != "html" {
		out.Format = "text"
	}
	if out.Audience == "" {
		out.Audience = "all"
	}
	switch {
	case out.Subject == "" || utf8.RuneCountInString(out.Subject) > 200 || strings.ContainsAny(out.Subject, "\r\n"):
		h.badRequest(w, r, "a subject of at most 200 characters is needed")
	case out.Body == "" || len(out.Body) > 300_000:
		h.badRequest(w, r, "a text is needed (at most 300 KB)")
	case utf8.RuneCountInString(out.Preheader) > 200:
		h.badRequest(w, r, "the preheader: at most 200 characters")
	case out.Lang != "" && h.b.Match(out.Lang) != out.Lang:
		h.badRequest(w, r, "unsupported language")
	default:
		if _, ok := store.NewsAudiences[out.Audience]; !ok {
			h.badRequest(w, r, "unknown audience")
			return out, false
		}
		return out, true
	}
	return out, false
}

func (h *Handler) saveNewsletter(w http.ResponseWriter, r *http.Request) {
	in, ok := h.readNewsletter(w, r)
	if !ok {
		return
	}
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err := h.st.SaveNewsletter(r.Context(), id, in, principalName(r))
	if err != nil {
		h.fail(w, r, err)
		return
	}
	status := http.StatusOK
	if id == 0 {
		status = http.StatusCreated
	}
	httpx.JSON(w, status, n)
}

func (h *Handler) testNewsletter(w http.ResponseWriter, r *http.Request) {
	id, _ := strconv.ParseInt(r.PathValue("id"), 10, 64)
	n, err := h.st.NewsletterByID(r.Context(), id)
	if err != nil {
		h.fail(w, r, err)
		return
	}
	p := principal(r)
	if p == nil || p.Admin == nil || p.Admin.Email == "" {
		h.badRequest(w, r, "your account has no e-mail address")
		return
	}
	if !h.mailOK() {
		h.badRequest(w, r, "e-mail is not set up")
		return
	}
	base := h.newsBase(r)
	msg := h.newsMessage(n, store.NewsRecipient{Email: p.Admin.Email, Name: p.Admin.Username, Lang: i18n.LangFrom(r.Context())}, base, base+"/account", "")
	msg.Unsubscribe = "" // a test is not marketing: no quota used, no unsubscribing the admin
	msg.Subject = "[Test] " + msg.Subject
	if err := h.mail.Send(r.Context(), msg); err != nil {
		httpx.JSON(w, http.StatusOK, map[string]any{"ok": false, "error": err.Error()})
		return
	}
	httpx.JSON(w, http.StatusOK, map[string]any{"ok": true, "to": p.Admin.Email})
}

var newsLinkRe = regexp.MustCompile(`https?://[^\s<]+`)
var hrefRe = regexp.MustCompile(`href="(https?://[^"]+)"`)
var newsColor = regexp.MustCompile(`^#[0-9a-fA-F]{6}$`)

// newsVars: the placeholders of a newsletter ({{name}}, {{name|there}} …).
func (h *Handler) newsVars(rc store.NewsRecipient, base string) map[string]string {
	return map[string]string{"name": rc.Name, "email": rc.Email, "panel_name": h.set.Get().ServerName, "shop_url": base + "/shop", "account_url": base + "/account"}
}

// newsMessage: the e-mail for one customer – the panel's frame, the text,
// the unsubscribe line; track ("" none) is the customer's tracking path.
func (h *Handler) newsMessage(n *store.Newsletter, rc store.NewsRecipient, base, unsubPage, track string) mailer.Message {
	lang := h.b.Resolve(rc.Lang, "", "")
	set := h.set.Get()
	name := set.ServerName
	vars := h.newsVars(rc, base)
	footer := h.b.T(lang, "mail.news_footer", "name", name)
	stop := h.b.T(lang, "mail.news_unsubscribe")
	var bodyHTML, text string
	if n.Format == "html" {
		bodyHTML, text = emailhtml.Clean(n.Body)
	} else {
		var b strings.Builder
		for _, para := range strings.Split(strings.ReplaceAll(n.Body, "\r\n", "\n"), "\n\n") {
			if para = strings.TrimSpace(para); para == "" {
				continue
			}
			esc := newsLinkRe.ReplaceAllStringFunc(html.EscapeString(para), func(u string) string {
				link := u
				for _, end := range []string{"&#34;", "&#39;", "&gt;"} { // the text is escaped already
					link, _, _ = strings.Cut(link, end)
				}
				link = strings.TrimRight(link, ".,:!?)") // the sentence's, not the address's
				if strings.Contains(link, "(") && strings.HasPrefix(u[len(link):], ")") {
					link += ")"
				}
				return `<a href="` + link + `" style="color:#2563eb">` + link + `</a>` + u[len(link):]
			})
			fmt.Fprintf(&b, `<p style="margin:0 0 14px;font-size:15px;line-height:1.6">%s</p>`, strings.ReplaceAll(esc, "\n", "<br>"))
		}
		bodyHTML, text = b.String(), n.Body
	}
	bodyHTML = emailhtml.Merge(bodyHTML, vars, true)
	text = emailhtml.Merge(text, vars, false)
	color := set.PortalColor
	if !newsColor.MatchString(color) {
		color = "#3b82f6"
	}
	bodyHTML = strings.ReplaceAll(bodyHTML, "#2563eb", color) // links and buttons in the panel's colour
	if track != "" {                                          // the links lead through the panel (counted), the pixel counts the open
		bodyHTML = hrefRe.ReplaceAllStringFunc(bodyHTML, func(m string) string {
			u := html.UnescapeString(hrefRe.FindStringSubmatch(m)[1])
			return `href="` + html.EscapeString(h.newsLink(base, track, u)) + `"`
		})
		bodyHTML += `<img src="` + html.EscapeString(base+"/api/n/o/"+track) + `" width="1" height="1" alt="" style="display:block;border:0">`
	}
	esc := html.EscapeString
	var b strings.Builder
	b.WriteString(`<!doctype html><html><head><meta charset="utf-8"><meta name="viewport" content="width=device-width,initial-scale=1"><meta name="color-scheme" content="light"></head>`)
	b.WriteString(`<body style="margin:0;background:#f4f5f7;font-family:-apple-system,Segoe UI,Roboto,Helvetica,Arial,sans-serif;color:#1b1d21">`)
	if n.Preheader != "" {
		fmt.Fprintf(&b, `<div style="display:none;max-height:0;overflow:hidden;opacity:0">%s%s</div>`, esc(emailhtml.Merge(n.Preheader, vars, false)), strings.Repeat("&#8204;&nbsp;", 40))
	}
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0"><tr><td align="center" style="padding:32px 12px">`)
	b.WriteString(`<table role="presentation" width="100%" cellpadding="0" cellspacing="0" style="max-width:600px;background:#ffffff;border:1px solid #e2e5e9;border-radius:14px"><tr><td style="padding:28px">`)
	if logo := set.PortalLogo; strings.HasPrefix(logo, "https://") {
		fmt.Fprintf(&b, `<img src="%s" alt="%s" style="max-height:40px;max-width:200px;margin:0 0 22px;display:block">`, esc(logo), esc(name))
	} else {
		fmt.Fprintf(&b, `<p style="margin:0 0 22px;font-size:16px;font-weight:700;color:%s">%s</p>`, color, esc(name))
	}
	b.WriteString(bodyHTML)
	b.WriteString(`</td></tr></table>`)
	fmt.Fprintf(&b, `<p style="font-size:12px;color:#6b7280;margin:16px 0 0;max-width:600px">%s <a href="%s" style="color:#6b7280">%s</a></p>`, esc(footer), esc(unsubPage), esc(stop))
	b.WriteString(`</td></tr></table></body></html>`)
	text += "\n\n--\n" + footer + "\n" + stop + ": " + unsubPage
	return mailer.Message{Category: "newsletter", To: rc.Email, Subject: emailhtml.Merge(n.Subject, vars, false), Text: text, HTML: b.String()}
}

// ---- tracking ------------------------------------------------------------------------------

// newsSig signs a tracking path (and a link's target) with a key of the panel's own.
func (h *Handler) newsSig(parts ...string) string {
	key := hmac.New(sha256.New, []byte(h.cfg.SecretKey))
	key.Write([]byte("newsletter-tracking"))
	m := hmac.New(sha256.New, key.Sum(nil))
	m.Write([]byte(strings.Join(parts, "|")))
	return base64.RawURLEncoding.EncodeToString(m.Sum(nil)[:12])
}

// newsTrack: the path part of one recipient's pixel ("<n>/<c>/<sig>").
func (h *Handler) newsTrack(newsletter, customer int64) string {
	n, c := strconv.FormatInt(newsletter, 10), strconv.FormatInt(customer, 10)
	return n + "/" + c + "/" + h.newsSig("o", n, c)
}

func (h *Handler) newsLink(base, track, target string) string {
	parts := strings.SplitN(track, "/", 3)
	if len(parts) != 3 {
		return target
	}
	return base + "/api/n/c/" + parts[0] + "/" + parts[1] + "/" + h.newsSig("c", parts[0], parts[1], target) + "?u=" + url.QueryEscape(target)
}

// a transparent 1×1 GIF
var pixelGIF, _ = base64.StdEncoding.DecodeString("R0lGODlhAQABAIAAAAAAAP///yH5BAEAAAAALAAAAAABAAEAAAIBRAA7")

func (h *Handler) newsPixel(w http.ResponseWriter, r *http.Request) {
	n, c, sig := r.PathValue("n"), r.PathValue("c"), r.PathValue("sig")
	if hmac.Equal([]byte(sig), []byte(h.newsSig("o", n, c))) {
		nid, _ := strconv.ParseInt(n, 10, 64)
		cid, _ := strconv.ParseInt(c, 10, 64)
		h.st.NewsOpened(r.Context(), nid, cid)
	}
	w.Header().Set("Content-Type", "image/gif")
	w.Header().Set("Cache-Control", "no-store, private")
	_, _ = w.Write(pixelGIF)
}

func (h *Handler) newsClick(w http.ResponseWriter, r *http.Request) {
	n, c, sig, target := r.PathValue("n"), r.PathValue("c"), r.PathValue("sig"), r.URL.Query().Get("u")
	if !strings.HasPrefix(target, "https://") && !strings.HasPrefix(target, "http://") || !hmac.Equal([]byte(sig), []byte(h.newsSig("c", n, c, target))) {
		http.NotFound(w, r) // never an open redirect
		return
	}
	nid, _ := strconv.ParseInt(n, 10, 64)
	cid, _ := strconv.ParseInt(c, 10, 64)
	h.st.NewsClicked(r.Context(), nid, cid)
	http.Redirect(w, r, target, http.StatusFound)
}

// ---- sending -----------------------------------------------------------------------------

// RunNewsletters sends the newsletters going out, a few at a time, until ctx ends.
func (h *Handler) RunNewsletters(ctx context.Context) {
	t := time.NewTicker(time.Minute)
	defer t.Stop()
	for {
		h.sendNewsletters(ctx)
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		case <-h.newsWake:
		}
	}
}

func (h *Handler) newsKick() {
	if h.newsWake != nil {
		select {
		case h.newsWake <- struct{}{}:
		default:
		}
	}
}

// The pace of a newsletter: a round a minute, 30 recipients a second apart
// (with a little randomness – never a flood).
const (
	newsBatch = 30
)

func (h *Handler) sendNewsletters(ctx context.Context) {
	if err := h.st.SettleNewsSends(ctx); err != nil {
		return // no database: nothing goes out unrecorded
	}
	if !h.mailOK() {
		return
	}
	list, err := h.st.SendingNewsletters(ctx)
	if err != nil || len(list) == 0 {
		return
	}
	share := max(1, newsBatch/len(list))
	for i := range list {
		h.sendNewsletter(ctx, &list[i], share)
	}
}

func (h *Handler) newsFailed(n *store.Newsletter, err error) {
	h.log.Warn("log.newsletter_failed", "id", strconv.FormatInt(n.ID, 10), "error", err.Error())
}

// newsBrake: a newsletter pauses after so many errors in a row, or after so
// many refused addresses while nobody has got it.
const newsBrake = 5

// newsRetry: after which time a recipient the newsletter failed for is tried once more.
const newsRetry = 10 * time.Minute

func (h *Handler) sendNewsletter(ctx context.Context, n *store.Newsletter, batch int) {
	rcs, err := h.st.NewsRecipients(ctx, n.ID, n.Lang, n.Audience, batch)
	if err != nil {
		return
	}
	if len(rcs) == 0 {
		if at, err := h.st.NewsNextTry(ctx, n.ID, n.Lang, n.Audience); err == nil && at != nil {
			h.st.NewsletterWait(ctx, n.ID, *at)
		} else if err == nil {
			h.st.FinishNewsletter(ctx, n.ID)
		}
		return
	}
	gap := time.Second
	fails, sent, down := 0, n.Sent, false
	refused := 0 // while nobody has got it
	if sent == 0 {
		st, err := h.st.NewsletterStats(ctx, n.ID)
		if err != nil {
			h.newsFailed(n, err)
			return
		}
		refused = st.Refused
	}
	allRefused := false
	var last error
	for _, rc := range rcs {
		if ctx.Err() != nil {
			return
		}
		if rc.Token == "" {
			if rc.Token, err = h.st.CustomerNewsToken(ctx, rc.ID); err != nil {
				continue
			}
		}
		track := ""
		if n.Track {
			track = h.newsTrack(n.ID, rc.ID)
		}
		unsub := "t=" + rc.Token + "&n=" + strconv.FormatInt(n.ID, 10)
		msg := h.newsMessage(n, rc, n.BaseURL, n.BaseURL+"/account/unsubscribe?"+unsub, track)
		msg.Unsubscribe = n.BaseURL + "/api/account/news/unsubscribe?" + unsub // one click (RFC 8058)
		// recorded before and after, also when the panel stops right now: nobody gets it twice
		if ok, err := h.st.ClaimNewsSend(ctx, n.ID, rc.ID); err != nil {
			h.newsFailed(n, err)
			return
		} else if !ok {
			continue
		}
		whole := context.WithoutCancel(ctx)
		id, err := h.mail.SendID(whole, msg)
		note := store.NewsSend{Newsletter: n.ID, Customer: rc.ID, State: "sent", MessageID: id}
		var limit *mailer.RateLimitError
		switch kind := mailer.FailureOf(err); {
		case err == nil:
			fails, down = 0, false
			sent++
		case errors.As(err, &limit): // nobody's fault: on from here later
			at := time.Now().Add(limit.RetryAfter)
			note.State, note.Error, note.TryAt, note.Uncounted = "failed", err.Error(), &at, true
		case kind == mailer.FailRecipient:
			note.State, note.Error = "refused", err.Error()
			refused++
			last = err
		case kind == mailer.FailUnclear:
			note.State, note.Error = "unclear", err.Error()
			fails++
			last = err
		default:
			at := time.Now().Add(newsRetry)
			note.State, note.Error, note.TryAt = "failed", err.Error(), &at
			note.Uncounted = kind == mailer.FailServer
			fails++
			last, down = err, down || note.Uncounted
		}
		if err := h.st.NoteNewsSend(whole, note); err != nil {
			h.newsFailed(n, err)
			return
		}
		if limit != nil {
			h.st.NewsletterWait(whole, n.ID, *note.TryAt)
			return
		}
		allRefused = sent == 0 && refused >= max(newsBrake, 2*n.RefusedOK)
		if fails >= newsBrake || allRefused {
			break
		}
		// spread out: the gap with ±30 % chance, so the e-mails come like a person's, not a machine's
		select {
		case <-ctx.Done():
			return
		case <-time.After(gap*7/10 + time.Duration(rand.Int64N(int64(gap)*6/10+1))):
		}
	}
	// the mail server, not the few addresses: five in a row, or not one got it
	if fails >= newsBrake || allRefused || (fails > 0 && (sent == 0 || (down && fails == len(rcs)))) {
		_ = h.st.PauseNewsletter(ctx, n.ID, "e-mail errors: "+last.Error())
	}
}
