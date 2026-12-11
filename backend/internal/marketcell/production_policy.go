package marketcell

import (
	"bytes"
	"encoding/json"
	"reflect"
	"strings"
	"time"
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

// DecodeSourceMeasurements preserves null as unknown, rejects unknown keys,
// and shares the canonical field validation with complete production metrics.
func DecodeSourceMeasurements(raw []byte) (map[string]float64, error) {
	var fields map[string]*float64
	if json.Unmarshal(raw, &fields) != nil || fields == nil {
		return nil, ErrInvalidScaleInput
	}
	allowed := make(map[string]bool)
	for _, name := range ProductionMetricNames() {
		allowed[name] = true
	}
	values := make(map[string]float64)
	for name, value := range fields {
		if !allowed[name] {
			return nil, ErrInvalidScaleInput
		}
		if value == nil {
			continue
		}
		if !finite(*value) {
			return nil, ErrInvalidScaleInput
		}
		values[name] = *value
	}
	return values, nil
}

// CompleteSourceMetrics converts the source names into the existing typed
// metrics contract. Missing fields are never populated with default zeros.
func CompleteSourceMetrics(values map[string]float64) (Metrics, error) {
	if len(values) != len(ProductionMetricNames()) || len(MissingSourceMeasurements(values)) != 0 {
		return Metrics{}, ErrInvalidScaleInput
	}
	fields := make(map[string]float64, len(values))
	for _, name := range ProductionMetricNames() {
		value := values[name]
		parts := strings.Split(name, "_")
		for i, part := range parts {
			switch part {
			case "p95":
				parts[i] = "P95"
			case "no":
				parts[i] = "No"
			default:
				parts[i] = strings.ToUpper(part[:1]) + part[1:]
			}
		}
		fields[strings.Join(parts, "")] = value
	}
	raw, err := json.Marshal(fields)
	if err != nil {
		return Metrics{}, ErrInvalidScaleInput
	}
	return DecodeProductionMetrics(raw)
}

// EvaluateVerifiedSourceReadiness delegates complete source evidence to the
// existing production boundary. Partial records are diagnostic only.
func EvaluateVerifiedSourceReadiness(policy *ProductionPolicy, evidence ProductionEvidence, values map[string]float64, verified bool, now time.Time) (ScaleDecision, error) {
	observed := evidence.Snapshot.ObservedAt
	decision := ScaleDecision{
		MarketCellID: evidence.Snapshot.MarketCellID, EvidenceID: evidence.Snapshot.ID,
		ReasonCode: ReasonSourceEvidenceRequired, SourceObservedAt: &observed,
		SourceMeasurements: values, MissingSourceMetrics: MissingSourceMeasurements(values),
	}
	if policy != nil {
		decision.PolicyVersion = policy.Version
	}
	if !verified || len(decision.MissingSourceMetrics) != 0 {
		return decision, nil
	}
	metrics, err := CompleteSourceMetrics(values)
	if err != nil {
		decision.ReasonCode = ReasonInvalidScaleInput
		return decision, err
	}
	evidence.Snapshot.Metrics = metrics
	result, err := EvaluateProductionReadiness(policy, evidence, now)
	result.SourceObservedAt = decision.SourceObservedAt
	result.SourceMeasurements = values
	result.MissingSourceMetrics = decision.MissingSourceMetrics
	return result, err
}
