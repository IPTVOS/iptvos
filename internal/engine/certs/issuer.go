// Package certs gives the play domain its certificate (plan 21, section 11):
// Main obtains it with ACME HTTP-01 and renews it; every LB serves it.
//
// HTTP-01 with round-robin DNS: Let's Encrypt may ask any LB for the
// challenge, so Main pushes each challenge answer to every LB (Publish)
// before it asks the CA to validate. No DNS record is needed.
package certs

import (
	"context"
	"crypto/ecdsa"
	"crypto/elliptic"
	"crypto/rand"
	"crypto/x509"
	"crypto/x509/pkix"
	"encoding/pem"
	"errors"
	"fmt"
	"io"
	"net"
	"net/http"
	"time"

	"golang.org/x/crypto/acme"
)

// Issuer obtains certificates from an ACME CA (Main side).
type Issuer struct {
	Client *acme.Client // Key, DirectoryURL and HTTPClient set by the caller
	// Publish makes a challenge answer available on every LB (and on Main);
	// Unpublish removes it. Publish must return only once every LB serves
	// the answer (the control stream does not acknowledge: check with
	// SelfCheck), or the CA may ask an LB too early, which counts against
	// the CA's failed-validation limit.
	Publish   func(ctx context.Context, token, keyAuth string) error
	Unpublish func(token string)
	// Profile is the CA's certificate profile to ask for ("": its
	// default). Let's Encrypt issues certificates for IP addresses only
	// with its short-lived profile (ProfileShortLived, about 6 days).
	Profile string
}

// ProfileShortLived is Let's Encrypt's profile of short-lived certificates
// (about 160 hours), the one that may name IP addresses.
const ProfileShortLived = "shortlived"

// identifiers splits names into ACME identifiers: IP addresses as "ip",
// the rest as "dns".
func identifiers(names []string) (ids []acme.AuthzID, dns []string, ips []net.IP) {
	for _, n := range names {
		if ip := net.ParseIP(n); ip != nil {
			ids = append(ids, acme.AuthzID{Type: "ip", Value: ip.String()})
			ips = append(ips, ip)
			continue
		}
		ids = append(ids, acme.AuthzID{Type: "dns", Value: n})
		dns = append(dns, n)
	}
	return ids, dns, ips
}

// Obtain gets a certificate for domains. It returns the chain and the new
// private key as PEM and the certificate's expiry.
func (i *Issuer) Obtain(ctx context.Context, domains []string) (certPEM, keyPEM []byte, notAfter time.Time, err error) {
	if len(domains) == 0 {
		return nil, nil, time.Time{}, errors.New("certs: no domain")
	}
	if _, err := i.Client.Register(ctx, &acme.Account{}, acme.AcceptTOS); err != nil && !errors.Is(err, acme.ErrAccountAlreadyExists) {
		return nil, nil, time.Time{}, fmt.Errorf("certs: account: %w", err)
	}
	ids, dns, ips := identifiers(domains)
	var opts []acme.OrderOption
	if i.Profile != "" {
		opts = append(opts, acme.WithOrderIssuanceProfile(acme.ProfileName(i.Profile)))
	}
	order, err := i.Client.AuthorizeOrder(ctx, ids, opts...)
	if err != nil {
		return nil, nil, time.Time{}, fmt.Errorf("certs: order: %w", err)
	}
	for _, u := range order.AuthzURLs {
		if err := i.authorize(ctx, u); err != nil {
			return nil, nil, time.Time{}, err
		}
	}
	uri, finalize := order.URI, order.FinalizeURL
	if order, err = i.Client.WaitOrder(ctx, uri); err != nil {
		return nil, nil, time.Time{}, fmt.Errorf("certs: order not ready: %w", err)
	}
	if order.URI == "" {
		order.URI = uri
	}
	if order.FinalizeURL == "" {
		order.FinalizeURL = finalize
	}
	key, err := ecdsa.GenerateKey(elliptic.P256(), rand.Reader)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	// an IP address is never the common name (only a DNS name may be)
	tpl := &x509.CertificateRequest{DNSNames: dns, IPAddresses: ips}
	if len(dns) > 0 {
		tpl.Subject = pkix.Name{CommonName: dns[0]}
	}
	csr, err := x509.CreateCertificateRequest(rand.Reader, tpl, key)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	der, _, err := i.Client.CreateCertFromOrder(ctx, order, csr, true)
	if err != nil {
		return nil, nil, time.Time{}, fmt.Errorf("certs: finalize: %w", err)
	}
	if len(der) == 0 {
		return nil, nil, time.Time{}, errors.New("certs: empty chain")
	}
	leaf, err := x509.ParseCertificate(der[0])
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	for _, d := range der {
		certPEM = append(certPEM, pem.EncodeToMemory(&pem.Block{Type: "CERTIFICATE", Bytes: d})...)
	}
	kd, err := x509.MarshalPKCS8PrivateKey(key)
	if err != nil {
		return nil, nil, time.Time{}, err
	}
	return certPEM, pem.EncodeToMemory(&pem.Block{Type: "PRIVATE KEY", Bytes: kd}), leaf.NotAfter, nil
}

