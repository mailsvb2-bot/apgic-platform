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

func TestScheduleDutyWindow(t *testing.T) {
	p := SchedulePolicy{Timezone: "UTC", WorkingDays: 127, StartMinute: 540, EndMinute: 1080, MaxMeetings: 6, DutyStart: 600, DutyEnd: 720}
	if !p.Valid() {
		t.Fatal("valid duty window rejected")
	}
	p.DutyEnd = 1200
	if p.Valid() {
		t.Fatal("duty outside working hours accepted")
	}
}

func TestSchedulePriorityWindow(t *testing.T) {
	p := SchedulePolicy{Timezone: "UTC", WorkingDays: 127, StartMinute: 540, EndMinute: 1080, MaxMeetings: 6, PriorityStart: 600, PriorityEnd: 720}
	if !p.Valid() {
		t.Fatal("valid priority window rejected")
	}
	p.PriorityEnd = 1200
	if p.Valid() {
		t.Fatal("priority outside working hours accepted")
	}
}
