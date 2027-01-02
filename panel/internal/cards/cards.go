// Package cards decides which card a line sees over the picture of a live
// channel and when: the operator's announcements and the reminder that a
// line ends soon.
//
// A card reaches a viewer in one of two ways. The panel's own players (the
// web player, the box portal, apps that use the line API) ask for the cards
// of their line and draw the text themselves (ForPlayer). Every other app
// gets it from the stream server, which moves the viewer for the card's
// seconds to a copy of the channel with the card drawn in (Plan, Result;
// panel/internal/streamlink/cards.go, docs/stream-engine.md). One copy serves
// every viewer of that channel who is to see the same card, so nothing in a
// card is personal: no name, no line, only the text, and for the reminder the
// days left and the renewal address.
//
// Everything is off until the operator switches it on. A line the panel is
// not sure about gets nothing: restream lines never, lines that are not
// active never, the reminder only for a line with an end date that has begun.
package cards

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"log/slog"
	"math"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/IPTVOS/iptvos/internal/engine/card"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// Languages a card's text can be written in (the panel's).
var Languages = []string{"en", "tr", "de", "fr", "es"}

// ReminderCard is the reminder's id beside the announcements' (card_seen).
const ReminderCard = 0

const settingKey = "cards"

// Timing of the cards.
const (
	reloadEvery  = 15 * time.Second  // the announcements and settings are read this often
	rightsEvery  = 2 * time.Minute   // the resellers' right to an own reminder is looked up this often
	lineKeep     = 5 * time.Minute   // what is known of a line stays this long
	linesKept    = 60000             // lines in memory
	between      = 10 * time.Minute  // a line sees two cards at least this far apart
	minWatching  = 30 * time.Second  // a viewer has been on the channel this long before a card comes
	channelEvery = 3 * time.Minute   // a channel of a server gets a copy at most this often: viewers are brought together
	pendingFor   = 150 * time.Second // a show the server did not answer is forgotten after this
	playerFor    = 3 * time.Minute   // a line whose player draws cards itself is left to that player this long after it asked
	forcedFor    = 2 * time.Minute   // "Show on a line now" waits this long for the line
	unfitFor     = 15 * time.Minute  // a channel a server cannot copy is not tried again for this long
	failedFor    = 5 * time.Minute
	emptyFor     = 2                // a copy that twice in a row nobody saw counts as one the server cannot make
	lineFresh    = 20 * time.Second // what is known of a line may be this old when a card is shown (it may just have been renewed)
	clipRetry    = 10 * time.Second // a player that connects twice gets the clip before its channel again
	busyFor      = 30 * time.Second // a server without room is asked again after this
	picsKept     = 128
	lookFor      = 10 * time.Minute // the answer to "Show on a line now" can be read this long
	clipsAtOnce  = 8                // clips asked for in one round
)

// Settings are the cards' settings (settings key "cards").
type Settings struct {
	Reminder Reminder `json:"reminder"`
	// MaxVariants: copies of channels with a card a stream server makes at
	// the same time (1–8).
	MaxVariants int `json:"max_variants"`
	// ClipAtStart: on a channel no copy can be made of, the card is shown as a
	// short film when the line next starts the channel.
	ClipAtStart bool `json:"clip_at_start"`
}

// Reminder is the renewal reminder.
type Reminder struct {
	Enabled bool              `json:"enabled"`
	Days    []int             `json:"days"`  // days before the end it is shown on
	Texts   map[string]string `json:"texts"` // language → text ("" = the panel's own); {days} is the number
	URL     string            `json:"url"`   // the renewal address shown below the text
	// URLForResellers: lines of a reseller without an address of its own show
	// URL too. Off: nobody but the operator's own customers is sent there.
	URLForResellers bool `json:"url_for_resellers"`

	Trials   bool   `json:"trials"` // test lines see it too
	Seconds  int    `json:"seconds"`
	Position string `json:"position"`
}

// DefaultSettings: everything off.
func DefaultSettings() Settings {
	return Settings{Reminder: Reminder{Days: []int{7, 3, 1}, Texts: map[string]string{}, Seconds: 10, Position: "bottom"}, MaxVariants: 2}
}

// Translator gives the panel's own texts (i18n.Bundle).
type Translator interface {
	T(lang, key string, args ...string) string
}

