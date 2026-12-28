package billing

import "context"

// gateway is what the billing service needs from a crypto payment server.
// Everything else (orders, delivery, coupons, credits) is the panel's own and
// does not depend on which server took the money.
//
// Invoice status and additionalStatus have the same names for every gateway:
// New | Processing | Settled | Expired | Invalid and None | PaidPartial |
// PaidOver. A gateway translates its own states into these.
type gateway interface {
	// StoreName checks the connection and the key.
	StoreName(ctx context.Context) (string, error)
	// CreateInvoice opens a payment; the buyer pays on its CheckoutLink.
	CreateInvoice(ctx context.Context, cents int, currency, orderRef, desc, email, redirectURL string) (*invoice, error)
	Invoice(ctx context.Context, id string) (*invoice, error)
	// PaidCents is the money received, in the invoice's currency.
	PaidCents(ctx context.Context, id string) (int, error)
	// CreateWebhook registers the panel's address; DeleteWebhook of an
	// unknown id is not an error.
	CreateWebhook(ctx context.Context, hookURL, secret string) (string, error)
	DeleteWebhook(ctx context.Context, id string) error
}

var _ gateway = (*iptvosPay)(nil)

// invoice is a payment in the panel's terms.
type invoice struct {
	ID               string
	Status           string // New | Processing | Expired | Invalid | Settled
	CheckoutLink     string
	Amount           string
	Currency         string
	AdditionalStatus string // None | PaidPartial | PaidOver | Review
}
