package marketcell

import "time"

// Observation contains measured counts, not a fully evidenced scale policy.
// A zero count is meaningful; an unmeasured scale metric is not a zero.
type Observation struct {
	Topic               string `json:"topic"`
	ConfirmedIntents    int64  `json:"confirmed_intents"`
	DistinctClients     int64  `json:"-"`
	BookedIntents       int64  `json:"booked_intents"`
	EligibleSpecialists int64  `json:"eligible_specialists"`
	BookableSpecialists int64  `json:"bookable_specialists"`
	FreeSlots           int64  `json:"free_slots"`
	DutySpecialists     int64  `json:"duty_specialists"`
}

type Diagnosis struct {
	Observation
	GapCode         string   `json:"gap_code"`
	Recommendation  string   `json:"recommendation"`
	ScaleEligible   bool     `json:"scale_eligible"`
	ScaleReason     string   `json:"scale_reason"`
	MissingEvidence []string `json:"missing_evidence"`
}

type LiquiditySnapshot struct {
	ObservedAt  time.Time   `json:"observed_at"`
	WindowDays  int         `json:"window_days"`
	HorizonDays int         `json:"horizon_days"`
	Scope       string      `json:"scope"`
	Items       []Diagnosis `json:"items"`
}

// Diagnose identifies observed shortages, not predicted market demand.
// The scale evaluator is deliberately not called with fabricated metrics.
func Diagnose(o Observation) Diagnosis {
	d := Diagnosis{
		Observation:     o,
		GapCode:         "NO_OBSERVED_SHORTAGE",
		Recommendation:  "MONITOR",
		ScaleReason:     ReasonEvidenceRequired,
		MissingEvidence: []string{
			"approved_production_policy", "active_specialist_activity",
			"bookable_slot_coverage", "slot_latency_distribution",
			"fill_conversion", "booking_conversion",
			"cancellation_rate", "no_show_rate", "response_latency",
			"acceptance_latency", "unfilled_demand_rate", "complaint_rate",
			"safety_incident_rate", "contribution_margin",
		},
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
	return d
}
