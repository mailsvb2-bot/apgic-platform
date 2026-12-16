package payments

import (
	"encoding/json"
	"strings"
)

// TBankSignedDealID extracts an optional scalar already covered by the
// validated notification token. Call ONLY after VerifyCapturedNotification.
// An absent value preserves ordinary acquiring; no payout is authorized.
func TBankSignedDealID(raw []byte) (string, error) {
	if !tbankUniqueRootFields(raw) {
		return "", ErrTBankCapture
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil {
		return "", ErrTBankCapture
	}
	value, ok := fields["SpAccumulationId"]
	if !ok {
		return "", nil
	}
	var deal string
	if json.Unmarshal(value, &deal) != nil || len(deal) > 32 ||
		!decimalPayoutDigits(deal) || strings.Trim(deal, "0") == "" {
		return "", ErrTBankCapture
	}
	return deal, nil
}
