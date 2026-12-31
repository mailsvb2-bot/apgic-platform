package finance

import "errors"

// ErrNoShowHistoryCursor means the previously displayed history boundary is
// no longer available. Callers must restart the read, not assume completeness.
var ErrNoShowHistoryCursor = errors.New("no-show history cursor unavailable")
