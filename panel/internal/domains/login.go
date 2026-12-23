package domains

import "context"

// LoginURL is the operator's login DNS (the first enabled login domain, as
// https://host; "" = none): the server address in access data and apps.
func (s *Service) LoginURL() string {
	list, _ := s.snapshot(context.Background())
	for i := range list {
		if list[i].Enabled && list[i].HasRole("login") && list[i].OwnerID == nil {
			return "https://" + list[i].Host
		}
	}
	return ""
}
