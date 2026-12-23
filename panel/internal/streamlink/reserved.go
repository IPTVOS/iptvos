package streamlink

// Names no play address takes (#190, #198): Caddy on the panel's server
// already answers for them in its own way, and a play address of the same
// name would change what they serve (a viewer-only Main name answers no
// panel; a load balancer's address sends the name's DNS away from the
// panel):
//
//   - the panel's own address (PUBLIC_URL's host, DOMAIN),
//   - a shop's or a storefront's domain (Settings › Domains),
//   - a reseller's brand (white label) domain (its DNS),
//   - a name of the play certificate: refused on Main (on a load balancer
//     it is the play domain's place).

import (
	"context"
	"errors"
	"strings"
)

var errNameReserved = errors.New("streamlink: the name is one of the panel's own")

// reservedName tells whether name is one of the panel's own names (play:
// the play certificate's names count as well).
func (e *Engine) reservedName(ctx context.Context, name string, play bool) (bool, error) {
	name = strings.ToLower(strings.TrimSuffix(strings.Trim(name, "[]"), "."))
	if name == "" {
		return false, nil
	}
	if strings.EqualFold(publicHost(e.o.PublicURL), name) || strings.EqualFold(strings.TrimSuffix(e.o.PanelDomain, "."), name) {
		return true, nil
	}
	if play {
		if inList(e.playSnap().domains, name) {
			return true, nil
		}
		raw, err := e.d.setting(ctx, settingPlayDomains, "") // set, not yet renewed
		if err != nil {
			return false, err
		}
		if inList(strings.Fields(raw), name) {
			return true, nil
		}
	}
	var taken bool
	err := e.o.Pool.QueryRow(ctx, `SELECT
		EXISTS (SELECT 1 FROM domains WHERE host = $1 AND ('shop' = ANY (roles) OR storefront_id IS NOT NULL))
		OR EXISTS (SELECT 1 FROM admins WHERE dns <> ''
			AND regexp_replace(regexp_replace(lower(dns), '^https?://', ''), '[:/].*$', '') = $1)`, name).Scan(&taken)
	return taken, err
}
