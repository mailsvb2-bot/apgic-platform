package marketcell

import "testing"

func TestLiquidityDiagnosisNeverPromotesPartialEvidence(t *testing.T) {
	cases := []struct {
		observation Observation
		want        string
	}{
		{Observation{}, "NO_OBSERVED_DEMAND"},
		{Observation{ConfirmedIntents: 20}, "NO_ELIGIBLE_SUPPLY"},
		{Observation{ConfirmedIntents: 20, EligibleSpecialists: 3}, "NO_BOOKABLE_SLOTS"},
		{Observation{ConfirmedIntents: 20, BookedIntents: 10, EligibleSpecialists: 3, FreeSlots: 4}, "UNMATCHED_INTENTS_OBSERVED"},
		{Observation{ConfirmedIntents: 20, BookedIntents: 20, EligibleSpecialists: 3, FreeSlots: 4}, "NO_OBSERVED_SHORTAGE"},
	}
	for _, tc := range cases {
		got := Diagnose(tc.observation)
		if got.GapCode != tc.want || got.ScaleEligible || got.ScaleReason != ReasonEvidenceRequired || len(got.MissingEvidence) == 0 {
			t.Fatalf("diagnosis: %+v", got)
		}
	}
}
