package store

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"strconv"
	"time"
)

// The panel's newsletter: the customers' consent and the campaigns (0099).

// SetCustomerNews records a customer's yes or no to the newsletter.
func (s *Store) SetCustomerNews(ctx context.Context, id int64, on bool) error {
	return s.exec1(ctx, `UPDATE customers SET news_ok = $2, news_changed_at = now() WHERE id = $1`, id, on)
}

// CustomerNewsToken: the customer's unsubscribe token (made on first use).
func (s *Store) CustomerNewsToken(ctx context.Context, id int64) (string, error) {
	b := make([]byte, 18)
	_, _ = rand.Read(b)
	var tok string
	err := s.pool.QueryRow(ctx, `UPDATE customers SET news_token = COALESCE(news_token, $2) WHERE id = $1 RETURNING news_token`,
		id, base64.RawURLEncoding.EncodeToString(b)).Scan(&tok)
	return tok, mapErr(err)
}

// UnsubscribeNews: the link of a newsletter; known is false for an unknown
// token, changed when the customer was still subscribed.
func (s *Store) UnsubscribeNews(ctx context.Context, token string) (known, changed bool, err error) {
	if token == "" {
		return false, false, nil
	}
	tag, err := s.pool.Exec(ctx, `UPDATE customers SET news_ok = false, news_changed_at = now() WHERE news_token = $1 AND news_ok`, token)
	if err != nil {
		return false, false, err
	}
	if tag.RowsAffected() > 0 {
		return true, true, nil
	}
	err = s.pool.QueryRow(ctx, `SELECT EXISTS (SELECT 1 FROM customers WHERE news_token = $1)`, token).Scan(&known)
	return known, false, err
}

// newsAudience: who a newsletter may go to – agreed, a confirmed address,
// active, and not asleep (newsAsleep).
const newsAudience = `c.news_ok AND c.email_verified AND c.status = 'active' AND ($1 = '' OR c.lang = $1)`

// newsAsleep: a customer the newsletters no longer reach – an earlier one
// bounced or was marked as spam, or three tracked ones in six months were
// never opened and the customer has not signed in for six months. Sending on
// to them brings spam traps and complaints, so they are left out.
const newsAsleep = `(EXISTS (SELECT 1 FROM newsletter_sends s WHERE s.customer_id = c.id AND s.delivery IN ('bounced', 'complained'))
	OR ((SELECT count(*) FROM newsletter_sends s JOIN newsletters n ON n.id = s.newsletter_id
			WHERE s.customer_id = c.id AND n.track AND s.state = 'sent' AND s.created_at > now() - interval '6 months') >= 3
		AND NOT EXISTS (SELECT 1 FROM newsletter_sends s WHERE s.customer_id = c.id AND s.opened_at > now() - interval '6 months')
		AND (c.last_login_at IS NULL OR c.last_login_at < now() - interval '6 months')))`

// newsFirst: the most engaged first (a recent open, a recent sign-in, a line
// that runs) – a newsletter warming up reaches those who want it.
const newsFirst = `(SELECT max(s.opened_at) FROM newsletter_sends s WHERE s.customer_id = c.id) DESC NULLS LAST,
	c.last_login_at DESC NULLS LAST, c.id`

// activeLine: a customer with a paid line that runs.
const activeLine = `EXISTS (SELECT 1 FROM users u WHERE u.customer_id = c.id AND NOT u.is_trial AND u.status = 'active' AND (u.exp_date IS NULL OR u.exp_date > now()))`

