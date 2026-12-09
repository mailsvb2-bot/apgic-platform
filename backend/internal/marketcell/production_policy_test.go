package marketcell

import (
	"encoding/json"
	"testing"
)

func TestDecodeProductionThresholdsRejectsMissingNullAndUnknown(t *testing.T) {
	expected := policy().Thresholds
	raw, err := json.Marshal(expected)
	if err != nil {
		t.Fatal(err)
	}
	got, err := DecodeProductionThresholds(raw)
	if err != nil || got != expected {
		t.Fatalf("complete policy: %+v %v", got, err)
	}
	for _, change := range []func(map[string]any){
		func(fields map[string]any) { delete(fields, "ComplaintRateMaxPercent") },
		func(fields map[string]any) { fields["ComplaintRateMaxPercent"] = nil },
		func(fields map[string]any) { fields["UnexpectedThreshold"] = 1 },
		func(fields map[string]any) { fields["ComplaintRateMaxPercent"] = -1 },
	} {
		var fields map[string]any
		if err := json.Unmarshal(raw, &fields); err != nil {
			t.Fatal(err)
		}
		change(fields)
		invalid, err := json.Marshal(fields)
		if err != nil {
			t.Fatal(err)
		}
		if _, err = DecodeProductionThresholds(invalid); err == nil {
			t.Fatalf("accepted invalid policy: %s", invalid)
		}
	}
}
