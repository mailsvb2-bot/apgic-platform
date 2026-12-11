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

func TestObservedSourceMetricsIncludesAllMeasuredFields(t *testing.T) {
	value := 0.0
	active := int64(1)
	d := Diagnose(Observation{
		ConfirmedIntents: 2, BookedIntents: 1, EligibleSpecialists: 1, BookableSpecialists: 1,
		CompletedBookings: 1, RecentlyCompletedSpecialists: &active,
		NextSlotMedianMinutes: &value, NextSlotP95Minutes: &value,
		ResponseLatency: &value, AcceptanceLatency: &value, ObservedFillPercent: &value,
		ObservedUnfilledPercent: &value, ObservedComplaintPercent: &value,
		ObservedSafetyPercent: &value, AttestedContributionPercent: &value,
	})
	for _, name := range ProductionMetricNames() {
		if _, ok := d.SourceMeasurements[name]; !ok {
			t.Fatalf("missing measured source %s", name)
		}
	}
	if d.ScaleEligible {
		t.Fatal("diagnostics cannot authorize scale")
	}
}

func TestMissingSourceMeasurementsDoesNotDiscardMeasuredZero(t *testing.T) {
	missing := MissingSourceMeasurements(map[string]float64{"duty_supply": 0})
	if len(missing) != 15 {
		t.Fatalf("unexpected missing measurements: %v", missing)
	}
	for _, name := range missing {
		if name == "duty_supply" {
			t.Fatal("measured zero treated as unknown")
		}
	}
}
