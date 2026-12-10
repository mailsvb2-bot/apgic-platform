package marketcell

import (
	"errors"
	"math"
	"strings"
	"time"
)

const (
	ReasonScaleReady        = "MARKET_CELL_SCALE_READY"
	ReasonEvidenceRequired  = "MARKET_CELL_EVIDENCE_REQUIRED"
	ReasonThresholdsNotMet  = "MARKET_CELL_THRESHOLDS_NOT_MET"
	ReasonInvalidScaleInput = "MARKET_CELL_SCALE_INPUT_INVALID"
)

var ErrInvalidScaleInput = errors.New("invalid market cell scale input")

type Thresholds struct {
	EligibleVerifiedSupplyMin           int
	ActiveSpecialistsMin                int
	BookableSlotCoverageMinPercent      float64
	DutySupplyMin                       int
	TimeToAvailableSlotMedianMaxMinutes float64
	TimeToAvailableSlotP95MaxMinutes    float64
	FillConversionMinPercent            float64
	BookingConversionMinPercent         float64
	CancellationMaxPercent              float64
	NoShowMaxPercent                    float64
	ResponseTimeP95MaxMinutes           float64
	AcceptanceTimeP95MaxMinutes         float64
	UnfilledDemandMaxPercent            float64
	ComplaintRateMaxPercent             float64
	SafetyIncidentRateMaxPercent        float64
	ContributionMarginMinPercent        float64
}

type Metrics struct {
	EligibleVerifiedSupply           int
	ActiveSpecialists                int
	BookableSlotCoveragePercent      float64
	DutySupply                       int
	TimeToAvailableSlotMedianMinutes float64
	TimeToAvailableSlotP95Minutes    float64
	FillConversionPercent            float64
	BookingConversionPercent         float64
	CancellationPercent              float64
	NoShowPercent                    float64
	ResponseTimeP95Minutes           float64
	AcceptanceTimeP95Minutes         float64
	UnfilledDemandPercent            float64
	ComplaintRatePercent             float64
	SafetyIncidentRatePercent        float64
	ContributionMarginPercent        float64
}

type Policy struct {
	Version      string
	MarketCellID string
	Thresholds   Thresholds
}

type EvidenceSnapshot struct {
	ID           string
	MarketCellID string
	ObservedAt   time.Time
	EvidenceRefs []string
	Metrics      Metrics
}

type Breach struct {
	Metric    string
	Observed  float64
	Threshold float64
	Operator  string
}

type ScaleDecision struct {
	Eligible      bool
	ReasonCode    string
	PolicyVersion string
	MarketCellID  string
	EvidenceID    string
	Breaches      []Breach
}

// ProductionEvidence carries explicit provenance for every metric. A missing
// measurement is not equivalent to a measured zero. The caller must resolve
// approvals and references from trusted storage, never from a browser payload.
type ProductionEvidence struct {
	Snapshot   EvidenceSnapshot
	MetricRefs map[string]string
}

type ProductionPolicy struct {
	Policy
	ApprovalRef string
	MaxAge      time.Duration
}

const ReasonPolicyRequired = "MARKET_CELL_PRODUCTION_POLICY_REQUIRED"
const ReasonEvidenceStale = "MARKET_CELL_EVIDENCE_STALE"
const ReasonSourceEvidenceRequired = "MARKET_CELL_SOURCE_EVIDENCE_REQUIRED"

// EvaluateProductionReadiness is the production admission boundary. It delegates
// all numerical threshold decisions to the existing canonical evaluator.
func EvaluateProductionReadiness(policy *ProductionPolicy, evidence ProductionEvidence, now time.Time) (ScaleDecision, error) {
	base := ScaleDecision{
		ReasonCode:   ReasonPolicyRequired,
		MarketCellID: evidence.Snapshot.MarketCellID,
		EvidenceID:   evidence.Snapshot.ID,
	}
	if policy == nil || strings.TrimSpace(policy.ApprovalRef) == "" {
		return base, nil
	}
	base.PolicyVersion = policy.Version
	if policy.Version == "CONFIG_REQUIRED" || validatePolicy(policy.Policy) != nil {
		base.ReasonCode = ReasonInvalidScaleInput
		return base, ErrInvalidScaleInput
	}
	if policy.MaxAge <= 0 || now.IsZero() ||
		evidence.Snapshot.ObservedAt.After(now) || evidence.Snapshot.MarketCellID != policy.MarketCellID {
		base.ReasonCode = ReasonInvalidScaleInput
		return base, ErrInvalidScaleInput
	}
	if evidence.Snapshot.ObservedAt.IsZero() {
		base.ReasonCode = ReasonEvidenceRequired
		return base, nil
	}
	if now.Sub(evidence.Snapshot.ObservedAt) > policy.MaxAge {
		base.ReasonCode = ReasonEvidenceStale
		return base, nil
	}
	refs := make(map[string]bool, len(evidence.Snapshot.EvidenceRefs))
	for _, ref := range evidence.Snapshot.EvidenceRefs {
		if strings.TrimSpace(ref) != "" {
			refs[ref] = true
		}
	}
	for _, metric := range []string{
		"eligible_verified_supply", "active_specialists", "bookable_slot_coverage_percent",
		"duty_supply", "time_to_available_slot_median_minutes", "time_to_available_slot_p95_minutes",
		"fill_conversion_percent", "booking_conversion_percent", "cancellation_percent",
		"no_show_percent", "response_time_p95_minutes", "acceptance_time_p95_minutes",
		"unfilled_demand_percent", "complaint_rate_percent", "safety_incident_rate_percent",
		"contribution_margin_percent",
	} {
		if !refs[evidence.MetricRefs[metric]] {
			base.ReasonCode = ReasonEvidenceRequired
			return base, nil
		}
	}
	return EvaluateScaleReadiness(policy.Policy, evidence.Snapshot)
}

