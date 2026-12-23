package notify

import (
	"context"

	"github.com/IPTVOS/iptvos/panel/internal/credit"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// MailCreditsLow tells account a that a line charge took its balance below
// its threshold (credits.low, Account › API keys): top up before orders of
// its billing system fail. No e-mail set up, no address: nothing is sent.
func (s *Service) MailCreditsLow(ctx context.Context, a *store.Admin, balance credit.Amount) error {
	if s.mail == nil || !s.mail.Enabled() || a.Email == "" || a.Disabled {
		return nil
	}
	lang := a.Lang
	if lang == "" {
		lang = s.b.Default()
	}
	n, at := balance.String(), a.CreditsLowAt.String()
	body := s.b.T(lang, "mail.credits_low_body", "name", a.Username, "n", n, "at", at)
	if s.publicURL != "" {
		body += "\n\n" + s.publicURL + s.accountPath(a.Role) + "/account"
	}
	return s.mail.Send(ctx, mailer.Message{Category: "credits_low", To: a.Email,
		Subject: "[" + s.serverName() + "] " + s.b.T(lang, "mail.credits_low_subject", "n", n), Text: body})
}
