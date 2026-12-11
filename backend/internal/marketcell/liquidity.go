package marketcell

import "time"

// Observation contains measured counts, not a fully evidenced scale policy.
// A zero count is meaningful; an unmeasured scale metric is not a zero.
type Observation struct {
	Topic                              string   `json:"topic"`
	ConfirmedIntents                   int64    `json:"confirmed_intents"`
	DistinctClients                    int64    `json:"-"`
	BookedIntents                      int64    `json:"booked_intents"`
	EligibleSpecialists                int64    `json:"eligible_specialists"`
	BookableSpecialists                int64    `json:"bookable_specialists"`
	FreeSlots                          int64    `json:"free_slots"`
	DutySpecialists                    int64    `json:"duty_specialists"`
	CompletedBookings                  int64    `json:"completed_bookings"`
	NoShowBookings                     int64    `json:"no_show_bookings"`
	CancelledBookings                  int64    `json:"cancelled_bookings"`
	RespondedDispatches                int64    `json:"responded_dispatches"`
	AcceptedDispatches                 int64    `json:"accepted_dispatches"`
	ResponseLatency                    *float64 `json:"-"`
	AcceptanceLatency                  *float64 `json:"-"`
	CapturedMinor                      *string  `json:"observed_captured_rub_minor"`
	RefundedMinor                      *string  `json:"observed_refunded_rub_minor"`
	ConfirmedComplaints                *int64   `json:"observed_confirmed_complaints"`
	ConfirmedIncidents                 *int64   `json:"observed_confirmed_safety_incidents"`
	PendingReports                     *int64   `json:"observed_pending_service_reports"`
	MatchedSettlements                 *int64   `json:"observed_matched_settlements"`
	MismatchedSettlements              *int64   `json:"observed_mismatched_settlements"`
	ProviderFeesMinor                  *string  `json:"observed_reconciled_provider_fees_rub_minor"`
	ChargebacksMinor                   *string  `json:"observed_chargebacks_rub_minor"`
	DisputeRefundsMinor                *string  `json:"observed_dispute_refunds_rub_minor"`
	ReversalsMinor                     *string  `json:"observed_dispute_reversals_rub_minor"`
	PendingSettlements                 *int64   `json:"observed_pending_settlements"`
	MatchedPlatformAllocationMinor     *string  `json:"observed_matched_platform_allocation_rub_minor"`
	AttributedVariableCostsMinor       *string  `json:"observed_attributed_variable_costs_rub_minor"`
	OrdersWithAttributedCosts          *int64   `json:"observed_orders_with_attributed_costs"`
	UnresolvedCostEntries              *int64   `json:"observed_unresolved_cost_entries"`
	UnresolvedCostMinor                *string  `json:"observed_unresolved_cost_rub_minor"`
	ContributionCohortOrders           *int64   `json:"observed_contribution_cohort_orders"`
	ContributionMeasuredOrders         *int64   `json:"observed_contribution_measured_orders"`
	ObservedResidualMinor              *string  `json:"observed_contribution_residual_rub_minor"`
	AttestedContributionCohortOrders   *int64   `json:"attested_contribution_cohort_orders"`
	AttestedContributionReviewedOrders *int64   `json:"attested_contribution_reviewed_orders"`
	AttestedContributionMinor          *string  `json:"attested_contribution_rub_minor"`
	AttestedContributionPercent        *float64 `json:"attested_contribution_percent"`
	RecentlyCompletedSpecialists       *int64   `json:"observed_recently_completed_specialists"`
	NextSlotMedianMinutes              *float64 `json:"observed_next_slot_median_minutes"`
	NextSlotP95Minutes                 *float64 `json:"observed_next_slot_p95_minutes"`
	ObservedFillPercent                *float64 `json:"observed_single_topic_dispatch_fill_percent"`
	ObservedUnfilledPercent            *float64 `json:"observed_single_topic_dispatch_unfilled_percent"`
	ServiceCoverageComplete            bool     `json:"service_coverage_complete"`
	ObservedComplaintPercent           *float64 `json:"observed_reviewed_completed_booking_complaint_percent"`
	ObservedSafetyPercent              *float64 `json:"observed_reviewed_completed_booking_safety_percent"`
	MatureIntentFulfilledPercent       *float64 `json:"observed_mature_intent_fulfilled_percent"`
	MatureIntentUnfulfilledPercent     *float64 `json:"observed_mature_intent_unfulfilled_percent"`
}

