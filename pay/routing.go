package main

// Routes select notifications without changing the payment.updated wire format.
func validRoute(route string) bool {
	switch route {
	case "", "all", "paid", "review", "final":
		return true
	}
	return false
}
func matchesRoute(route, status, exception string, refunded bool) bool {
	switch route {
	case "", "all":
		return true
	case "paid":
		return !refunded && status == "paid"
	case "review":
		return refunded || status == "failed" || exception != "" && exception != "none"
	case "final":
		return refunded || status == "paid" || status == "expired" || status == "failed"
	}
	return false
}
