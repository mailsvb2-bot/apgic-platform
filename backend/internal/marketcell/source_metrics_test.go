package marketcell

import "testing"

func TestCompleteSourceMetricsStrictConversion(t *testing.T) {
	values := make(map[string]float64)
	for _, name := range ProductionMetricNames() {
		values[name] = 0
	}
	values["eligible_verified_supply"] = 3
	values["active_specialists"] = 2
	values["duty_supply"] = 1
	values["response_time_p95_minutes"] = 2.5
	values["time_to_available_slot_p95_minutes"] = 4
	got, err := CompleteSourceMetrics(values)
	if err != nil || got.EligibleVerifiedSupply != 3 || got.ActiveSpecialists != 2 || got.ResponseTimeP95Minutes != 2.5 {
		t.Fatalf("conversion: %+v %v", got, err)
	}
	values["duty_supply"] = 0.5
	if _, err := CompleteSourceMetrics(values); err == nil {
		t.Fatal("fractional specialist count accepted")
	}
	values["duty_supply"] = 0
	delete(values, "complaint_rate_percent")
	if _, err := CompleteSourceMetrics(values); err == nil {
		t.Fatal("missing complaint rate accepted")
	}
}

func TestDecodeSourceMeasurementsNullIsUnknown(t *testing.T) {
	values, err := DecodeSourceMeasurements([]byte(`{"duty_supply":0,"complaint_rate_percent":null}`))
	if err != nil || len(values) != 1 || values["duty_supply"] != 0 {
		t.Fatalf("null and zero conflated: %v %v", values, err)
	}
	if _, err := DecodeSourceMeasurements([]byte(`{"invented":0}`)); err == nil {
		t.Fatal("unknown metric accepted")
	}
}