type Diagnosis struct {
	Observation
	SourceMeasurements map[string]float64 `json:"source_measurements"`
	GapCode            string             `json:"gap_code"`
	Recommendation     string             `json:"recommendation"`
	ScaleEligible      bool               `json:"scale_eligible"`
	ScaleReason        string             `json:"scale_reason"`
	MissingEvidence    []string           `json:"missing_evidence"`
	BookingShare       *float64           `json:"observed_booking_share_percent"`
	BookableShare      *float64           `json:"observed_bookable_specialist_share_percent"`
	UnbookedShare      *float64           `json:"observed_unbooked_intent_share_percent"`
	NoShowShare        *float64           `json:"observed_no_show_share_percent"`
	CancellationShare  *float64           `json:"observed_cancellation_share_percent"`
	ResponseP95        *float64           `json:"observed_response_p95_minutes"`
	AcceptanceP95      *float64           `json:"observed_acceptance_p95_minutes"`
}

type LiquiditySnapshot struct {
	ObservedAt  time.Time   `json:"observed_at"`
	WindowDays  int         `json:"window_days"`
	HorizonDays int         `json:"horizon_days"`
	Scope       string      `json:"scope"`
	Items       []Diagnosis `json:"items"`
}

// Diagnose identifies observed shortages, not predicted market demand.
// Topic diagnostics cannot substitute for complete production evidence.
func Diagnose(o Observation) Diagnosis {
	return DiagnoseAt(o, time.Time{})
}

// DiagnoseAt routes live diagnostics through the production admission owner.
// A topic aggregate is not a complete market-cell evidence package.
func DiagnoseAt(o Observation, observedAt time.Time) Diagnosis {
	d := Diagnosis{
		Observation:    o,
		GapCode:        "NO_OBSERVED_SHORTAGE",
		Recommendation: "MONITOR",
		ScaleReason:    ReasonPolicyRequired,
		MissingEvidence: []string{
			"approved_production_policy", "active_specialist_activity",
			"bookable_slot_coverage", "slot_latency_distribution",
			"fill_conversion", "booking_conversion",
			"cancellation_rate", "no_show_rate", "response_latency",
			"acceptance_latency", "unfilled_demand_rate", "complaint_rate",
			"safety_incident_rate", "contribution_margin",
		},
	}
	d.ResponseP95 = o.ResponseLatency
	d.AcceptanceP95 = o.AcceptanceLatency
	if o.ConfirmedIntents > 0 && o.BookedIntents >= 0 && o.BookedIntents <= o.ConfirmedIntents {
		value := 100 * float64(o.BookedIntents) / float64(o.ConfirmedIntents)
		d.BookingShare = &value
		unbooked := 100 - value
		d.UnbookedShare = &unbooked
	}
	if o.EligibleSpecialists > 0 && o.BookableSpecialists >= 0 && o.BookableSpecialists <= o.EligibleSpecialists {
		value := 100 * float64(o.BookableSpecialists) / float64(o.EligibleSpecialists)
		d.BookableShare = &value
	}
	if total := o.CompletedBookings + o.NoShowBookings; total > 0 {
		value := 100 * float64(o.NoShowBookings) / float64(total)
		d.NoShowShare = &value
	}
	if total := o.CompletedBookings + o.NoShowBookings + o.CancelledBookings; total > 0 {
		value := 100 * float64(o.CancelledBookings) / float64(total)
		d.CancellationShare = &value
	}
	switch {
	case o.ConfirmedIntents == 0:
		d.GapCode = "NO_OBSERVED_DEMAND"
	case o.EligibleSpecialists == 0:
		d.GapCode = "NO_ELIGIBLE_SUPPLY"
		d.Recommendation = "DEVELOP_VERIFIED_COMPETENCE"
	case o.FreeSlots == 0:
		d.GapCode = "NO_BOOKABLE_SLOTS"
		d.Recommendation = "OPEN_AVAILABILITY"
	case o.ConfirmedIntents > o.BookedIntents:
		d.GapCode = "UNMATCHED_INTENTS_OBSERVED"
		d.Recommendation = "INVESTIGATE_CONVERSION"
	}
	decision, err := EvaluateProductionReadiness(nil, ProductionEvidence{
		Snapshot: EvidenceSnapshot{MarketCellID: "ru-online-adult/" + o.Topic, ObservedAt: observedAt},
	}, observedAt)
	if err != nil {
		d.ScaleReason = ReasonInvalidScaleInput
	} else {
		d.ScaleEligible = decision.Eligible
		d.ScaleReason = decision.ReasonCode
	}
	d.SourceMeasurements = ObservedSourceMetrics(d)
	return d
}

// SpecialistSignals intentionally excludes exact counts, financial and safety
// data. Suppressed measurements must not be presented as observed zeroes.
type SpecialistSignals struct {
	Items []SpecialistSignal `json:"items"`
}

type SpecialistSignal struct {
	Topic          string           `json:"topic"`
	GapCode        string           `json:"gap_code"`
	Recommendation string           `json:"recommendation"`
	Courses        []LearningOption `json:"courses"`
}

type LearningOption struct {
	CourseID  string `json:"course_id"`
	VersionID string `json:"version_id"`
	Title     string `json:"title"`
}
