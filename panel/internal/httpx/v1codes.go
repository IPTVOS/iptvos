package httpx

import "strings"

// Reseller API v1 (/api/v1/…) answers errors with stable codes instead of
// the panel's message keys: {"error":{"code":"insufficient_credits","message":…}}.
// The codes are part of the frozen v1 contract – add new ones, never rename
// or reuse one. The message stays localized and may change.
const (
	CodeBadRequest            = "bad_request"
	CodeUnauthorized          = "unauthorized"
	CodeForbidden             = "forbidden"
	CodeScopeMissing          = "scope_missing"
	CodeIPNotAllowed          = "ip_not_allowed"
	CodeAPIDisabled           = "api_disabled"
	CodeNotFound              = "not_found"
	CodeConflict              = "conflict"
	CodeRateLimited           = "rate_limited"
	CodeInternal              = "internal_error"
	CodeIdempotencyKeyInvalid = "idempotency_key_invalid"
	CodeIdempotencyKeyReused  = "idempotency_key_reused"
	CodeIdempotencyInProgress = "idempotency_in_progress"
	CodeInsufficientCredits   = "insufficient_credits"
	CodePackageDisabled       = "package_disabled"
	CodeLineBanned            = "line_banned"
	CodeLineNeverExpires      = "line_never_expires" // a line without an end date is not renewed (409)
	CodeUsernameTaken         = "username_taken"
	CodeMACTaken              = "mac_taken"
	CodeExternalRefTaken      = "external_ref_taken"
	CodePlanOverdue           = "plan_overdue"        // the account's unlimited plan is unpaid (402)
	CodePlanLineLimit         = "plan_line_limit"     // the unlimited plan's line limit is reached
	CodeTrialsOff             = "trials_off"          // the account may not make trial lines
	CodeTrialLimit            = "trial_limit"         // trial lines of today / active trial lines used up
	CodePublicURLMissing      = "public_url_missing"  // the panel knows no public address for links yet (PUBLIC_URL, 503)
	CodePackageNotAllowed     = "package_not_allowed" // a package the reseller's permissions do not let it sell (403)
	CodeDeleteLinesOff        = "delete_lines_off"    // the reseller may not delete lines (403)
	CodeKeyExpired            = "key_expired"         // the API key's time is up (401)
	// Reseller accounts and connections (resellers.go, connections.go in apiv1).
	CodeAccountExists           = "account_exists"            // the username or e-mail is taken (409)
	CodeCreateResellersOff      = "create_resellers_off"      // the reseller may not open accounts below it (403)
	CodeGroupNotAllowed         = "group_not_allowed"         // a group the caller's group may not open (403)
	CodeGroupNotFound           = "group_not_found"           // no such reseller group (400)
	CodeEmailDisabled           = "email_disabled"            // no password given and the panel sends no e-mail (400)
	CodeInvalidAmount           = "invalid_amount"            // a credit amount of 0 or beyond ±1,000,000 (400)
	CodePriceTooLow             = "price_too_low"             // a price below 0.1 credit (400)
	CodeLinesPausedByTeam       = "lines_paused_by_team"      // the team paused the lines: only the team resumes them (403)
	CodeStreamServerUnavailable = "stream_server_unavailable" // the stream servers did not answer (502)
	CodeMaintenanceReadOnly     = "maintenance_read_only"     // maintenance: reseller accounts read, they change nothing (503)
	CodeTrialMinCredits         = "trial_min_credits"         // fewer credits than the account needs to make trial lines (409)
	CodeRestrictionsOff         = "restrictions_off"          // the reseller may not change a line's restrictions (403)
	// Add-ons (addons.go in apiv1).
	CodeAddonNotPossible = "addon_not_possible" // the line takes no add-on now: no package, a trial, switched off, expired, without an end, not started, every channel already (409)
	CodeAddonNoFit       = "addon_no_fit"       // the add-on is not for the line's package (409)
	CodeAddonNotAllowed  = "addon_not_allowed"  // no such add-on, or not the account's to sell (403)
)