func EvaluateScaleReadiness(policy Policy, evidence EvidenceSnapshot) (ScaleDecision, error) {
	base := ScaleDecision{
		ReasonCode:    ReasonInvalidScaleInput,
		PolicyVersion: policy.Version,
		MarketCellID:  policy.MarketCellID,
		EvidenceID:    evidence.ID,
	}
	if err := validatePolicy(policy); err != nil {
		return base, err
	}
	if strings.TrimSpace(evidence.ID) == "" ||
		evidence.MarketCellID != policy.MarketCellID ||
		evidence.ObservedAt.IsZero() {
		return base, ErrInvalidScaleInput
	}
	if len(evidence.EvidenceRefs) == 0 {
		base.ReasonCode = ReasonEvidenceRequired
		return base, nil
	}
	for _, ref := range evidence.EvidenceRefs {
		if strings.TrimSpace(ref) == "" {
			return base, ErrInvalidScaleInput
		}
	}
	if err := validateMetrics(evidence.Metrics); err != nil {
		return base, err
	}

	t := policy.Thresholds
	m := evidence.Metrics
	breaches := make([]Breach, 0)

	min := func(name string, observed, threshold float64) {
		if observed < threshold {
			breaches = append(breaches, Breach{
				Metric: name, Observed: observed, Threshold: threshold, Operator: ">=",
			})
		}
	}
	max := func(name string, observed, threshold float64) {
		if observed > threshold {
			breaches = append(breaches, Breach{
				Metric: name, Observed: observed, Threshold: threshold, Operator: "<=",
			})
		}
	}

	min("eligible_verified_supply", float64(m.EligibleVerifiedSupply), float64(t.EligibleVerifiedSupplyMin))
	min("active_specialists", float64(m.ActiveSpecialists), float64(t.ActiveSpecialistsMin))
	min("bookable_slot_coverage_percent", m.BookableSlotCoveragePercent, t.BookableSlotCoverageMinPercent)
	min("duty_supply", float64(m.DutySupply), float64(t.DutySupplyMin))
	max("time_to_available_slot_median_minutes", m.TimeToAvailableSlotMedianMinutes, t.TimeToAvailableSlotMedianMaxMinutes)
	max("time_to_available_slot_p95_minutes", m.TimeToAvailableSlotP95Minutes, t.TimeToAvailableSlotP95MaxMinutes)
	min("fill_conversion_percent", m.FillConversionPercent, t.FillConversionMinPercent)
	min("booking_conversion_percent", m.BookingConversionPercent, t.BookingConversionMinPercent)
	max("cancellation_percent", m.CancellationPercent, t.CancellationMaxPercent)
	max("no_show_percent", m.NoShowPercent, t.NoShowMaxPercent)
	max("response_time_p95_minutes", m.ResponseTimeP95Minutes, t.ResponseTimeP95MaxMinutes)
	max("acceptance_time_p95_minutes", m.AcceptanceTimeP95Minutes, t.AcceptanceTimeP95MaxMinutes)
	max("unfilled_demand_percent", m.UnfilledDemandPercent, t.UnfilledDemandMaxPercent)
	max("complaint_rate_percent", m.ComplaintRatePercent, t.ComplaintRateMaxPercent)
	max("safety_incident_rate_percent", m.SafetyIncidentRatePercent, t.SafetyIncidentRateMaxPercent)
	min("contribution_margin_percent", m.ContributionMarginPercent, t.ContributionMarginMinPercent)

	if len(breaches) != 0 {
		base.ReasonCode = ReasonThresholdsNotMet
		base.Breaches = breaches
		return base, nil
	}

	base.Eligible = true
	base.ReasonCode = ReasonScaleReady
	return base, nil
}