// Service knows the cards and who saw them.
type Service struct {
	st   *store.Store
	tr   Translator
	log  *slog.Logger
	lang func() string                                 // the panel's language
	may  func(ctx context.Context, account int64) bool // may the account write its own reminder (the right "cards")

	mu        sync.Mutex
	loaded    time.Time
	cards     []store.Card
	set       Settings
	off       map[string]map[int64]bool // kind → ids without a reminder
	own       map[int64]store.CardOwnReminder
	allowed   map[int64]bool // accounts with an own reminder → they have the right
	allowedAt time.Time
	day       string
	seen      map[int64]map[int64]*seen // line → card → today
	last      map[int64]time.Time       // line → its last card
	player    map[int64]time.Time       // line → its player asked for cards
	forced    map[int64]forced
	lines     map[int64]store.CardLine
	pending   map[int64]time.Time // line → a show was sent for it
	slot      map[place]time.Time // server and channel → not before
	unfit     map[place]time.Time // a server cannot copy the channel: a clip instead, until then
	clipped   map[int64]clipped   // line → the clip it was last sent
	serverAt  map[uint32]time.Time
	empty     map[place]int  // copies in a row nobody saw
	looks     map[int64]look // line → what became of "Show on a line now"

	picMu sync.Mutex // never held together with mu: drawing takes its time
	pics  map[string][]byte
}

// look is how far "Show on a line now" has come (Look).
type look struct {
	card   int64
	state  string
	reason string
	at     time.Time
}

// States of a look.
const (
	LookWaiting = "waiting" // for the line, or for room on its server
	LookSent    = "sent"    // the server makes the picture
	LookShown   = "shown"
	LookRefused = "refused" // reason says why
	LookClip    = "clip"    // it comes as a short film when the line next starts the channel
	LookNone    = "none"    // nobody asked, or it is long ago
)

type seen struct {
	n  int
	at time.Time
}

type forced struct {
	card  int64
	until time.Time
}

type clipped struct {
	channel int64
	picture string
	at      time.Time
}

type place struct {
	server  uint32
	channel int64
}

// New makes the service. lang returns the panel's language; may tells
// whether a reseller account has the right to its own reminder text.
func New(st *store.Store, tr Translator, log *slog.Logger, lang func() string, may func(ctx context.Context, account int64) bool) *Service {
	return &Service{st: st, tr: tr, log: log, lang: lang, may: may, set: DefaultSettings(),
		seen: map[int64]map[int64]*seen{}, last: map[int64]time.Time{}, player: map[int64]time.Time{}, forced: map[int64]forced{},
		lines: map[int64]store.CardLine{}, pending: map[int64]time.Time{}, slot: map[place]time.Time{}, unfit: map[place]time.Time{}, clipped: map[int64]clipped{}, serverAt: map[uint32]time.Time{},
		empty: map[place]int{}, looks: map[int64]look{}, pics: map[string][]byte{}}
}

// Settings returns the cards' settings.
func (s *Service) Settings(ctx context.Context) (Settings, error) {
	raw, err := s.st.Setting(ctx, settingKey, "")
	out := DefaultSettings()
	if err != nil || raw == "" {
		return out, err
	}
	if err := json.Unmarshal([]byte(raw), &out); err != nil {
		return DefaultSettings(), nil
	}
	if out.Reminder.Texts == nil {
		out.Reminder.Texts = map[string]string{}
	}
	if out.Reminder.Days == nil {
		out.Reminder.Days = []int{}
	}
	return out, nil
}

// MayOwn tells whether the account has the right to its own reminder.
func (s *Service) MayOwn(ctx context.Context, account int64) bool {
	return s.may != nil && s.may(ctx, account)
}

// SaveSettings stores checked settings (CheckSettings).
func (s *Service) SaveSettings(ctx context.Context, in Settings) error {
	b, _ := json.Marshal(in)
	if err := s.st.SetSetting(ctx, settingKey, string(b)); err != nil {
		return err
	}
	s.Changed()
	return nil
}

// Changed makes the next look read the announcements and settings again.
func (s *Service) Changed() {
	s.mu.Lock()
	s.loaded = time.Time{}
	s.mu.Unlock()
}

