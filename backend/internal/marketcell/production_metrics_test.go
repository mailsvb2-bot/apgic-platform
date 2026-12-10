package marketcell

import (
	"encoding/json"
	"testing"
)

func TestDecodeProductionMetricsRequiresEveryMeasurement(t *testing.T) {
	expected := passingEvidence().Metrics
	raw, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeProductionMetrics(raw)
	if err != nil || got != expected {
		t.Fatalf("complete metrics: %+v %v", got, err)
	}
	var fields map[string]any
	if err = json.Unmarshal(raw, &fields); err != nil {
		t.Fatal(err)
	}
	delete(fields, "SafetyIncidentRatePercent")
	incomplete, err := json.Marshal(fields)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = DecodeProductionMetrics(incomplete); err == nil {
		t.Fatal("missing safety observation accepted as zero")
	}
}
