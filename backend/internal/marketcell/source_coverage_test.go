package marketcell

import "testing"

func TestObservedSourceMetricsPreservesUnknownMeasurements(t *testing.T) {
	d := Diagnose(Observation{})
	if len(d.SourceMeasurements) != 2 {
		t.Fatalf("empty cohort manufactured measurements: %+v", d.SourceMeasurements)
	}
	if _, ok := d.SourceMeasurements["contribution_margin_percent"]; ok {
		t.Fatal("unknown contribution treated as zero")
	}
	zero := 0.0
	d = Diagnose(Observation{ConfirmedIntents: 2, BookedIntents: 1, ObservedFillPercent: &zero})
	if d.SourceMeasurements["booking_conversion_percent"] != 50 {
		t.Fatalf("wrong booking measurement: %+v", d.SourceMeasurements)
	}
	if v, ok := d.SourceMeasurements["fill_conversion_percent"]; !ok || v != 0 {
		t.Fatal("observed zero fill lost")
	}
	if d.ScaleEligible {
		t.Fatal("topic observation authorized scale")
	}
}
