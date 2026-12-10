package growth

import (
	"errors"
	"testing"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
)

func TestPaidScaleRequiresExactEligibleEvidence(t *testing.T) {
	valid := marketcell.ScaleDecision{
		Eligible: true, ReasonCode: marketcell.ReasonScaleReady,
		MarketCellID: "cell-a", PolicyVersion: "approved-v1", EvidenceID: "evidence-a",
	}
	if err := RequirePaidScale("cell-a", valid); err != nil {
		t.Fatal(err)
	}
	for _, change := range []func(*marketcell.ScaleDecision){
		func(d *marketcell.ScaleDecision) { d.Eligible = false },
		func(d *marketcell.ScaleDecision) { d.MarketCellID = "cell-b" },
		func(d *marketcell.ScaleDecision) { d.EvidenceID = "" },
		func(d *marketcell.ScaleDecision) { d.PolicyVersion = "" },
		func(d *marketcell.ScaleDecision) { d.ReasonCode = marketcell.ReasonSourceEvidenceRequired },
		func(d *marketcell.ScaleDecision) {
			d.Breaches = []marketcell.Breach{{Metric: "safety_incident_rate_percent"}}
		},
	} {
		candidate := valid
		change(&candidate)
		if err := RequirePaidScale("cell-a", candidate); !errors.Is(err, ErrPaidScaleDenied) {
			t.Fatalf("unsafe admission: %+v, %v", candidate, err)
		}
	}
}