// reload reads the announcements and settings when they are old; on a new
// day, and at the start, also what the lines saw today.
func (s *Service) reload(ctx context.Context, now time.Time) {
	s.mu.Lock()
	fresh := now.Sub(s.loaded) < reloadEvery && !now.Before(s.loaded)
	day := now.Format(time.DateOnly)
	newDay := day != s.day
	s.mu.Unlock()
	if fresh && !newDay {
		return
	}
	list, err := s.st.Cards(ctx)
	if err != nil {
		s.fail("cards", err)
		return
	}
	set, err := s.Settings(ctx)
	if err != nil {
		s.fail("settings", err)
		return
	}
	offList, err := s.st.CardReminderOff(ctx)
	if err != nil {
		s.fail("reminder off", err)
		return
	}
	own, err := s.st.CardOwnReminders(ctx)
	if err != nil {
		s.fail("own reminders", err)
		return
	}
	// a right that was taken away takes the text with it: asked again every
	// rightsEvery, and at once after a change here
	s.mu.Lock()
	allowed := s.allowed
	if s.loaded.IsZero() || now.Sub(s.allowedAt) > rightsEvery || now.Before(s.allowedAt) {
		allowed = nil
	}
	s.mu.Unlock()
	if allowed == nil {
		allowed = map[int64]bool{}
		for id := range own {
			allowed[id] = s.may != nil && s.may(ctx, id)
		}
		s.mu.Lock()
		s.allowed, s.allowedAt = allowed, now
		s.mu.Unlock()
	}
	for id := range own {
		if !allowed[id] {
			delete(own, id)
		}
	}
	var today []store.CardTimes
	if newDay { // with the last minutes of the day before: the gap between two cards holds over midnight and a restart
		if today, err = s.st.CardSeenSince(ctx, now, now.Add(-between)); err != nil {
			s.fail("seen", err)
			return
		}
	}
	off := map[string]map[int64]bool{"line": {}, "package": {}, "reseller": {}}
	for _, id := range offList.Lines {
		off["line"][id] = true
	}
	for _, id := range offList.Packages {
		off["package"][id] = true
	}
	for _, id := range offList.Resellers {
		off["reseller"][id] = true
	}
	sort.Slice(list, func(i, j int) bool { return list[i].ID < list[j].ID })
	s.mu.Lock()
	defer s.mu.Unlock()
	s.cards, s.set, s.off, s.own, s.loaded = list, set, off, own, now
	if newDay {
		s.day = day
		s.seen = map[int64]map[int64]*seen{}
		for _, x := range today {
			if x.At.After(s.last[x.Line]) {
				s.last[x.Line] = x.At
			}
			if !x.Today {
				continue
			}
			if s.seen[x.Line] == nil {
				s.seen[x.Line] = map[int64]*seen{}
			}
			s.seen[x.Line][x.Card] = &seen{n: x.N, at: x.At}
		}
	}
	for k, t := range s.pending {
		if now.Sub(t) > pendingFor {
			delete(s.pending, k)
		}
	}
	for k, t := range s.player {
		if now.Sub(t) > playerFor {
			delete(s.player, k)
		}
	}
	for k, f := range s.forced {
		if now.After(f.until) {
			delete(s.forced, k)
		}
	}
	for k, t := range s.last {
		if now.Sub(t) > 24*time.Hour {
			delete(s.last, k)
		}
	}
	for k, t := range s.slot {
		if now.After(t) {
			delete(s.slot, k)
		}
	}
	for k, t := range s.unfit {
		if now.After(t) {
			delete(s.unfit, k)
		}
	}
	for k, c := range s.clipped {
		if now.Sub(c.at) > clipRetry {
			delete(s.clipped, k)
		}
	}
	for k, l := range s.looks {
		if now.Sub(l.at) > lookFor {
			delete(s.looks, k)
		}
	}
	if len(s.empty) > linesKept {
		s.empty = map[place]int{}
	}
	if len(s.lines) > linesKept {
		s.lines = map[int64]store.CardLine{}
	}
}

func (s *Service) fail(what string, err error) {
	if s.log != nil && !errors.Is(err, context.Canceled) {
		s.log.Warn("cards: reading failed", "what", what, "err", err)
	}
}

// Active tells whether anything could be shown now: an announcement that is
// on and in its time, the reminder, or a card an operator asked to see.
func (s *Service) Active(ctx context.Context, now time.Time) bool {
	s.reload(ctx, now)
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.set.Reminder.Enabled || len(s.forced) > 0 {
		return true
	}
	for i := range s.cards {
		if running(&s.cards[i], now) {
			return true
		}
	}
	return false
}

// NeedsCountry tells whether a running announcement is for certain
// countries (only then are the viewers' countries looked up).
func (s *Service) NeedsCountry(now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	for i := range s.cards {
		if running(&s.cards[i], now) && len(s.cards[i].Audience.Countries) > 0 {
			return true
		}
	}
	return false
}

