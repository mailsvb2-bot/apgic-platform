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

func TestExactCellSourceMeasurementsRejectsDiagnosticProxies(t *testing.T) {
	zero := 0.0
	d := Diagnose(Observation{ObservedFillPercent: &zero, ObservedSafetyPercent: &zero, AttestedContributionPercent: &zero})
	values := ExactCellSourceMeasurements(d)
	for _, name := range []string{"fill_conversion_percent", "safety_incident_rate_percent", "contribution_margin_percent"} {
		if _, ok := values[name]; ok {
			t.Fatalf("diagnostic proxy promoted: %s", name)
		}
	}
	if _, ok := values["duty_supply"]; !ok {
		t.Fatal("measured zero lost")
	}
}

func TestExactCellAvailabilityAndFinanceRequireCompleteCoverage(t *testing.T) {
	latency := 15.0
	margin := 12.0
	two := int64(2)
	one := int64(1)
	o := Observation{
		EligibleSpecialists: 2, BookableSpecialists: 1,
		NextSlotMedianMinutes: &latency, NextSlotP95Minutes: &latency,
		AttestedContributionCohortOrders: &two, AttestedContributionReviewedOrders: &one,
		AttestedContributionPercent: &margin,
	}
	for _, name := range []string{"time_to_available_slot_median_minutes", "time_to_available_slot_p95_minutes", "contribution_margin_percent"} {
		if _, ok := ExactCellSourceMeasurements(Diagnose(o))[name]; ok {
			t.Fatalf("incomplete coverage promoted %s", name)
		}
	}
	o.BookableSpecialists = 2
	o.AttestedContributionReviewedOrders = &two
	values := ExactCellSourceMeasurements(Diagnose(o))
	for _, name := range []string{"time_to_available_slot_median_minutes", "time_to_available_slot_p95_minutes", "contribution_margin_percent"} {
		if _, ok := values[name]; !ok {
			t.Fatalf("complete source missing %s", name)
		}
	}
}

func TestExactCellDemandRequiresTerminalCohort(t *testing.T) {
	filled, unfilled := 60.0, 40.0
	o := Observation{MatureIntentFulfilledPercent: &filled}
	if _, ok := ExactCellSourceMeasurements(Diagnose(o))["fill_conversion_percent"]; ok {
		t.Fatal("incomplete terminal cohort promoted")
	}
	o.MatureIntentUnfulfilledPercent = &unfilled
	values := ExactCellSourceMeasurements(Diagnose(o))
	if values["fill_conversion_percent"] != 60 || values["unfilled_demand_percent"] != 40 {
		t.Fatalf("terminal cohort lost: %+v", values)
	}
	unfilled = 30
	if _, ok := ExactCellSourceMeasurements(Diagnose(o))["fill_conversion_percent"]; ok {
		t.Fatal("inconsistent cohort promoted")
	}
}

func TestServiceCoverageRequiresExplicitReview(t *testing.T) {
	zero := 0.0
	o := Observation{ObservedComplaintPercent: &zero, ObservedSafetyPercent: &zero}
	if _, ok := ExactCellSourceMeasurements(Diagnose(o))["safety_incident_rate_percent"]; ok {
		t.Fatal("unreviewed zero promoted")
	}
	o.ServiceCoverageComplete = true
	values := ExactCellSourceMeasurements(Diagnose(o))
	for _, name := range []string{"complaint_rate_percent", "safety_incident_rate_percent"} {
		if v, ok := values[name]; !ok || v != 0 {
			t.Fatalf("reviewed zero missing: %s", name)
		}
	}
}