// v1Codes maps panel message keys to v1 codes. A key that is not listed
// falls back to CodeForbidden, CodeNotFound … by status (V1Code).
var v1Codes = map[string]string{
	"error.bad_request":               CodeBadRequest,
	"error.unauthorized":              CodeUnauthorized,
	"error.forbidden":                 CodeForbidden,
	"error.insufficient_role":         CodeForbidden,
	"error.session_required":          CodeForbidden,
	"error.api_key_scope":             CodeScopeMissing,
	"error.api_key_ip_denied":         CodeIPNotAllowed,
	"error.api_disabled":              CodeAPIDisabled,
	"error.not_found":                 CodeNotFound,
	"error.conflict":                  CodeConflict,
	"error.rate_limited":              CodeRateLimited,
	"error.internal":                  CodeInternal,
	"error.idempotency_key_invalid":   CodeIdempotencyKeyInvalid,
	"error.idempotency_key_reused":    CodeIdempotencyKeyReused,
	"error.idempotency_in_progress":   CodeIdempotencyInProgress,
	"error.insufficient_credits":      CodeInsufficientCredits,
	"error.package_disabled":          CodePackageDisabled,
	"error.line_banned":               CodeLineBanned,
	"error.line_never_expires":        CodeLineNeverExpires,
	"error.username_taken":            CodeUsernameTaken,
	"error.stb_mac_taken":             CodeMACTaken,
	"error.external_ref_taken":        CodeExternalRefTaken,
	"error.plan_overdue":              CodePlanOverdue,
	"error.plan_line_limit":           CodePlanLineLimit,
	"error.trials_off":                CodeTrialsOff,
	"error.trial_day_limit":           CodeTrialLimit,
	"error.trial_active_limit":        CodeTrialLimit,
	"error.public_url_missing":        CodePublicURLMissing,
	"error.package_not_allowed":       CodePackageNotAllowed,
	"error.delete_lines_off":          CodeDeleteLinesOff,
	"error.api_key_expired":           CodeKeyExpired,
	"error.admin_exists":              CodeAccountExists,
	"error.create_subs_off":           CodeCreateResellersOff,
	"error.sub_group_not_allowed":     CodeGroupNotAllowed,
	"error.group_not_found":           CodeGroupNotFound,
	"error.email_disabled":            CodeEmailDisabled,
	"error.invalid_amount":            CodeInvalidAmount,
	"error.price_min_credit":          CodePriceTooLow,
	"error.lines_paused_by_team":      CodeLinesPausedByTeam,
	"error.stream_server_unavailable": CodeStreamServerUnavailable,
	"error.maintenance_read_only":     CodeMaintenanceReadOnly,
	"error.trial_min_credits":         CodeTrialMinCredits,
	"error.restrictions_off":          CodeRestrictionsOff,
	"error.sub_fee_credits":           CodeInsufficientCredits,
	"error.addon_line_restream":       CodeAddonNotPossible,
	"error.addon_line_no_package":     CodeAddonNotPossible,
	"error.addon_line_trial":          CodeAddonNotPossible,
	"error.addon_line_off":            CodeAddonNotPossible,
	"error.addon_line_not_started":    CodeAddonNotPossible,
	"error.addon_line_no_end":         CodeAddonNotPossible,
	"error.addon_line_expired":        CodeAddonNotPossible,
	"error.addon_line_all_channels":   CodeAddonNotPossible,
	"error.addon_no_fit":              CodeAddonNoFit,
	"error.addon_not_allowed":         CodeAddonNotAllowed,
}

// IsV1 tells whether a request goes to the Reseller API v1.
func IsV1(path string) bool { return strings.HasPrefix(path, "/api/v1/") }

// V1Code is the stable v1 code of a panel message key; a key without one
// gets the code of its HTTP status.
func V1Code(key string, status int) string {
	if c, ok := v1Codes[key]; ok {
		return c
	}
	switch {
	case status == 401:
		return CodeUnauthorized
	case status == 403:
		return CodeForbidden
	case status == 404:
		return CodeNotFound
	case status == 409:
		return CodeConflict
	case status == 429:
		return CodeRateLimited
	case status >= 500:
		return CodeInternal
	}
	return CodeBadRequest
}
