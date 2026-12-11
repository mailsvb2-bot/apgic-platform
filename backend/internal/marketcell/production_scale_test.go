package marketcell

import (
	"testing"
	"time"
)

func TestProductionAdmissionRejectsUnapprovedIncompleteAndStaleEvidence(t *testing.T) {
	ev := passingEvidence()
	now := ev.ObservedAt.Add(time.Minute)
	production := ProductionEvidence{Snapshot: ev}
	p := &ProductionPolicy{Policy: policy(), ApprovalRef: "test-approval", MaxAge: time.Hour}
	for _, tc := range []struct {
		policy *ProductionPolicy
		now    time.Time
		reason string
	}{
		{nil, now, ReasonPolicyRequired},
		{p, now, ReasonEvidenceRequired},
		{p, now.Add(time.Hour), ReasonEvidenceStale},
	} {
		got, err := EvaluateProductionReadiness(tc.policy, production, tc.now)
		if err != nil || got.Eligible || got.ReasonCode != tc.reason {
			t.Fatalf("admission: %+v %v", got, err)
		}
	}
}

func TestProductionAdmissionDelegatesThresholds(t *testing.T) {
	ev := passingEvidence()
	now := ev.ObservedAt.Add(time.Minute)
	p := &ProductionPolicy{Policy: policy(), ApprovalRef: "test-approval", MaxAge: time.Hour}
	production := ProductionEvidence{Snapshot: ev, MetricRefs: map[string]string{}}
	for _, metric := range ProductionMetricNames() {
		production.MetricRefs[metric] = ev.EvidenceRefs[0]
	}
	got, err := EvaluateProductionReadiness(p, production, now)
	if err != nil || !got.Eligible || got.ReasonCode != ReasonScaleReady {
		t.Fatalf("complete evidence: %+v %v", got, err)
	}
	production.Snapshot.Metrics.EligibleVerifiedSupply = 0
	got, err = EvaluateProductionReadiness(p, production, now)
	if err != nil || got.Eligible || got.ReasonCode != ReasonThresholdsNotMet {
		t.Fatalf("threshold breach: %+v %v", got, err)
	}
	production.MetricRefs["duty_supply"] = "unrecorded"
	got, err = EvaluateProductionReadiness(p, production, now)
	if err != nil || got.Eligible || got.ReasonCode != ReasonEvidenceRequired {
		t.Fatalf("unrecorded reference: %+v %v", got, err)
	}
}
