package manage

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"os"
	"strconv"
	"strings"
	"time"

	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/mailkit"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The hourly jobs: closed storefronts leave after 30 days, published ones
// are compared with the others again (another storefront may have moved
// towards them), and buyers are asked for a review a few days after they paid.

// Run does the jobs shortly after the start and then every hour.
func (s *Service) Run(ctx context.Context) {
	t := time.NewTimer(2 * time.Minute)
	defer t.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-t.C:
		}
		s.runJobs(ctx)
		t.Reset(time.Hour)
	}
}

func (s *Service) runJobs(ctx context.Context) {
	jobs := []struct {
		name string
		fn   func(context.Context) error
	}{{"purge", s.purgeClosed}, {"distinct", s.recheckPublished}, {"reviews", s.inviteReviews}}
	for _, j := range jobs {
		if ctx.Err() != nil {
			return
		}
		if err := j.fn(ctx); err != nil {
			s.log.Warn("log.sf_job_failed", "job", j.name, "error", err.Error())
		}
	}
}

// purgeClosed deletes the storefronts that were closed more than 30 days
// ago, with their uploads.
func (s *Service) purgeClosed(ctx context.Context) error {
	list, err := s.st.StorefrontsToPurge(ctx)
	if err != nil {
		return err
	}
	for _, c := range list {
		if err := s.st.DeleteStorefront(ctx, c.ID); err != nil {
			return err
		}
		_ = os.RemoveAll(s.mediaDir(c.Slug))
	}
	if len(list) > 0 {
		s.doms.Invalidate()
		s.changed()
	}
	return nil
}

// recheckPublished runs the distinctness check of every published
// storefront again and keeps the result: one that fails now stays online,
// its editor shows the findings.
func (s *Service) recheckPublished(ctx context.Context) error {
	list, err := s.st.ListStorefronts(ctx, store.StorefrontFilter{NotClosed: true})
	if err != nil {
		return err
	}
	for i := range list {
		f := &list[i]
		if f.Status != "published" || (f.IsDefault && f.Landing == "spa") {
			continue
		}
		was := f.Distinct.Passed
		d, err := s.check(ctx, f)
		if err != nil {
			return err
		}
		if d.Passed != was {
			s.changed()
		}
	}
	return nil
}

// Buyers are asked 3 to 10 days after they paid: long enough to have used
// the line, and an order that was missed for a few days is still asked.
const (
	reviewAfter = 3 * 24 * time.Hour
	reviewUntil = 10 * 24 * time.Hour
)

// inviteReviews writes to the buyers of storefronts that collect reviews.
// The link carries a token only the buyer has; the database keeps its hash.
func (s *Service) inviteReviews(ctx context.Context) error {
	if s.mail == nil || !s.mail.Enabled() {
		return nil
	}
	now := time.Now()
	orders, err := s.st.OrdersToReview(ctx, now.Add(-reviewUntil), now.Add(-reviewAfter))
	if err != nil {
		return err
	}
	fronts := map[int64]*store.Storefront{}
	for _, o := range orders {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		f, seen := fronts[o.StorefrontID]
		if !seen {
			f, _ = s.st.StorefrontByID(ctx, o.StorefrontID)
			fronts[o.StorefrontID] = f
		}
		if f == nil || f.Status != "published" || !f.Options.Reviews || f.PrimaryHost == "" {
			continue
		}
		token, err := randomToken()
		if err != nil {
			return err
		}
		lang := reviewLang(f, o.Lang)
		sum := sha256.Sum256([]byte(token))
		// noted first: a buyer is asked once, also when the mail fails
		fresh, err := s.st.InviteReview(ctx, f.ID, o.CustomerID, o.OrderID, hex.EncodeToString(sum[:]), lang)
		if err != nil {
			return err
		}
		if !fresh {
			continue
		}
		if err := s.mail.Send(ctx, s.reviewMail(f, o, lang, "https://"+f.PrimaryHost+"/review/"+token)); err != nil {
			s.log.Warn("log.sf_job_failed", "job", "review mail "+strconv.FormatInt(o.OrderID, 10), "error", err.Error())
		}
	}
	return nil
}

// reviewLang is the language a buyer is written to: the customer's when the
// storefront has it, else the storefront's main one.
func reviewLang(f *store.Storefront, customer string) string {
	if customer != "" && f.HasLang(customer) {
		return customer
	}
	return f.DefaultLang
}

// reviewMail is the invitation in the storefront's name and colour.
func (s *Service) reviewMail(f *store.Storefront, o store.ReviewOrder, lang, link string) mailer.Message {
	lang = s.b.Resolve(lang)
	t := func(key string, args ...string) string { return s.b.T(lang, key, args...) }
	brand := mailkit.Brand{Name: f.Name, Color: f.Tokens["primary"]}
	if f.Logo != "" && !strings.HasSuffix(f.Logo, ".svg") { // mail programs do not show SVG
		brand.Logo = "https://" + f.PrimaryHost + f.Logo
	}
	// names and the order's text go in as values, never as part of the template
	vals := map[string]string{"link": link, "shop": f.Name, "what": strings.TrimSpace(o.Description)}
	body := t("mail.sf_review_text", "name", "{{shop}}")
	if vals["what"] != "" {
		body += "\n\n" + t("mail.sf_review_order", "what", "{{what}}")
	}
	body += "\n\n{{link}}\n\n" + t("mail.sf_review_note")
	r := mailkit.Render(brand, mailkit.Content{Subject: t("mail.sf_review_subject", "name", "{{shop}}"), Body: body, Button: t("mail.sf_review_button")}, vals, "", "")
	return mailer.Message{Category: "review", To: o.Email, Subject: r.Subject, Text: r.Text, HTML: r.HTML, FromName: f.Name, ReplyTo: f.Support.Email}
}
