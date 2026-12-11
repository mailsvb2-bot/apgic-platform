package marketcell

// UnverifiedProductionMetricNames lists the production measurements whose
// exact-cell provenance has not yet been established by the runtime.
// Topic diagnostics and imported JSON are not exact-cell evidence.
func UnverifiedProductionMetricNames() []string {
	return []string{
		"eligible_verified_supply", "active_specialists", "bookable_slot_coverage_percent",
		"duty_supply", "time_to_available_slot_median_minutes", "time_to_available_slot_p95_minutes",
		"fill_conversion_percent", "booking_conversion_percent", "cancellation_percent",
		"no_show_percent", "response_time_p95_minutes", "acceptance_time_p95_minutes",
		"unfilled_demand_percent", "complaint_rate_percent", "safety_incident_rate_percent",
		"contribution_margin_percent",
	}
}
