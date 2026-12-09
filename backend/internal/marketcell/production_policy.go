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
	if err := decodeCompleteMeasurement(raw, &result); err != nil {
		return Thresholds{}, err
	}
	if err := validatePolicy(Policy{Version: "validation", MarketCellID: "validation", Thresholds: result}); err != nil {
		return Thresholds{}, err
	}
	return result, nil
}

// DecodeProductionMetrics requires an explicit value for each measurement.
func DecodeProductionMetrics(raw []byte) (Metrics, error) {
	var result Metrics
	if err := decodeCompleteMeasurement(raw, &result); err != nil {
		return Metrics{}, err
	}
	if err := validateMetrics(result); err != nil {
		return Metrics{}, err
	}
	return result, nil
}

func decodeCompleteMeasurement(raw []byte, target any) error {
	var fields map[string]json.RawMessage
	if err := json.Unmarshal(raw, &fields); err != nil {
		return ErrInvalidScaleInput
	}
	typ := reflect.TypeOf(target).Elem()
	if len(fields) != typ.NumField() {
		return ErrInvalidScaleInput
	}
	for i := 0; i < typ.NumField(); i++ {
		value, ok := fields[typ.Field(i).Name]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return ErrInvalidScaleInput
		}
	}
	if err := json.Unmarshal(raw, target); err != nil {
		return ErrInvalidScaleInput
	}
	return nil
}