func validatePolicy(policy Policy) error {
	if strings.TrimSpace(policy.Version) == "" || strings.TrimSpace(policy.MarketCellID) == "" {
		return ErrInvalidScaleInput
	}
	t := policy.Thresholds
	if t.EligibleVerifiedSupplyMin < 0 ||
		t.ActiveSpecialistsMin < 0 ||
		t.DutySupplyMin < 0 ||
		!finite(t.TimeToAvailableSlotMedianMaxMinutes) || t.TimeToAvailableSlotMedianMaxMinutes < 0 ||
		!finite(t.TimeToAvailableSlotP95MaxMinutes) || t.TimeToAvailableSlotP95MaxMinutes < 0 ||
		!finite(t.ResponseTimeP95MaxMinutes) || t.ResponseTimeP95MaxMinutes < 0 ||
		!finite(t.AcceptanceTimeP95MaxMinutes) || t.AcceptanceTimeP95MaxMinutes < 0 {
		return ErrInvalidScaleInput
	}
	for _, value := range []float64{
		t.BookableSlotCoverageMinPercent,
		t.FillConversionMinPercent,
		t.BookingConversionMinPercent,
		t.CancellationMaxPercent,
		t.NoShowMaxPercent,
		t.UnfilledDemandMaxPercent,
		t.ComplaintRateMaxPercent,
		t.SafetyIncidentRateMaxPercent,
	} {
		if !finite(value) || value < 0 || value > 100 {
			return ErrInvalidScaleInput
		}
	}
	if !finite(t.ContributionMarginMinPercent) || t.ContributionMarginMinPercent < -100 || t.ContributionMarginMinPercent > 100 {
		return ErrInvalidScaleInput
	}
	return nil
}

func validateMetrics(metrics Metrics) error {
	if metrics.EligibleVerifiedSupply < 0 ||
		metrics.ActiveSpecialists < 0 ||
		metrics.DutySupply < 0 ||
		!finite(metrics.TimeToAvailableSlotMedianMinutes) || metrics.TimeToAvailableSlotMedianMinutes < 0 ||
		!finite(metrics.TimeToAvailableSlotP95Minutes) || metrics.TimeToAvailableSlotP95Minutes < 0 ||
		!finite(metrics.ResponseTimeP95Minutes) || metrics.ResponseTimeP95Minutes < 0 ||
		!finite(metrics.AcceptanceTimeP95Minutes) || metrics.AcceptanceTimeP95Minutes < 0 {
		return ErrInvalidScaleInput
	}
	for _, value := range []float64{
		metrics.BookableSlotCoveragePercent,
		metrics.FillConversionPercent,
		metrics.BookingConversionPercent,
		metrics.CancellationPercent,
		metrics.NoShowPercent,
		metrics.UnfilledDemandPercent,
		metrics.ComplaintRatePercent,
		metrics.SafetyIncidentRatePercent,
	} {
		if !finite(value) || value < 0 || value > 100 {
			return ErrInvalidScaleInput
		}
	}
	if !finite(metrics.ContributionMarginPercent) || metrics.ContributionMarginPercent < -100 || metrics.ContributionMarginPercent > 100 {
		return ErrInvalidScaleInput
	}
	return nil
}

func finite(value float64) bool { return !math.IsNaN(value) && !math.IsInf(value, 0) }

type State string

const (
	StateDiscovery     State = "DISCOVERY"
	StateSupplySeeding State = "SUPPLY_SEEDING"
	StateDemandTest    State = "DEMAND_TEST"
	StateScaleReady    State = "SCALE_READY"
)

var ErrScaleTransitionDenied = errors.New("market cell scale transition denied")

type MarketCell struct {
	ID    string
	State State
}

func (m *MarketCell) Transition(to State, decision ScaleDecision) error {
	if strings.TrimSpace(m.ID) == "" {
		return ErrInvalidScaleInput
	}
	if to == m.State {
		return nil
	}
	switch m.State {
	case StateDiscovery:
		if to != StateSupplySeeding {
			return ErrScaleTransitionDenied
		}
	case StateSupplySeeding:
		if to != StateDemandTest {
			return ErrScaleTransitionDenied
		}
	case StateDemandTest:
		if to != StateScaleReady ||
			!decision.Eligible ||
			decision.ReasonCode != ReasonScaleReady ||
			decision.MarketCellID != m.ID ||
			len(decision.Breaches) != 0 ||
			strings.TrimSpace(decision.PolicyVersion) == "" ||
			strings.TrimSpace(decision.EvidenceID) == "" {
			return ErrScaleTransitionDenied
		}
	case StateScaleReady:
		return ErrScaleTransitionDenied
	default:
		return ErrScaleTransitionDenied
	}
	m.State = to
	return nil
}
