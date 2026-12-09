package marketcell

import (
	"bytes"
	"encoding/json"
	"reflect"
)

// DecodeProductionThresholds rejects incomplete, null and unknown fields.
// A threshold explicitly set to zero is distinct from an absent threshold.
func DecodeProductionThresholds(raw []byte) (Thresholds, error) {
	var result Thresholds
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return result, ErrInvalidScaleInput
	}
	typ := reflect.TypeOf(result)
	if len(fields) != typ.NumField() {
		return result, ErrInvalidScaleInput
	}
	for i := 0; i < typ.NumField(); i++ {
		value, ok := fields[typ.Field(i).Name]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return result, ErrInvalidScaleInput
		}
	}
	if err := json.Unmarshal(raw, &result); err != nil {
		return Thresholds{}, ErrInvalidScaleInput
	}
	if err := validatePolicy(Policy{Version: "validation", MarketCellID: "validation", Thresholds: result}); err != nil {
		return Thresholds{}, err
	}
	return result, nil
}