// MaxVariants is the servers' limit of copies at once.
func (s *Service) MaxVariants() int {
	s.mu.Lock()
	defer s.mu.Unlock()
	return min(max(s.set.MaxVariants, 1), 8)
}

func running(c *store.Card, now time.Time) bool {
	return c.Enabled && (c.StartsAt == nil || !now.Before(*c.StartsAt)) && (c.EndsAt == nil || now.Before(*c.EndsAt))
}

// Where is where a viewer watches.
type Where struct {
	Server  uint32 // 0: not known (a player that asks the panel)
	Channel int64
	Country string // ISO code, "" = not known
}

// item is a card for a line, ready to show.
type item struct {
	card     int64
	text     string
	address  string
	seconds  int
	position string
	forced   bool
}

func (it item) key() string {
	sum := sha256.Sum256([]byte(it.text + "\x00" + it.address))
	return hex.EncodeToString(sum[:12])
}

// dueFor returns the card the line is to see now at w, nil for none (s.mu
// held). byServer: only announcements for certain servers count, which the
// line's own player cannot know of (it draws the others itself).
func (s *Service) dueFor(l *store.CardLine, w Where, now time.Time, byServer bool) *item {
	if l.Kind == "restream" || l.Status != "active" {
		return nil
	}
	if f, ok := s.forced[l.ID]; ok && now.Before(f.until) {
		if it := s.forcedItem(l, f.card); it != nil {
			return it
		}
	}
	if t, ok := s.last[l.ID]; ok && now.Sub(t) < between && !now.Before(t) {
		return nil
	}
	if !byServer {
		if it := s.reminderFor(l, now); it != nil {
			return it
		}
	}
	for i := range s.cards {
		c := &s.cards[i]
		if !running(c, now) || !matches(&c.Audience, l, w) || (byServer && len(c.Audience.Servers) == 0) {
			continue
		}
		if sn := s.seen[l.ID][c.ID]; sn != nil {
			if sn.n >= c.PerDay {
				continue
			}
			if gap := max(between, 12*time.Hour/time.Duration(c.PerDay)); now.Sub(sn.at) < gap && !now.Before(sn.at) {
				continue // spread over the day
			}
		}
		text := s.pick(c.Texts, l.Lang)
		if text == "" {
			continue
		}
		return &item{card: c.ID, text: text, seconds: c.Seconds, position: c.Position}
	}
	return nil
}

// forcedItem is the card an operator asked to see on the line.
func (s *Service) forcedItem(l *store.CardLine, id int64) *item {
	if id == ReminderCard {
		days := 3
		if l.ExpDate != nil {
			if d := daysLeft(*l.ExpDate, time.Now()); d > 0 {
				days = d
			}
		}
		it := s.reminderItem(l, days)
		it.forced = true
		return it
	}
	for i := range s.cards {
		if c := &s.cards[i]; c.ID == id {
			if text := s.pick(c.Texts, l.Lang); text != "" {
				return &item{card: c.ID, text: text, seconds: c.Seconds, position: c.Position, forced: true}
			}
		}
	}
	return nil
}

// daysLeft: the days until end, counted up (23 hours are 1 day, 25 are 2).
func daysLeft(end, now time.Time) int {
	return int(math.Ceil(end.Sub(now).Hours() / 24))
}

// reminderFor returns the reminder when the line is to see it now.
func (s *Service) reminderFor(l *store.CardLine, now time.Time) *item {
	r := &s.set.Reminder
	if !r.Enabled || l.ExpDate == nil || l.NotBegun || !l.ExpDate.After(now) || (l.Trial && !r.Trials) {
		return nil
	}
	if s.off["line"][l.ID] || s.off["package"][l.Package] || (l.Owner != 0 && s.off["reseller"][l.Owner]) {
		return nil
	}
	days := daysLeft(*l.ExpDate, now)
	if !slices.Contains(r.Days, days) {
		return nil
	}
	if sn := s.seen[l.ID][ReminderCard]; sn != nil && sn.n >= 1 {
		return nil // once a day
	}
	return s.reminderItem(l, days)
}

