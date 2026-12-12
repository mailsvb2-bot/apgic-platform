package specialist

import "testing"

func TestSchedulePolicyValidation(t *testing.T) {
	p := SchedulePolicy{Timezone: "UTC", WorkingDays: 31, StartMinute: 540, EndMinute: 1080, BreakStart: 720, BreakEnd: 780, MaxMeetings: 6}
	if !p.Valid() {
		t.Fatal("valid working schedule rejected")
	}
	p.BreakEnd = 1200
	if p.Valid() {
		t.Fatal("out-of-hours break accepted")
	}
	p.BreakEnd = 780
	p.WorkingDays = 0
	if p.Valid() {
		t.Fatal("empty working week accepted")
	}
}