// NewsAudiences: the groups a newsletter can go to (within those who agreed).
var NewsAudiences = map[string]string{
	"all":     ``,
	"active":  ` AND ` + activeLine,
	"expired": ` AND EXISTS (SELECT 1 FROM users u WHERE u.customer_id = c.id AND NOT u.is_trial) AND NOT ` + activeLine,
	"trial": ` AND EXISTS (SELECT 1 FROM users u WHERE u.customer_id = c.id AND u.is_trial)
		AND NOT EXISTS (SELECT 1 FROM users u WHERE u.customer_id = c.id AND NOT u.is_trial)
		AND NOT EXISTS (SELECT 1 FROM orders o WHERE o.customer_id = c.id AND o.status = 'paid')`,
	"none": ` AND NOT EXISTS (SELECT 1 FROM users u WHERE u.customer_id = c.id)`,
}

// NewsAudience counts the customers of an audience in lang ("" = all) a newsletter would reach.
func (s *Store) NewsAudience(ctx context.Context, lang, audience string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM customers c WHERE `+newsAudience+NewsAudiences[audience]+` AND NOT `+newsAsleep, lang).Scan(&n)
	return n, err
}

// NewsSkipped counts the customers of an audience left out as asleep (newsAsleep).
func (s *Store) NewsSkipped(ctx context.Context, lang, audience string) (int, error) {
	var n int
	err := s.pool.QueryRow(ctx, `SELECT count(*) FROM customers c WHERE `+newsAudience+NewsAudiences[audience]+` AND `+newsAsleep, lang).Scan(&n)
	return n, err
}

// NewsRecipient: one customer to send to.
type NewsRecipient struct {
	ID    int64
	Email string
	Name  string
	Lang  string
	Token string
}

// newsTries: how often a recipient the newsletter failed for is tried.
const newsTries = 2

// newsDue: the customers of an audience a newsletter still goes to; n is
// their failed attempt, if any.
func newsDue(audience string) string {
	return `customers c LEFT JOIN newsletter_sends n ON n.newsletter_id = $2 AND n.customer_id = c.id
		WHERE ` + newsAudience + NewsAudiences[audience] + ` AND NOT ` + newsAsleep + `
		AND (n.customer_id IS NULL OR (n.state = 'failed' AND n.tries < ` + strconv.Itoa(newsTries) + `))`
}

// NewsRecipients: up to limit customers of the audience a newsletter goes to
// next; those it failed for come after all others.
func (s *Store) NewsRecipients(ctx context.Context, newsletter int64, lang, audience string, limit int) ([]NewsRecipient, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.email, c.name, c.lang, COALESCE(c.news_token, '') FROM `+newsDue(audience)+`
		AND (n.try_at IS NULL OR n.try_at <= now())
		ORDER BY n.customer_id IS NOT NULL, n.created_at, `+newsFirst+` LIMIT $3`, lang, newsletter, limit)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NewsRecipient
	for rows.Next() {
		var r NewsRecipient
		if err := rows.Scan(&r.ID, &r.Email, &r.Name, &r.Lang, &r.Token); err != nil {
			return nil, err
		}
		out = append(out, r)
	}
	return out, rows.Err()
}

// NewsNextTry: when those a newsletter failed for are tried again; nil: nobody is left.
func (s *Store) NewsNextTry(ctx context.Context, newsletter int64, lang, audience string) (at *time.Time, err error) {
	err = s.pool.QueryRow(ctx, `SELECT min(COALESCE(n.try_at, now())) FROM `+newsDue(audience), lang, newsletter).Scan(&at)
	return at, err
}

// Newsletter is one campaign.
type Newsletter struct {
	ID           int64      `json:"id"`
	Subject      string     `json:"subject"`
	Body         string     `json:"body"`
	Lang         string     `json:"lang"`
	State        string     `json:"state"`
	Format       string     `json:"format"` // text | html
	Preheader    string     `json:"preheader"`
	Audience     string     `json:"audience"`
	ScheduledAt  *time.Time `json:"scheduled_at"`
	Track        bool       `json:"track"`
	Unsubscribed int        `json:"unsubscribed"`
	PauseReason  string     `json:"pause_reason,omitempty"`
	BaseURL      string     `json:"-"`
	Sent         int        `json:"sent_count"`
	Failed       int        `json:"failed_count"`
	CreatedBy    string     `json:"created_by"`
	CreatedAt    time.Time  `json:"created_at"`
	StartedAt    *time.Time `json:"started_at"`
	FinishedAt   *time.Time `json:"finished_at"`
	NextTryAt    *time.Time `json:"next_try_at"`
	RefusedOK    int        `json:"-"` // refusals when it was resumed (nobody had got it)
}