// reminderItem is the reminder's card for a line with days left: its
// reseller's own text and address when that account has them, else the
// operator's (the address only where the operator wants that), else the panel's
// own text.
func (s *Service) reminderItem(l *store.CardLine, days int) *item {
	r := &s.set.Reminder
	texts, address := r.Texts, r.URL
	if l.Owner != 0 && !r.URLForResellers {
		address = "" // not the reseller's: its customers would renew elsewhere
	}
	if o, ok := s.own[l.Owner]; ok && l.Owner != 0 {
		if s.pick(o.Texts, l.Lang) != "" {
			texts = o.Texts
		}
		if o.URL != "" {
			address = o.URL
		}
	}
	text := s.pick(texts, l.Lang)
	if text == "" {
		lang := s.language(l.Lang)
		key := "admin.osm_reminder_days"
		if days == 1 {
			key = "admin.osm_reminder_day"
		}
		text = s.tr.T(lang, key, "days", strconv.Itoa(days))
	}
	text = strings.ReplaceAll(text, "{days}", strconv.Itoa(days))
	return &item{card: ReminderCard, text: text, address: address, seconds: min(max(r.Seconds, card.MinSeconds), card.MaxSeconds), position: r.Position}
}

// language is the line's language when the panel has it, else the panel's.
func (s *Service) language(line string) string {
	if slices.Contains(Languages, line) {
		return line
	}
	if l := s.lang(); slices.Contains(Languages, l) {
		return l
	}
	return "en"
}

// pick chooses a text: the line's language when it is known and written,
// else the panel's language, else English, else any.
func (s *Service) pick(texts map[string]string, line string) string {
	for _, l := range []string{line, s.lang(), "en"} {
		if t := texts[l]; l != "" && t != "" {
			return t
		}
	}
	for _, l := range Languages {
		if t := texts[l]; t != "" {
			return t
		}
	}
	return ""
}

// matches tells whether the line at w belongs to the audience. A list that
// cannot be checked (the country or the server is not known) excludes.
func matches(a *store.CardAudience, l *store.CardLine, w Where) bool {
	if len(a.Packages) > 0 && !slices.Contains(a.Packages, l.Package) {
		return false
	}
	if len(a.Resellers) > 0 && !slices.Contains(a.Resellers, l.Owner) {
		return false
	}
	if len(a.Channels) > 0 && !slices.Contains(a.Channels, w.Channel) {
		return false
	}
	if len(a.Servers) > 0 && !slices.Contains(a.Servers, int64(w.Server)) {
		return false
	}
	if len(a.Countries) > 0 && !slices.Contains(a.Countries, strings.ToUpper(w.Country)) {
		return false
	}
	if len(a.Bouquets) > 0 && !slices.ContainsFunc(l.Bouquets, func(b int64) bool { return slices.Contains(a.Bouquets, b) }) {
		return false
	}
	return true
}

// know reads the lines it does not know, or read longer than keep ago, in
// one query. false: the database did not answer.
func (s *Service) know(ctx context.Context, ids []int64, now time.Time, keep time.Duration) bool {
	var need []int64
	s.mu.Lock()
	for _, id := range ids {
		if l, ok := s.lines[id]; !ok || now.Sub(l.FetchedAt) > keep {
			need = append(need, id)
		}
	}
	s.mu.Unlock()
	if len(need) == 0 {
		return true
	}
	slices.Sort(need)
	need = slices.Compact(need)
	list, err := s.st.CardLines(ctx, need)
	if err != nil {
		s.fail("lines", err)
		return false
	}
	s.mu.Lock()
	for _, id := range need {
		delete(s.lines, id) // a line that is gone
	}
	for _, l := range list {
		s.lines[l.ID] = l
	}
	s.mu.Unlock()
	return true
}

// noteSeen counts a card a line saw (s.mu held).
func (s *Service) noteSeen(line, cardID int64, now time.Time) {
	if s.seen[line] == nil {
		s.seen[line] = map[int64]*seen{}
	}
	sn := s.seen[line][cardID]
	if sn == nil {
		sn = &seen{}
		s.seen[line][cardID] = sn
	}
	sn.n++
	sn.at = now
	s.last[line] = now
	if f, ok := s.forced[line]; ok && f.card == cardID {
		delete(s.forced, line)
		s.looked(line, LookShown, "", now)
	}
}

// PlayerCard is a card a player draws itself.
type PlayerCard struct {
	ID       int64  `json:"id"`
	Text     string `json:"text"`
	Address  string `json:"address,omitempty"`
	Seconds  int    `json:"seconds"`
	Position string `json:"position"`
}

