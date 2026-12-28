package specialist

import (
	"context"
	"errors"
	"time"
)

// WorkspaceEntry contains only owner-scoped booking and consultation state.
// No private client identity or evidence appears in this projection.
type WorkspaceEntry struct {
	SlotID            string     `json:"slot_id"`
	OfferID           string     `json:"offer_id,omitempty"`
	Editable          bool       `json:"editable"`
	Bookable          bool       `json:"bookable"`
	Priority          bool       `json:"priority"`
	Availability      string     `json:"availability"`
	BookingID         string     `json:"booking_id,omitempty"`
	OrderID           string     `json:"order_id,omitempty"`
	BookingState      string     `json:"booking_state,omitempty"`
	ConsultationState string     `json:"consultation_state,omitempty"`
	SlotCreatedAt     *time.Time `json:"slot_created_at,omitempty"`
	StartsAt          time.Time  `json:"starts_at"`
	EndsAt            time.Time  `json:"ends_at"`
	TopicID           string     `json:"topic_id,omitempty"`
}

type WorkspaceStore interface {
	SpecialistWorkspace(context.Context, string, time.Time, time.Time) ([]WorkspaceEntry, error)
}

// ScheduleStore changes only unused canonical slots. Existing hold and booking
// history is never removed or rewritten.
type ScheduleStore interface {
	ChangeUnusedSlot(context.Context, string, string, *time.Time, *time.Time) error
}

// The current slot is not identified by its deterministic start-based UUID
// alone. Normal remove/recreate can reuse that UUID with a different record.
type ScheduleSlotIncarnation struct {
	OfferID   string    `json:"offer_id"`
	StartsAt  time.Time `json:"starts_at"`
	EndsAt    time.Time `json:"ends_at"`
	CreatedAt time.Time `json:"created_at"`
}

var ErrScheduleChanged = errors.New("specialist availability changed since it was read")

type ConditionalScheduleStore interface {
	ChangeUnusedSlotExpected(context.Context, string, string, ScheduleSlotIncarnation, *SchedulePolicy, *time.Time, *time.Time) error
	SaveSchedulePolicyExpected(context.Context, string, *SchedulePolicy, SchedulePolicy) error
	AddBookableSlotExpected(string, string, *SchedulePolicy, time.Time, time.Time) (BookableSlot, error)
}

// SchedulePolicy is the specialist's local-time weekly availability boundary.
// WorkingDays is an ISO weekday bitmask: Monday=1, Sunday=64.
type SchedulePolicy struct {
	Timezone      string `json:"timezone"`
	WorkingDays   int    `json:"working_days"`
	StartMinute   int    `json:"start_minute"`
	EndMinute     int    `json:"end_minute"`
	BreakStart    int    `json:"break_start"`
	BreakEnd      int    `json:"break_end"`
	MaxMeetings   int    `json:"max_meetings"`
	DutyStart     int    `json:"duty_start"`
	DutyEnd       int    `json:"duty_end"`
	PriorityStart int    `json:"priority_start"`
	PriorityEnd   int    `json:"priority_end"`
}

func (p SchedulePolicy) Valid() bool {
	_, err := time.LoadLocation(p.Timezone)
	return err == nil && p.Timezone != "" && p.Timezone != "Local" &&
		p.WorkingDays >= 1 && p.WorkingDays <= 127 &&
		p.StartMinute >= 0 && p.StartMinute < p.EndMinute && p.EndMinute <= 1440 &&
		p.MaxMeetings >= 1 && p.MaxMeetings <= 100 &&
		((p.PriorityStart == 0 && p.PriorityEnd == 0) || (p.StartMinute <= p.PriorityStart && p.PriorityStart < p.PriorityEnd && p.PriorityEnd <= p.EndMinute)) &&
		((p.DutyStart == 0 && p.DutyEnd == 0) || (p.StartMinute <= p.DutyStart && p.DutyStart < p.DutyEnd && p.DutyEnd <= p.EndMinute)) &&
		((p.BreakStart == 0 && p.BreakEnd == 0) || (p.StartMinute <= p.BreakStart && p.BreakStart < p.BreakEnd && p.BreakEnd <= p.EndMinute))
}

type SchedulePolicyStore interface {
	ReadSchedulePolicy(context.Context, string) (*SchedulePolicy, error)
	SaveSchedulePolicy(context.Context, string, SchedulePolicy) error
}