const newsletterCols = `id, subject, body, lang, state, pause_reason, base_url, sent_count, failed_count, created_by, created_at, started_at, finished_at, next_try_at,
	format, preheader, audience, scheduled_at, track, unsubscribed, refused_ok`

func scanNewsletter(row interface{ Scan(...any) error }) (*Newsletter, error) {
	var n Newsletter
	if err := row.Scan(&n.ID, &n.Subject, &n.Body, &n.Lang, &n.State, &n.PauseReason, &n.BaseURL, &n.Sent, &n.Failed, &n.CreatedBy,
		&n.CreatedAt, &n.StartedAt, &n.FinishedAt, &n.NextTryAt, &n.Format, &n.Preheader, &n.Audience, &n.ScheduledAt, &n.Track, &n.Unsubscribed, &n.RefusedOK); err != nil {
		return nil, mapErr(err)
	}
	return &n, nil
}

func (s *Store) Newsletters(ctx context.Context) ([]Newsletter, error) {
	rows, err := s.pool.Query(ctx, `SELECT `+newsletterCols+` FROM newsletters ORDER BY id DESC LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []Newsletter{}
	for rows.Next() {
		n, err := scanNewsletter(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

func (s *Store) NewsletterByID(ctx context.Context, id int64) (*Newsletter, error) {
	return scanNewsletter(s.pool.QueryRow(ctx, `SELECT `+newsletterCols+` FROM newsletters WHERE id = $1`, id))
}

// NewsletterInput: what the editor saves.
type NewsletterInput struct {
	Subject, Body, Lang, Format, Preheader, Audience string
	Track                                            bool
}

// SaveNewsletter adds (id 0) or changes a draft (a scheduled one goes back to draft).
func (s *Store) SaveNewsletter(ctx context.Context, id int64, in NewsletterInput, by string) (*Newsletter, error) {
	if id == 0 {
		err := s.pool.QueryRow(ctx, `INSERT INTO newsletters (subject, body, lang, format, preheader, audience, track, created_by) VALUES ($1, $2, $3, $4, $5, $6, $7, $8) RETURNING id`,
			in.Subject, in.Body, in.Lang, in.Format, in.Preheader, in.Audience, in.Track, by).Scan(&id)
		if err != nil {
			return nil, mapErr(err)
		}
	} else if err := s.exec1(ctx, `UPDATE newsletters SET subject = $2, body = $3, lang = $4, format = $5, preheader = $6, audience = $7, track = $8,
		state = 'draft', scheduled_at = NULL WHERE id = $1 AND state IN ('draft', 'scheduled')`, id, in.Subject, in.Body, in.Lang, in.Format, in.Preheader, in.Audience, in.Track); err != nil {
		return nil, err
	}
	return s.NewsletterByID(ctx, id)
}

// ScheduleNewsletter: a draft goes out at a time (its links to base).
func (s *Store) ScheduleNewsletter(ctx context.Context, id int64, at time.Time, base string) error {
	return s.exec1(ctx, `UPDATE newsletters SET state = 'scheduled', scheduled_at = $2, base_url = CASE WHEN $3 = '' THEN base_url ELSE $3 END
		WHERE id = $1 AND state IN ('draft', 'scheduled')`, id, at, base)
}

func (s *Store) DeleteNewsletter(ctx context.Context, id int64) error {
	return s.exec1(ctx, `DELETE FROM newsletters WHERE id = $1 AND state IN ('draft', 'scheduled')`, id)
}

// StartNewsletter: a draft (or a paused one) goes out, its links to base. A
// paused one tries those it failed for without waiting, after the others.
// When nobody has got it, the refused ones are tried again as well: it may
// have been the mail server's setup.
func (s *Store) StartNewsletter(ctx context.Context, id int64, base string) error {
	return s.exec1(ctx, `WITH paused AS (SELECT sent_count = 0 AS nobody FROM newsletters WHERE id = $1 AND state = 'paused'),
		again AS (UPDATE newsletter_sends SET try_at = NULL WHERE newsletter_id = $1 AND state = 'failed' AND EXISTS (SELECT 1 FROM paused)),
		refused AS (UPDATE newsletter_sends SET state = 'failed', tries = 0, try_at = NULL WHERE newsletter_id = $1 AND state = 'refused'
			AND EXISTS (SELECT 1 FROM paused WHERE nobody) RETURNING 1)
		UPDATE newsletters SET state = 'sending', pause_reason = '', next_try_at = NULL, refused_ok = GREATEST(refused_ok, (SELECT count(*) FROM refused)::int),
		base_url = CASE WHEN $2 = '' THEN base_url ELSE $2 END, started_at = COALESCE(started_at, now())
		WHERE id = $1 AND state IN ('draft', 'paused', 'scheduled')`, id, base)
}

// SendingNewsletters: the ones to work on now.
func (s *Store) SendingNewsletters(ctx context.Context) ([]Newsletter, error) {
	_, _ = s.pool.Exec(ctx, `UPDATE newsletters SET state = 'sending', started_at = COALESCE(started_at, now()) WHERE state = 'scheduled' AND scheduled_at <= now()`)
	rows, err := s.pool.Query(ctx, `SELECT `+newsletterCols+` FROM newsletters WHERE state = 'sending' AND (next_try_at IS NULL OR next_try_at <= now()) ORDER BY id`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []Newsletter
	for rows.Next() {
		n, err := scanNewsletter(rows)
		if err != nil {
			return nil, err
		}
		out = append(out, *n)
	}
	return out, rows.Err()
}

// NewsSend is how the newsletter went to one recipient.
type NewsSend struct {
	Newsletter, Customer int64
	// State: sent, failed (tried again after TryAt), refused (the address
	// takes no mail) or unclear (sent, but the mail server's answer was lost).
	State     string
	Error     string
	MessageID string
	Uncounted bool // failed because the mail server was down: not one of the recipient's tries
	TryAt     *time.Time
}

// ClaimNewsSend marks a recipient as being sent to, before the e-mail goes
// out. False: not any more (the customer is gone, the newsletter was paused).
func (s *Store) ClaimNewsSend(ctx context.Context, newsletter, customer int64) (bool, error) {
	tag, err := s.pool.Exec(ctx, `WITH before AS (SELECT 1 FROM newsletter_sends WHERE newsletter_id = $1 AND customer_id = $2),
		claimed AS (INSERT INTO newsletter_sends AS s (newsletter_id, customer_id, state, tries)
			SELECT n.id, c.id, 'sending', 0 FROM newsletters n, customers c WHERE n.id = $1 AND n.state = 'sending' AND c.id = $2
			ON CONFLICT (newsletter_id, customer_id) DO UPDATE SET state = 'sending', created_at = now() WHERE s.state = 'failed' RETURNING 1)
		UPDATE newsletters SET failed_count = GREATEST(0, failed_count - (SELECT count(*) FROM before)::int) WHERE id = $1 AND EXISTS (SELECT 1 FROM claimed)`,
		newsletter, customer)
	if errors.Is(mapErr(err), ErrInvalidRef) { // deleted at this moment
		return false, nil
	}
	return err == nil && tag.RowsAffected() == 1, err
}

// NoteNewsSend records how a claimed recipient's e-mail went.
func (s *Store) NoteNewsSend(ctx context.Context, n NewsSend) error {
	tries := 1
	if n.Uncounted {
		tries = 0
	}
	_, err := s.pool.Exec(ctx, `WITH noted AS (UPDATE newsletter_sends SET state = $3, error = $4, message_id = $5, tries = tries + $6, try_at = $7, created_at = now()
			WHERE newsletter_id = $1 AND customer_id = $2 AND state = 'sending' RETURNING 1)
		UPDATE newsletters SET sent_count = sent_count + ($3 = 'sent')::int, failed_count = failed_count + ($3 <> 'sent')::int
		WHERE id = $1 AND EXISTS (SELECT 1 FROM noted)`, n.Newsletter, n.Customer, n.State, n.Error, n.MessageID, tries, n.TryAt)
	return err
}

// SettleNewsSends: claims nobody works on any more (the panel ended in the
// middle) become unclear. Only between two rounds of sending.
func (s *Store) SettleNewsSends(ctx context.Context) error {
	_, err := s.pool.Exec(ctx, `WITH left_over AS (UPDATE newsletter_sends SET state = 'unclear' WHERE state = 'sending' RETURNING newsletter_id)
		UPDATE newsletters n SET failed_count = failed_count + x.n FROM (SELECT newsletter_id, count(*)::int AS n FROM left_over GROUP BY 1) x WHERE n.id = x.newsletter_id`)
	return err
}

// NewsletterWait: nothing to do for a newsletter before until.
func (s *Store) NewsletterWait(ctx context.Context, id int64, until time.Time) {
	_, _ = s.pool.Exec(ctx, `UPDATE newsletters SET next_try_at = $2 WHERE id = $1`, id, until)
}

// PauseNewsletter: stopped by a brake (or by hand); it can be resumed.
func (s *Store) PauseNewsletter(ctx context.Context, id int64, reason string) error {
	return s.exec1(ctx, `UPDATE newsletters SET state = 'paused', pause_reason = $2 WHERE id = $1 AND state = 'sending'`, id, reason)
}

func (s *Store) FinishNewsletter(ctx context.Context, id int64) {
	_, _ = s.pool.Exec(ctx, `UPDATE newsletters SET state = 'sent', finished_at = now(), next_try_at = NULL WHERE id = $1 AND state = 'sending'`, id)
}

// NewsOpened / NewsClicked: the tracking pixel and links of a newsletter (the first time counts).
func (s *Store) NewsOpened(ctx context.Context, newsletter, customer int64) {
	_, _ = s.pool.Exec(ctx, `UPDATE newsletter_sends SET opened_at = COALESCE(opened_at, now()) WHERE newsletter_id = $1 AND customer_id = $2`, newsletter, customer)
}

func (s *Store) NewsClicked(ctx context.Context, newsletter, customer int64) {
	_, _ = s.pool.Exec(ctx, `UPDATE newsletter_sends SET clicked_at = COALESCE(clicked_at, now()), opened_at = COALESCE(opened_at, now())
		WHERE newsletter_id = $1 AND customer_id = $2`, newsletter, customer)
}

// NewsUnsubscribedFrom counts an unsubscribe through a newsletter's link.
func (s *Store) NewsUnsubscribedFrom(ctx context.Context, newsletter int64) {
	_, _ = s.pool.Exec(ctx, `UPDATE newsletters SET unsubscribed = unsubscribed + 1 WHERE id = $1`, newsletter)
}

// NewsStats: a newsletter's numbers.
type NewsStats struct {
	Sent       int `json:"sent"`
	Failed     int `json:"failed"`  // everybody it was not (or not surely) sent to
	Refused    int `json:"refused"` // of them: the address takes no mail
	Unclear    int `json:"unclear"` // of them: sent, but the mail server's answer was lost
	Opened     int `json:"opened"`
	Clicked    int `json:"clicked"`
	Delivered  int `json:"delivered"`
	Bounced    int `json:"bounced"`
	Complained int `json:"complained"`
}

func (s *Store) NewsletterStats(ctx context.Context, id int64) (NewsStats, error) {
	var st NewsStats
	err := s.pool.QueryRow(ctx, `SELECT count(*) FILTER (WHERE state = 'sent'), count(*) FILTER (WHERE state NOT IN ('sent', 'sending')),
		count(*) FILTER (WHERE state = 'refused'), count(*) FILTER (WHERE state = 'unclear'),
		count(opened_at), count(clicked_at), count(*) FILTER (WHERE delivery = 'delivered'), count(*) FILTER (WHERE delivery = 'bounced'),
		count(*) FILTER (WHERE delivery = 'complained') FROM newsletter_sends WHERE newsletter_id = $1`, id).
		Scan(&st.Sent, &st.Failed, &st.Refused, &st.Unclear, &st.Opened, &st.Clicked, &st.Delivered, &st.Bounced, &st.Complained)
	return st, err
}

// NewsUnsent is a recipient a newsletter was not (or not surely) sent to.
type NewsUnsent struct {
	CustomerID int64     `json:"customer_id"`
	Email      string    `json:"email"`
	State      string    `json:"state"` // failed | refused | unclear
	Error      string    `json:"error"`
	At         time.Time `json:"at"`
}

// NewsletterUnsent: the newest 200 of them.
func (s *Store) NewsletterUnsent(ctx context.Context, id int64) ([]NewsUnsent, error) {
	rows, err := s.pool.Query(ctx, `SELECT c.id, c.email, n.state, n.error, n.created_at FROM newsletter_sends n JOIN customers c ON c.id = n.customer_id
		WHERE n.newsletter_id = $1 AND n.state NOT IN ('sent', 'sending') ORDER BY n.created_at DESC, c.id LIMIT 200`, id)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsUnsent{}
	for rows.Next() {
		var u NewsUnsent
		if err := rows.Scan(&u.CustomerID, &u.Email, &u.State, &u.Error, &u.At); err != nil {
			return nil, err
		}
		out = append(out, u)
	}
	return out, rows.Err()
}

// NewsletterTemplate: one of the panel's own starting points.
type NewsletterTemplate struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	Subject   string    `json:"subject"`
	Preheader string    `json:"preheader"`
	Body      string    `json:"body"`
	Format    string    `json:"format"`
	CreatedBy string    `json:"created_by"`
	CreatedAt time.Time `json:"created_at"`
}

func (s *Store) NewsletterTemplates(ctx context.Context) ([]NewsletterTemplate, error) {
	rows, err := s.pool.Query(ctx, `SELECT id, name, subject, preheader, body, format, created_by, created_at FROM newsletter_templates ORDER BY name LIMIT 200`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := []NewsletterTemplate{}
	for rows.Next() {
		var t NewsletterTemplate
		if err := rows.Scan(&t.ID, &t.Name, &t.Subject, &t.Preheader, &t.Body, &t.Format, &t.CreatedBy, &t.CreatedAt); err != nil {
			return nil, err
		}
		out = append(out, t)
	}
	return out, rows.Err()
}

func (s *Store) SaveNewsletterTemplate(ctx context.Context, t NewsletterTemplate) (int64, error) {
	var id int64
	err := s.pool.QueryRow(ctx, `INSERT INTO newsletter_templates (name, subject, preheader, body, format, created_by) VALUES ($1, $2, $3, $4, $5, $6) RETURNING id`,
		t.Name, t.Subject, t.Preheader, t.Body, t.Format, t.CreatedBy).Scan(&id)
	return id, mapErr(err)
}

func (s *Store) DeleteNewsletterTemplate(ctx context.Context, id int64) error {
	return s.exec1(ctx, `DELETE FROM newsletter_templates WHERE id = $1`, id)
}