// ForPlayer returns the card the line's player is to draw now over the
// channel it plays (nil: none) and counts it as seen. A line whose player
// asks is left to that player: the stream servers do not move it for a card
// the player can draw (all but announcements for certain servers).
func (s *Service) ForPlayer(ctx context.Context, line int64, w Where, now time.Time) *PlayerCard {
	if !s.Active(ctx, now) {
		return nil
	}
	if !s.know(ctx, []int64{line}, now, lineFresh) {
		return nil
	}
	s.mu.Lock()
	s.player[line] = now
	l, ok := s.lines[line]
	var it *item
	if ok {
		if _, waits := s.pending[line]; !waits {
			it = s.dueFor(&l, w, now, false)
		}
	}
	if it != nil {
		s.noteSeen(line, it.card, now)
	}
	s.mu.Unlock()
	if it == nil {
		return nil
	}
	if !it.forced {
		s.count(ctx, it.card, []int64{line}, now)
	}
	return &PlayerCard{ID: it.card, Text: it.text, Address: it.address, Seconds: it.seconds, Position: it.position}
}

// count writes what was seen (the lines' times today, the card's count).
func (s *Service) count(ctx context.Context, cardID int64, lines []int64, now time.Time) {
	if err := s.st.CardSeen(ctx, cardID, lines, now); err != nil {
		s.fail("count", err)
	}
}

// Force makes the line see a card at its next chance, whatever its audience
// and count ("Show on a line now"; card 0: the reminder).
func (s *Service) Force(line, cardID int64, now time.Time) {
	s.mu.Lock()
	s.forced[line] = forced{card: cardID, until: now.Add(forcedFor)}
	s.looks[line] = look{card: cardID, state: LookWaiting, at: now}
	delete(s.pending, line)
	delete(s.lines, line)
	s.mu.Unlock()
}

// looked notes what became of the look at a card on line (s.mu held).
func (s *Service) looked(line int64, state, reason string, now time.Time) {
	if l, ok := s.looks[line]; ok {
		l.state, l.reason, l.at = state, reason, now
		s.looks[line] = l
	}
}

// Look tells what became of the last Force for the line: a state (Look…) and
// for LookRefused the server's reason. A look that waited too long is over.
func (s *Service) Look(line int64, now time.Time) (cardID int64, state, reason string) {
	s.mu.Lock()
	defer s.mu.Unlock()
	l, ok := s.looks[line]
	if !ok {
		return 0, LookNone, ""
	}
	if f, waits := s.forced[line]; l.state == LookWaiting && (!waits || now.After(f.until)) {
		return l.card, LookRefused, "time"
	}
	return l.card, l.state, l.reason
}

// Viewer is a viewer of a live channel on a stream server.
type Viewer struct {
	Server  uint32
	Line    int64
	Channel int64
	Started time.Time
	Country string
}

// Show is one copy of a channel with a card for some of its viewers.
type Show struct {
	Server   uint32
	Channel  int64
	Lines    []int64
	Card     int64
	Picture  string // the picture's name (the same text has the same)
	PNG      []byte
	Position string
	Seconds  int
	Forced   bool // asked for by an operator: not counted
}

// Clip is a card's picture a server is to have ready as a film for a channel.
type Clip struct {
	Server  uint32
	Channel int64
	Picture string
	PNG     []byte
}

