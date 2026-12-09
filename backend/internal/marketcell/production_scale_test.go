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
