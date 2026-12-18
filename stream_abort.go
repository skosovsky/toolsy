package toolsy

import "errors"

// IsStreamAbort reports whether middleware should treat err as a consumer
// abort. As in registry batch delivery, access denials, uncertain outcomes,
// result contract failures and control signals take priority over a nested
// ErrStreamAborted diagnostic. Use [errors.Is] to inspect the raw cause.
func IsStreamAbort(err error) bool {
	return errors.Is(err, ErrStreamAborted) && !IsControlError(err) &&
		accessDenial(err) == nil && !requiresOutcomeReconciliation(err)
}