// ClipFor returns the name of the picture whose clip the line is to see before
// the channel it starts now ("": none), and counts it. ready tells which
// clips the server has for the channel.
func (s *Service) ClipFor(ctx context.Context, line int64, w Where, ready func(picture string) bool, now time.Time) string {
	s.mu.Lock()
	t, draws := s.player[line]
	skip := !s.set.ClipAtStart || draws && now.Sub(t) < playerFor // its player draws the cards itself
	s.mu.Unlock()
	if skip {
		return ""
	}
	qctx, cancel := context.WithTimeout(ctx, 200*time.Millisecond) // the channel's start does not wait for it
	defer cancel()
	if !s.know(qctx, []int64{line}, now, lineFresh) {
		return ""
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if c, ok := s.clipped[line]; ok && c.channel == w.Channel && now.Sub(c.at) < clipRetry {
		return c.picture
	}
	l, ok := s.lines[line]
	if !ok {
		return ""
	}
	it := s.dueFor(&l, w, now, false)
	if it == nil || !ready(it.key()) {
		return ""
	}
	s.noteSeen(line, it.card, now)
	s.clipped[line] = clipped{channel: w.Channel, picture: it.key(), at: now}
	if !it.forced {
		go s.count(context.WithoutCancel(ctx), it.card, []int64{line}, now)
	}
	return it.key()
}

// Plan chooses the shows to start now, and the clips the servers should have
// ready for the channels they cannot copy. free is how many more copies each
// server may make. Per server and channel it takes the card most of the
// channel's viewers are to see, and the channels with the most such viewers
// first; a channel gets a copy at most every channelEvery, so that viewers
// who became due meanwhile share the next one.
func (s *Service) Plan(ctx context.Context, now time.Time, viewers []Viewer, free map[uint32]int) ([]Show, []Clip) {
	if !s.Active(ctx, now) || len(viewers) == 0 {
		return nil, nil
	}
	ids := make([]int64, 0, len(viewers))
	for _, v := range viewers {
		ids = append(ids, v.Line)
	}
	s.know(ctx, ids, now, lineKeep)
	type group struct {
		at    place
		it    item
		lines []int64
	}
	s.mu.Lock()
	groups := map[string]*group{}
	taken := map[int64]bool{}
	type film struct {
		at place
		it item
	}
	films := map[string]film{}
	for _, v := range viewers {
		l, ok := s.lines[v.Line]
		if !ok || taken[v.Line] || free[v.Server] <= 0 {
			continue
		}
		if t, ok := s.pending[v.Line]; ok && now.Sub(t) < pendingFor {
			continue
		}
		_, isForced := s.forced[v.Line]
		byServer := false
		if !isForced {
			if now.Sub(v.Started) < minWatching {
				continue
			}
			if t, ok := s.player[v.Line]; ok && now.Sub(t) < playerFor {
				byServer = true // its own player draws the cards, but for those it cannot know of
			}
			if t, ok := s.serverAt[v.Server]; ok && now.Before(t) {
				continue
			}
		}
		at := place{v.Server, v.Channel}
		_, unfit := s.unfit[at]
		unfit = unfit && s.set.ClipAtStart
		if t, ok := s.slot[at]; ok && now.Before(t) && !isForced && !unfit {
			continue
		}
		it := s.dueFor(&l, Where{Server: v.Server, Channel: v.Channel, Country: v.Country}, now, byServer)
		if it == nil {
			continue
		}
		if unfit { // the card waits for the line's next start of the channel
			if !byServer && len(films) < clipsAtOnce {
				films[fmt.Sprint(at, it.key())] = film{at, *it}
			}
			if isForced && it.forced {
				s.looked(v.Line, LookClip, "", now)
			}
			continue
		}
		k := strconv.FormatUint(uint64(v.Server), 10) + "/" + strconv.FormatInt(v.Channel, 10) + "/" + strconv.FormatInt(it.card, 10) + "/" +
			it.key() + "/" + it.position + "/" + strconv.Itoa(it.seconds)
		g := groups[k]
		if g == nil {
			g = &group{at: at, it: *it}
			groups[k] = g
		}
		g.it.forced = g.it.forced && it.forced
		g.lines = append(g.lines, v.Line)
		taken[v.Line] = true
	}
	// per server and channel the biggest group, then the biggest channels
	best := map[place]*group{}
	for _, g := range groups {
		if b := best[g.at]; b == nil || len(g.lines) > len(b.lines) || (len(g.lines) == len(b.lines) && g.it.card < b.it.card) {
			best[g.at] = g
		}
	}
	list := make([]*group, 0, len(best))
	for _, g := range best {
		list = append(list, g)
	}
	sort.Slice(list, func(i, j int) bool {
		if len(list[i].lines) != len(list[j].lines) {
			return len(list[i].lines) > len(list[j].lines)
		}
		return list[i].at.channel < list[j].at.channel
	})
	left := map[uint32]int{}
	for id, n := range free {
		left[id] = n
	}
	var chosen []*group
	for _, g := range list {
		if left[g.at.server] <= 0 {
			continue
		}
		left[g.at.server]--
		chosen = append(chosen, g)
		s.slot[g.at] = now.Add(channelEvery)
		for _, l := range g.lines {
			s.pending[l] = now
			if g.it.forced {
				s.looked(l, LookSent, "", now)
			}
		}
	}
	s.mu.Unlock()
	// The pictures are drawn without the lock: a channel start needs it.
	var clips []Clip
	for _, f := range films {
		if png := s.draw(f.it); png != nil {
			clips = append(clips, Clip{Server: f.at.server, Channel: f.at.channel, Picture: f.it.key(), PNG: png})
		}
	}
	pngs := make([][]byte, len(chosen))
	for i, g := range chosen {
		pngs[i] = s.draw(g.it)
	}
	if len(chosen) == 0 {
		return nil, clips
	}
	// a line that was renewed a minute ago is not told that it ends
	ids = ids[:0]
	for _, g := range chosen {
		ids = append(ids, g.lines...)
	}
	sure := s.know(ctx, ids, now, lineFresh)
	s.mu.Lock()
	defer s.mu.Unlock()
	var out []Show
	for i, g := range chosen {
		png := pngs[i]
		g.lines = slices.DeleteFunc(g.lines, func(id int64) bool {
			l, ok := s.lines[id]
			if ok && png != nil && (g.it.card != ReminderCard || g.it.forced) {
				return false
			}
			if ok && png != nil && sure {
				if it := s.reminderFor(&l, now); it != nil && it.key() == g.it.key() {
					return false
				}
			}
			delete(s.pending, id)
			return true
		})
		if len(g.lines) == 0 {
			continue
		}
		slices.Sort(g.lines)
		out = append(out, Show{Server: g.at.server, Channel: g.at.channel, Lines: g.lines, Card: g.it.card, Picture: g.it.key(), PNG: png,
			Position: g.it.position, Seconds: g.it.seconds, Forced: g.it.forced})
	}
	return out, clips
}

// draw makes an item's picture once (s.mu not held: it takes tens of
// milliseconds).
func (s *Service) draw(it item) []byte {
	k := it.key()
	s.picMu.Lock()
	defer s.picMu.Unlock()
	if png, ok := s.pics[k]; ok {
		return png
	}
	if len(s.pics) >= picsKept {
		s.pics = map[string][]byte{}
	}
	png, err := Draw(it.text, it.address)
	if err != nil || len(png) > card.MaxPNG {
		png = nil // a text saved before a limit changed: not shown
	}
	s.pics[k] = png
	return png
}

// States of a show as the stream server reports them.
const (
	Shown  = "shown"
	Busy   = "busy"
	Unfit  = "unfit"
	Failed = "failed"
	Nobody = "nobody"
)

// Result takes a server's answer for a show: the lines that saw the card are
// counted; the others come again later. reason is the server's for a show
// that was not, or ended early (card.Unfit…, card.Slow). clip: the server
// cannot copy the channel but could show the card before it.
func (s *Service) Result(ctx context.Context, sh Show, state, reason string, clip bool, lines []int64, now time.Time) {
	at := place{sh.Server, sh.Channel}
	var saw []int64
	s.mu.Lock()
	for _, l := range sh.Lines {
		delete(s.pending, l)
	}
	if state != Nobody {
		delete(s.empty, at)
	}
	switch state {
	case Shown:
		for _, l := range lines {
			if slices.Contains(sh.Lines, l) { // only lines the show named
				saw = append(saw, l)
				s.noteSeen(l, sh.Card, now)
			}
		}
		if reason == card.Slow { // the end came early: this server is at its limit
			s.slot[at] = now.Add(unfitFor)
		}
	case Busy:
		s.serverAt[sh.Server] = now.Add(busyFor)
		delete(s.slot, at)
	case Unfit:
		s.slot[at] = now.Add(unfitFor)
		if clip {
			s.unfit[at] = s.slot[at]
		}
	case Failed:
		s.slot[at] = now.Add(failedFor)
		if reason == card.Slow {
			s.slot[at] = now.Add(unfitFor)
		}
	case Nobody:
		if s.empty[at]++; s.empty[at] >= emptyFor {
			delete(s.empty, at)
			s.slot[at] = now.Add(unfitFor)
		}
	}
	if sh.Forced {
		for _, l := range sh.Lines {
			if f, ok := s.forced[l]; !ok || f.card != sh.Card {
				continue
			}
			switch {
			case state == Unfit && clip && s.set.ClipAtStart:
				s.looked(l, LookClip, "", now)
			case state == Unfit || state == Failed: // once more would end the same way
				delete(s.forced, l)
				s.looked(l, LookRefused, reason, now)
			default: // no room now, or the line was elsewhere
				s.looked(l, LookWaiting, "", now)
			}
		}
	}
	s.mu.Unlock()
	if len(saw) > 0 && !sh.Forced {
		s.count(ctx, sh.Card, saw, now)
	}
}

// Withdrawn tells whether a show that runs is not wanted any more: its
// announcement was deleted, switched off or is over, or the reminder was
// switched off. A look an operator asked for ends only with its announcement.
// Ask after Active, which reads what has changed.
func (s *Service) Withdrawn(sh Show, now time.Time) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	if sh.Card == ReminderCard {
		return !sh.Forced && !s.set.Reminder.Enabled
	}
	for i := range s.cards {
		if c := &s.cards[i]; c.ID == sh.Card {
			return !sh.Forced && !running(c, now)
		}
	}
	return true
}