func (i *Issuer) authorize(ctx context.Context, url string) error {
	authz, err := i.Client.GetAuthorization(ctx, url)
	if err != nil {
		return fmt.Errorf("certs: authorization: %w", err)
	}
	if authz.Status == acme.StatusValid {
		return nil
	}
	var chal *acme.Challenge
	for _, c := range authz.Challenges {
		if c.Type == "http-01" {
			chal = c
			break
		}
	}
	if chal == nil {
		return fmt.Errorf("certs: no http-01 challenge for %s", authz.Identifier.Value)
	}
	keyAuth, err := i.Client.HTTP01ChallengeResponse(chal.Token)
	if err != nil {
		return err
	}
	if err := i.Publish(ctx, chal.Token, keyAuth); err != nil {
		return fmt.Errorf("certs: publish challenge: %w", err)
	}
	defer i.Unpublish(chal.Token)
	if _, err := i.Client.Accept(ctx, chal); err != nil {
		return fmt.Errorf("certs: accept: %w", err)
	}
	if _, err := i.Client.WaitAuthorization(ctx, authz.URI); err != nil {
		return fmt.Errorf("certs: %s not validated: %w", authz.Identifier.Value, err)
	}
	return nil
}

// Renewer keeps a certificate fresh (Main side).
type Renewer struct {
	Issuer  *Issuer
	Domains []string
	// Current returns the stored chain (nil when there is none).
	Current func() []byte
	// Save stores a new chain and key (the key encrypted, see Seal) and
	// sends both to the LBs. The wiring also re-sends the stored pair to an
	// LB that (re)connects, since a control message can be dropped.
	Save func(certPEM, keyPEM []byte) error
	// Alarm is called while the certificate is within AlarmAt of its expiry
	// (or missing) and renewing failed.
	Alarm func(left time.Duration, err error)

	RenewBefore time.Duration // default 30 days
	AlarmAt     time.Duration // default 21 days
	Timeout     time.Duration // one attempt; default 5 min
	now         func() time.Time

	pendingCert, pendingKey []byte // obtained but not saved yet
}

// Check renews when the certificate is missing or expires within
// RenewBefore. It returns whether it renewed. A certificate obtained but
// not saved is saved on the next Check instead of asking the CA again.
func (r *Renewer) Check(ctx context.Context) (bool, error) {
	before, alarmAt, timeout := r.RenewBefore, r.AlarmAt, r.Timeout
	if before <= 0 {
		before = 30 * 24 * time.Hour
	}
	if alarmAt <= 0 {
		alarmAt = 21 * 24 * time.Hour
	}
	if timeout <= 0 {
		timeout = 5 * time.Minute
	}
	now := time.Now
	if r.now != nil {
		now = r.now
	}
	left := time.Duration(0)
	if cur := r.Current(); cur != nil {
		if leaf, err := leafOf(cur); err == nil {
			left = leaf.NotAfter.Sub(now())
		}
	}
	if left > before {
		return false, nil
	}
	ctx, cancel := context.WithTimeout(ctx, timeout)
	defer cancel()
	var err error
	if r.pendingCert == nil {
		r.pendingCert, r.pendingKey, _, err = r.Issuer.Obtain(ctx, r.Domains)
		if err != nil {
			r.pendingCert, r.pendingKey = nil, nil
		}
	}
	if err == nil {
		if err = r.Save(r.pendingCert, r.pendingKey); err == nil {
			r.pendingCert, r.pendingKey = nil, nil
		}
	}
	if err != nil {
		if left <= alarmAt && r.Alarm != nil {
			r.Alarm(left, err)
		}
		return false, err
	}
	return true, nil
}

// Run checks every interval (at least an hour; a day is plenty) until ctx
// ends.
func (r *Renewer) Run(ctx context.Context, every time.Duration) {
	every = max(every, time.Hour)
	for {
		_, _ = r.Check(ctx)
		select {
		case <-ctx.Done():
			return
		case <-time.After(every):
		}
	}
}

// SelfCheck asks every LB (host:port of its port 80) for a challenge answer
// with the play domain as Host, so Publish can wait until all of them serve
// it before the CA is asked.
func SelfCheck(ctx context.Context, lbs []string, domain, token, keyAuth string) error {
	hc := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	for _, lb := range lbs {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, "http://"+lb+challengePath+token, nil)
		if err != nil {
			return err
		}
		req.Host = domain
		resp, err := hc.Do(req)
		if err != nil {
			return fmt.Errorf("certs: %s: %w", lb, err)
		}
		body, _ := io.ReadAll(io.LimitReader(resp.Body, 1024))
		resp.Body.Close()
		if resp.StatusCode != http.StatusOK || string(body) != keyAuth {
			return fmt.Errorf("certs: %s does not serve the answer yet", lb)
		}
	}
	return nil
}

func leafOf(chain []byte) (*x509.Certificate, error) {
	b, _ := pem.Decode(chain)
	if b == nil {
		return nil, errors.New("certs: no certificate")
	}
	return x509.ParseCertificate(b.Bytes)
}
