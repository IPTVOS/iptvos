package billing

import (
	"context"
	"strings"

	"github.com/IPTVOS/iptvos/panel/internal/listformat"
	"github.com/IPTVOS/iptvos/panel/internal/mailer"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// LineAccess is what a shop customer needs to start watching.
type LineAccess struct {
	Kind      string `json:"kind"` // line | mag
	Username  string `json:"username,omitempty"`
	Password  string `json:"password,omitempty"`
	Server    string `json:"server"`
	M3U       string `json:"m3u,omitempty"`
	Portal    string `json:"portal,omitempty"`
	MAC       string `json:"mac,omitempty"`
	PortalKey string `json:"portal_key,omitempty"` // the token of the portal URL: with the MAC it signs the customer in to the customer area
	Account   string `json:"account"`              // customer area
	ExpDate   string `json:"exp_date,omitempty"`

	// the lists of receivers ("More devices"), while playlists are on;
	// LinksPlain: the files themselves carry the login
	Devices    []listformat.DeviceLink `json:"devices,omitempty"`
	LinksPlain bool                    `json:"links_plain,omitempty"`

	// PasswordHidden: shown to a panel account that may not read line
	// passwords (WithoutLogin).
	PasswordHidden bool `json:"password_hidden,omitempty"`
}

// WithoutLogin takes out what signs in to a line with its password: the
// password and every address that carries it. A MAG line has none; its
// portal address stays, as in the panel.
func (a *LineAccess) WithoutLogin() {
	if a.Kind == "mag" {
		return
	}
	a.Password, a.M3U, a.Devices, a.LinksPlain, a.PasswordHidden = "", "", nil, false, true
}

// Access returns the access data of the line an order created.
// base is the panel address the customer uses (the owner's DNS for lines of
// resellers).
func (s *Service) Access(ctx context.Context, u *store.User, base string) (*LineAccess, error) {
	a := &LineAccess{Kind: u.Kind, Server: base, Account: base + "/account"}
	if end := u.PlayableUntil(); end != nil {
		a.ExpDate = end.In(s.set.Get().Location()).Format("2006-01-02")
	}
	if u.Kind == "mag" {
		tok, err := s.st.EnsurePortalToken(ctx, u)
		if err != nil {
			return nil, err
		}
		a.Portal, a.PortalKey = store.PortalURL(s.set.Get().MagPortalBase(base), tok), tok
		if list, err := s.st.LineDevices(ctx, u.ID); err == nil && len(list) > 0 {
			a.MAC = list[0].MAC
		}
		return a, nil
	}
	a.Username = u.Username
	if u.PasswordEnc != nil {
		pw, err := s.box.Open(*u.PasswordEnc)
		if err != nil {
			return nil, err
		}
		a.Password = pw
		v := s.set.Get()
		a.M3U = v.PlaylistURL(base, u.Username, pw, "m3u_plus", "ts")
		if v.PlaylistEnabled {
			a.LinksPlain = v.PlaylistLinks == "legacy" // a stored password means SECRET_KEY is set: the links can be sealed
			a.Devices = listformat.DeviceLinks(listformat.Vars{Server: v.ServerName, User: u.Username},
				func(typ string) string { return v.PlaylistURL(base, u.Username, pw, typ, "ts") })
		}
	}
	return a, nil
}

// mailLine sends a shop customer the access data of the new line.
func (s *Service) mailLine(ctx context.Context, o *store.Order, u *store.User) {
	if s.mail == nil || !s.mail.Enabled() {
		return
	}
	// A reseller's line is reached under the reseller's address, else under
	// the operator's login domain, else the panel's address, as in the customer
	// area; the mail of a storefront carries its name and points to its own
	// customer area.
	base, account := "", ""
	if u.OwnerID != nil {
		if dns, err := s.st.EffectiveDNS(ctx, *u.OwnerID); err == nil {
			base = strings.TrimRight(dns, "/")
		}
	}
	if base == "" {
		base, account = s.webURL(), s.webURL()+"/account"
		if s.loginURL != nil {
			if l := s.loginURL(); l != "" {
				base = l
			}
		}
	}
	a, err := s.Access(ctx, u, base)
	if err != nil {
		return
	}
	if account != "" {
		a.Account = account
	}
	name, site := s.frontBrand(ctx, o.StorefrontID)
	if site != "" {
		a.Account = site + "/account"
	}
	lang, customer := s.b.Default(), ""
	if o.CustomerID != nil {
		if c, err := s.st.CustomerByID(ctx, *o.CustomerID); err == nil {
			lang, customer = s.b.Resolve(c.Lang, "", ""), c.Name
		}
	}
	t := func(k string, args ...string) string { return s.b.T(lang, k, args...) }
	var acc strings.Builder // the access part: the same in the template and the plain text
	switch {
	case a.Kind == "mag" && a.Portal != "":
		acc.WriteString(t("mail.line_mag", "portal", a.Portal, "mac", a.MAC, "key", a.PortalKey))
	case a.Kind == "mag":
		acc.WriteString(t("mail.line_mag_hidden", "mac", a.MAC, "key", a.PortalKey))
	default:
		acc.WriteString(t("mail.line_xtream", "server", a.Server, "username", a.Username, "password", a.Password) + "\n\n")
		acc.WriteString(t("mail.line_m3u") + "\n" + a.M3U)
	}
	if done, err := s.sendTemplate(ctx, "line", lang, o.Email, s.withBrand(ctx, o.StorefrontID, map[string]string{"access": acc.String(), "line.username": a.Username, "line.expires": a.ExpDate, "account.url": a.Account, "customer.name": customer, "customer.email": o.Email})); done {
		if err != nil {
			s.log.Warn("log.billing_mail_failed", "order", o.Ref[:8], "error", err.Error())
		}
		return
	}
	var b strings.Builder
	b.WriteString(t("mail.line_hello", "name", name) + "\n\n" + acc.String() + "\n\n")
	b.WriteString(t("mail.line_expires", "date", a.ExpDate) + "\n")
	b.WriteString(t("mail.line_account", "url", a.Account) + "\n")
	err = s.mail.Send(ctx, mailer.Message{Category: "order", To: o.Email, Subject: t("mail.line_subject", "name", name), Text: b.String(), FromName: name}) // the access data of a paid order
	if err != nil {
		s.log.Warn("log.billing_mail_failed", "order", o.Ref[:8], "error", err.Error())
	}
}
