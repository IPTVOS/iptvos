// Package notify delivers panel events – a server goes offline, a channel
// switches to its backup source, a new title request – to the operator over
// Telegram, e-mail or a webhook.
//
// Events are queued and sent in the background, so callers never wait for a
// slow API. The same event (same dedupe key) is sent at most once per window,
// and every channel has a rate limit: a burst of problems produces a few
// messages and a note about how many were held back, not a flood.
package notify

import (
	"bytes"
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"html"
	"io"
	"maps"
	"net/http"
	"net/url"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/alert"
	"github.com/IPTVOS/iptvos/panel/internal/i18n"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mailkit"
	"github.com/IPTVOS/iptvos/panel/internal/secure"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Event types, levels and the event itself: package alert (kept here under
// their old names).
const (
	TypeHealth   = alert.TypeHealth
	TypeStream   = alert.TypeStream
	TypeRequests = alert.TypeRequests
	TypeReports  = alert.TypeReports
	TypeSecurity = alert.TypeSecurity
	TypeLines    = alert.TypeLines
	TypeTickets  = alert.TypeTickets
	TypeBilling  = alert.TypeBilling

	LevelInfo     = alert.LevelInfo
	LevelWarning  = alert.LevelWarning
	LevelCritical = alert.LevelCritical
	LevelResolved = alert.LevelResolved
)

// Types lists every event type in display order.
var Types = alert.Types

// Event is one notification (alert.Event).
type Event = alert.Event

// Config of one channel (sealed as JSON).
type Config struct {
	BotToken string `json:"bot_token,omitempty"` // telegram
	ChatID   string `json:"chat_id,omitempty"`   // telegram
	To       string `json:"to,omitempty"`        // email, comma separated
	URL      string `json:"url,omitempty"`       // webhook
	Secret   string `json:"secret,omitempty"`    // webhook HMAC-SHA256 signature
}

const (
	queueSize     = 256
	defaultWindow = 30 * time.Minute
	burstPerChan  = 10               // messages per channel …
	burstWindow   = 10 * time.Minute // … within this window
)

type Service struct {
	st         *store.Store
	box        *secure.Box
	b          *i18n.Bundle
	log        *i18n.Logger
	mail       *mailer.Mailer
	serverName func() string // the panel's name (Settings › General)
	publicURL  string
	client     *http.Client
	telegram   string                          // API base, replaced in tests
	paths      func() (admin, reseller string) // panel access codes for links
	panelURL   func() string                   // the address the panel is opened under (settings)
	onHealth   atomic.Pointer[func(key string, args map[string]string, link string)]

	queue chan Event
	mu    sync.Mutex
	sent  map[string]time.Time // dedupe key -> last sent
	burst map[int][]time.Time  // channel -> recent sends
	held  map[int]int          // channel -> messages held back by the rate limit

	inc    *incidents // incidents.go
	remind atomic.Pointer[ReminderRules]
	dg     *digest // digest.go: the channel report
}

// SetPanelPaths gives the panel access codes for links in messages.
func (s *Service) SetPanelPaths(f func() (admin, reseller string)) { s.paths = f }

// SetPanelURL gives the address the team opens the panel under, for links
// where none is set on the server (PUBLIC_URL).
func (s *Service) SetPanelURL(f func() string) { s.panelURL = f }

// webURL is the panel's address for links in messages ("": not known).
func (s *Service) webURL() string {
	if s.publicURL == "" && s.panelURL != nil {
		return strings.TrimRight(s.panelURL(), "/")
	}
	return s.publicURL
}

func (s *Service) adminPath() string {
	if s.paths == nil {
		return "/admin"
	}
	a, _ := s.paths()
	return "/" + a
}

// accountPath is the panel of an account: resellers have their own.
func (s *Service) accountPath(role string) string {
	if s.paths == nil {
		return "/admin"
	}
	a, r := s.paths()
	if store.IsResellerRole(role) {
		return "/" + r
	}
	return "/" + a
}

func New(st *store.Store, box *secure.Box, b *i18n.Bundle, log *i18n.Logger, mail *mailer.Mailer, serverName func() string, publicURL string) *Service {
	return &Service{st: st, box: box, b: b, log: log, mail: mail, serverName: serverName, publicURL: strings.TrimRight(publicURL, "/"),
		client: &http.Client{Timeout: 10 * time.Second}, telegram: "https://api.telegram.org",
		queue: make(chan Event, queueSize), sent: map[string]time.Time{}, burst: map[int][]time.Time{}, held: map[int]int{},
		inc: &incidents{queue: make(chan Event, incidentQueue), open: map[string]bool{}},
		dg:  &digest{chans: map[string]*chanStat{}, listed: map[string]bool{}, on: true, day: map[string]*dayStat{}, daySince: time.Now()}}
}

// Notify queues an event; it never blocks (a full queue drops the event).
func (s *Service) Notify(ev Event) {
	if s == nil {
		return
	}
	if channelEvent(ev) { // one channel's problem: into the next report (digest.go)
		c := ev
		c.Repeat = c.Repeat || s.countedInWindow(ev)
		if s.count(c) {
			return
		}
	}
	s.trackIncident(ev) // also the repeats the dedupe window keeps from the channels
	if ev.Repeat {
		return
	}
	if ev.Dedupe != "" {
		w := ev.Window
		if w == 0 {
			w = defaultWindow
		}
		s.mu.Lock()
		if t, ok := s.sent[ev.Dedupe]; ok && time.Since(t) < w {
			s.mu.Unlock()
			return
		}
		s.sent[ev.Dedupe] = time.Now()
		for k, t := range s.sent { // keep the map small
			if time.Since(t) > 48*time.Hour {
				delete(s.sent, k)
			}
		}
		s.mu.Unlock()
		if s.st != nil && w > time.Hour { // a long window outlives a restart (an update, a move): kept in the database
			go func(key string) {
				ctx, cancel := context.WithTimeout(context.Background(), 10*time.Second)
				defer cancel()
				_ = s.st.NotifySentMark(ctx, key)
			}(ev.Dedupe)
		}
	}
	select {
	case s.queue <- ev:
	default:
		s.log.Warn("log.notify_dropped", "event", ev.Key)
	}
}

// Run delivers queued events until ctx ends (and keeps the incidents).
func (s *Service) Run(ctx context.Context) {
	if s.st != nil { // what was sent before the restart: the windows go on
		if sent, err := s.st.NotifySentLoad(ctx); err == nil {
			s.mu.Lock()
			for k, t := range sent {
				if cur, ok := s.sent[k]; !ok || t.After(cur) {
					s.sent[k] = t
				}
			}
			s.mu.Unlock()
		}
	}
	go s.runIncidents(ctx)
	go s.runDigest(ctx)
	for {
		select {
		case <-ctx.Done():
			return
		case ev := <-s.queue:
			s.deliver(ctx, ev)
		}
	}
}

func (s *Service) deliver(ctx context.Context, ev Event) {
	chans, err := s.st.ListNotifyChannels(ctx)
	if err != nil {
		return
	}
	for _, c := range chans {
		if !c.Enabled || !slices.Contains(c.Events, ev.Type) {
			continue
		}
		if len(ev.Only) > 0 && !slices.Contains(ev.Only, c.ID) {
			continue
		}
		if c.Kind == "email" && emailDaily(ev) { // e-mail: once a day (daily.go)
			continue
		}
		held, ok := s.allow(c.ID)
		if !ok {
			continue
		}
		msg := s.render(ev, held)
		err := s.sendTo(ctx, c, msg, ev)
		errText := ""
		if err != nil {
			errText = err.Error()
			s.log.Warn("log.notify_failed", "channel", c.Name, "error", errText)
		}
		_ = s.st.NotifyResult(ctx, c.ID, errText)
	}
}

// allow applies the per-channel rate limit and returns how many messages
// were held back since the last one that went out.
func (s *Service) allow(id int) (int, bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	recent := s.burst[id][:0]
	for _, t := range s.burst[id] {
		if time.Since(t) < burstWindow {
			recent = append(recent, t)
		}
	}
	if len(recent) >= burstPerChan {
		s.burst[id] = recent
		s.held[id]++
		return 0, false
	}
	s.burst[id] = append(recent, time.Now())
	held := s.held[id]
	s.held[id] = 0
	return held, true
}

// message is a rendered event.
type message struct {
	Title string // one line
	Link  string // absolute URL ("" when no public URL is known)
	Held  int
}

var levelIcon = map[string]string{LevelInfo: "ℹ️", LevelWarning: "⚠️", LevelCritical: "🔴", LevelResolved: "✅"}

// levelColor: the e-mail's colour (name and button).
var levelColor = map[string]string{LevelInfo: "#3b82f6", LevelWarning: "#d97706", LevelCritical: "#dc2626", LevelResolved: "#16a34a"}

func (s *Service) render(ev Event, held int) message {
	var args []string
	for k, v := range ev.Args {
		args = append(args, k, v)
	}
	m := message{Title: s.b.Event(s.b.Default(), ev.Key, args...), Held: held}
	if s.webURL() != "" && ev.Link != "" {
		m.Link = s.webURL() + s.adminPath() + ev.Link
	}
	return m
}

func (s *Service) heldText(n int) string {
	return s.b.T(s.b.Default(), "notify.held_back", "n", strconv.Itoa(n))
}

func (s *Service) sendTo(ctx context.Context, c store.NotifyChannel, m message, ev Event) error {
	cfg, err := s.config(c)
	if err != nil {
		return err
	}
	switch c.Kind {
	case "telegram":
		return s.sendTelegram(ctx, cfg, m, ev)
	case "email":
		return s.sendEmail(ctx, cfg, m, ev)
	case "webhook":
		return s.sendWebhook(ctx, cfg, m, ev)
	}
	return fmt.Errorf("unknown channel kind %q", c.Kind)
}

func (s *Service) config(c store.NotifyChannel) (Config, error) {
	var cfg Config
	plain, err := s.box.Open(c.ConfigEnc)
	if err != nil {
		return cfg, errors.New("channel config cannot be decrypted (SECRET_KEY changed?)")
	}
	err = json.Unmarshal([]byte(plain), &cfg)
	return cfg, err
}

// Seal turns a config into the stored form.
func (s *Service) Seal(cfg Config) (string, error) {
	b, err := json.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return s.box.Seal(string(b)), nil
}

// Open returns the config of a stored channel.
func (s *Service) Open(c store.NotifyChannel) (Config, error) { return s.config(c) }

func (s *Service) sendTelegram(ctx context.Context, cfg Config, m message, ev Event) error {
	text := levelIcon[ev.Level] + " <b>" + html.EscapeString(s.serverName()) + "</b>\n" + html.EscapeString(m.Title)
	if m.Held > 0 {
		text += "\n<i>" + html.EscapeString(s.heldText(m.Held)) + "</i>"
	}
	if m.Link != "" {
		text += "\n" + html.EscapeString(m.Link)
	}
	form := url.Values{"chat_id": {cfg.ChatID}, "text": {text}, "parse_mode": {"HTML"}, "disable_web_page_preview": {"true"}}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, s.telegram+"/bot"+cfg.BotToken+"/sendMessage", strings.NewReader(form.Encode()))
	if err != nil {
		return errors.New("invalid bot token")
	}
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	resp, err := s.client.Do(req)
	if err != nil {
		// The URL contains the bot token: never put it into an error message.
		return errors.New("telegram not reachable")
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		var body struct {
			Description string `json:"description"`
		}
		_ = json.NewDecoder(io.LimitReader(resp.Body, 4096)).Decode(&body)
		if body.Description == "" {
			body.Description = resp.Status
		}
		return errors.New("telegram: " + body.Description)
	}
	return nil
}

func (s *Service) sendEmail(ctx context.Context, cfg Config, m message, ev Event) error {
	if s.mail == nil || !s.mail.Enabled() {
		return errors.New("e-mail is not configured on this server (SMTP settings)")
	}
	text := m.Title
	if m.Held > 0 {
		text += "\n\n" + s.heldText(m.Held)
	}
	body := text
	if m.Link != "" {
		text += "\n\n" + m.Link
	}
	// the layout of the panel's e-mails, in the colour of the level, the link as a button
	page := mailkit.Layout(mailkit.Brand{Name: levelIcon[ev.Level] + " " + s.serverName(), Color: levelColor[ev.Level]},
		mailkit.Page{Body: body, Button: s.b.T(s.b.Default(), "notify.open_panel"), Link: m.Link})
	var errs []string
	for _, to := range strings.Split(cfg.To, ",") {
		if to = strings.TrimSpace(to); to == "" {
			continue
		}
		// the channel report's title has the list below its first line – the subject is that line
		err := s.mail.Send(ctx, mailer.Message{Category: "report", To: to, Subject: "[" + s.serverName() + "] " + mailer.Subject(m.Title), Text: text, HTML: page})
		if err != nil {
			errs = append(errs, to+": "+err.Error())
		}
	}
	if len(errs) > 0 {
		return errors.New(strings.Join(errs, "; "))
	}
	return nil
}

// sendWebhook posts JSON; with a secret the body is signed in the header
// X-IPTVOS-Signature: sha256=<hex HMAC of the body>.
func (s *Service) sendWebhook(ctx context.Context, cfg Config, m message, ev Event) error {
	args := maps.Clone(ev.Args)
	if msg, ok := args["error"]; ok {
		args["error"] = s.b.ErrorText(s.b.Default(), msg)
	}
	body, _ := json.Marshal(map[string]any{
		"server": s.serverName(), "type": ev.Type, "level": ev.Level, "event": strings.TrimPrefix(ev.Key, "notify."),
		"message": m.Title, "args": args, "link": m.Link, "held_back": m.Held, "time": time.Now().UTC().Format(time.RFC3339),
	})
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.URL, bytes.NewReader(body))
	if err != nil {
		return errors.New("invalid webhook URL")
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("User-Agent", "IPTVOS-Notify/1")
	if cfg.Secret != "" {
		mac := hmac.New(sha256.New, []byte(cfg.Secret))
		mac.Write(body)
		req.Header.Set("X-IPTVOS-Signature", "sha256="+hex.EncodeToString(mac.Sum(nil)))
	}
	resp, err := s.client.Do(req)
	if err != nil {
		return errors.New("webhook not reachable: " + req.URL.Host)
	}
	defer resp.Body.Close()
	_, _ = io.Copy(io.Discard, io.LimitReader(resp.Body, 4096))
	if resp.StatusCode < 200 || resp.StatusCode > 299 {
		return errors.New("webhook answered " + resp.Status)
	}
	return nil
}

// Test sends a test message to one channel right away and returns the error.
func (s *Service) Test(ctx context.Context, c store.NotifyChannel) error {
	ev := Event{Type: "test", Level: LevelInfo, Key: "notify.test", Link: "/settings#notify"}
	err := s.sendTo(ctx, c, s.render(ev, 0), ev)
	errText := ""
	if err != nil {
		errText = err.Error()
	}
	_ = s.st.NotifyResult(ctx, c.ID, errText)
	return err
}

// MailAccount e-mails a panel account in its language (no-op without SMTP).
// key/bodyKey are i18n keys; link is a panel path.
func (s *Service) MailAccount(ctx context.Context, a *store.Admin, subjectKey, bodyKey string, args map[string]string, link string) {
	if s == nil || s.mail == nil || !s.mail.Enabled() || a.Email == "" {
		return
	}
	lang := a.Lang
	if lang == "" {
		lang = s.b.Default()
	}
	var kv []string
	for k, v := range args {
		kv = append(kv, k, v)
	}
	body := s.b.T(lang, bodyKey, kv...)
	if s.webURL() != "" && link != "" {
		body += "\n\n" + s.webURL() + s.accountPath(a.Role) + link
	}
	if err := s.mail.Send(ctx, mailer.Message{Category: "alert", To: a.Email, Subject: "[" + s.serverName() + "] " + s.b.T(lang, subjectKey, kv...), Text: body}); err != nil {
		s.log.Warn("log.notify_failed", "channel", a.Email, "error", err.Error())
	}
}
