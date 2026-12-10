package marketcell

import "testing"

func TestObservedTerminalBookingRates(t *testing.T) {
	empty := Diagnose(Observation{})
	if empty.NoShowShare != nil || empty.CancellationShare != nil {
		t.Fatal("empty cohort must not fabricate zero rates")
	}
	got := Diagnose(Observation{CompletedBookings: 8, NoShowBookings: 2, CancelledBookings: 10})
	if got.NoShowShare == nil || *got.NoShowShare != 20 || got.CancellationShare == nil || *got.CancellationShare != 50 {
		t.Fatalf("unexpected cohort rates: %+v", got)
	}
	if got.ScaleEligible {
		t.Fatal("topic rates cannot authorize scale")
	}
}
