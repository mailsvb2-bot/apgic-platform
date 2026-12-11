package marketcell

// ProductionMetricNames returns the canonical inventory of required measurements.
func ProductionMetricNames() []string {
	return []string{
		"eligible_verified_supply", "active_specialists", "bookable_slot_coverage_percent",
		"duty_supply", "time_to_available_slot_median_minutes", "time_to_available_slot_p95_minutes",
		"fill_conversion_percent", "booking_conversion_percent", "cancellation_percent",
		"no_show_percent", "response_time_p95_minutes", "acceptance_time_p95_minutes",
		"unfilled_demand_percent", "complaint_rate_percent", "safety_incident_rate_percent",
		"contribution_margin_percent",
	}
}

// ObservedSourceMetrics exposes the available topic-level measurements without
// pretending they establish an exact-cell production evidence package.
func ObservedSourceMetrics(d Diagnosis) map[string]float64 {
	out := map[string]float64{
		"eligible_verified_supply": float64(d.EligibleSpecialists),
		"duty_supply":              float64(d.DutySpecialists),
	}
	add := func(name string, value *float64) {
		if value != nil && finite(*value) {
			out[name] = *value
		}
	}
	if d.RecentlyCompletedSpecialists != nil {
		out["active_specialists"] = float64(*d.RecentlyCompletedSpecialists)
	}
	add("bookable_slot_coverage_percent", d.BookableShare)
	add("time_to_available_slot_median_minutes", d.NextSlotMedianMinutes)
	add("time_to_available_slot_p95_minutes", d.NextSlotP95Minutes)
	add("fill_conversion_percent", d.ObservedFillPercent)
	add("booking_conversion_percent", d.BookingShare)
	add("cancellation_percent", d.CancellationShare)
	add("no_show_percent", d.NoShowShare)
	add("response_time_p95_minutes", d.ResponseP95)
	add("acceptance_time_p95_minutes", d.AcceptanceP95)
	add("unfilled_demand_percent", d.ObservedUnfilledPercent)
	add("complaint_rate_percent", d.ObservedComplaintPercent)
	add("safety_incident_rate_percent", d.ObservedSafetyPercent)
	add("contribution_margin_percent", d.AttestedContributionPercent)
	return out
}

// MissingSourceMeasurements never treats an absent value as a measured zero.
func MissingSourceMeasurements(values map[string]float64) []string {
	missing := make([]string, 0)
	for _, name := range ProductionMetricNames() {
		if value, ok := values[name]; !ok || !finite(value) {
			missing = append(missing, name)
		}
	}
	return missing
}

// ExactCellSourceMeasurements excludes proxies for which the runtime cannot
// yet establish complete production provenance. Never promote a diagnostic
// percentage merely because all sixteen numeric fields are present.
func ExactCellSourceMeasurements(d Diagnosis) map[string]float64 {
	values := ObservedSourceMetrics(d)
	for _, name := range []string{"fill_conversion_percent", "unfilled_demand_percent",
		"complaint_rate_percent", "safety_incident_rate_percent",
		"contribution_margin_percent"} {
		delete(values, name)
	}
	if d.ServiceCoverageComplete && d.ObservedComplaintPercent != nil && d.ObservedSafetyPercent != nil {
		if finite(*d.ObservedComplaintPercent) && finite(*d.ObservedSafetyPercent) {
			values["complaint_rate_percent"] = *d.ObservedComplaintPercent
			values["safety_incident_rate_percent"] = *d.ObservedSafetyPercent
		}
	}
	// Mature demand requires terminal source outcomes for the entire cohort.
	// An accepted dispatch alone is not a fulfilled consultation.
	if d.MatureIntentFulfilledPercent != nil && d.MatureIntentUnfulfilledPercent != nil &&
		finite(*d.MatureIntentFulfilledPercent) && finite(*d.MatureIntentUnfulfilledPercent) &&
		*d.MatureIntentFulfilledPercent >= 0 && *d.MatureIntentFulfilledPercent <= 100 &&
		*d.MatureIntentUnfulfilledPercent >= 0 && *d.MatureIntentUnfulfilledPercent <= 100 &&
		*d.MatureIntentFulfilledPercent+*d.MatureIntentUnfulfilledPercent >= 99.999999 &&
		*d.MatureIntentFulfilledPercent+*d.MatureIntentUnfulfilledPercent <= 100.000001 {
		values["fill_conversion_percent"] = *d.MatureIntentFulfilledPercent
		values["unfilled_demand_percent"] = *d.MatureIntentUnfulfilledPercent
	}
	// Slot latency is only representative when every eligible specialist
	// has a bookable slot in the observed horizon.
	if d.EligibleSpecialists <= 0 || d.BookableSpecialists != d.EligibleSpecialists {
		delete(values, "time_to_available_slot_median_minutes")
		delete(values, "time_to_available_slot_p95_minutes")
	}
	// Finance's independent document closure must cover every captured order.
	if d.AttestedContributionCohortOrders != nil && d.AttestedContributionReviewedOrders != nil &&
		*d.AttestedContributionCohortOrders > 0 &&
		*d.AttestedContributionCohortOrders == *d.AttestedContributionReviewedOrders &&
		d.AttestedContributionPercent != nil && finite(*d.AttestedContributionPercent) {
		values["contribution_margin_percent"] = *d.AttestedContributionPercent
	}
	return values
}
