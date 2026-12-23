package manage

import (
	"net/http"

	"github.com/IPTVOS/iptvos/panel/internal/httpx"
	"github.com/IPTVOS/iptvos/panel/internal/store"
)

// The storefronts' settings of the operator: whether reseller storefronts
// may sell through another shop (e.g. WHMCS). Switched off, their plans go
// back to the checkout and a reseller cannot pick the mode any more.

type storefrontSettings struct {
	ExternalForResellers bool `json:"external_for_resellers"`
}

func (s *Service) getSettings(w http.ResponseWriter, r *http.Request) {
	a := who(r)
	httpx.JSON(w, http.StatusOK, map[string]any{"external_for_resellers": s.st.ExternalShopForResellers(r.Context()),
		"can_edit": a.staff && a.canWrite()})
}

func (s *Service) putSettings(w http.ResponseWriter, r *http.Request) {
	if a := who(r); !a.staff || !a.canWrite() {
		httpx.Error(w, r, s.b, http.StatusForbidden, "error.insufficient_role")
		return
	}
	var in storefrontSettings
	if err := decode(w, r, &in, 1<<10); err != nil {
		s.bad(w, r, err.Error())
		return
	}
	v := "0"
	if in.ExternalForResellers {
		v = "1"
	}
	if err := s.st.SetSetting(r.Context(), store.ExternalShopSetting, v); err != nil {
		s.fail(w, r, err)
		return
	}
	s.changed() // the reseller storefronts' pages change
	s.getSettings(w, r)
}
