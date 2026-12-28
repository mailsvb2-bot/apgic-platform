package clientpersonal

import (
	"errors"
	"time"
)

const BookingNoticeLimit = 50

var ErrBookingNoticeDenied = errors.New("booking notice access denied")
var ErrBookingNoticeCursor = errors.New("booking notice cursor not owned")

// History includes immutable booking and waitlist subjects. A waitlist notice
// is not evidence that the slot remains available.
type BookingNoticeHistoryPage struct {
	IdentityID string                     `json:"identity_id"`
	Role       string                     `json:"role"`
	Items      []BookingNoticeHistoryItem `json:"items"`
	NextCursor string                     `json:"next_cursor,omitempty"`
}
type BookingNoticeHistoryItem struct {
	ID            string                  `json:"notice_id"`
	SubjectKind   string                  `json:"subject_kind"`
	SubjectID     string                  `json:"subject_id"`
	Purpose       string                  `json:"purpose"`
	RecipientRole string                  `json:"recipient_role"`
	CreatedAt     time.Time               `json:"created_at"`
	Deliveries    []BookingNoticeDelivery `json:"deliveries"`
}

func ValidBookingNoticeHistoryRequest(role, cursor string) bool {
	return (role == "CLIENT" || role == "SPECIALIST") && (cursor == "" || (len(cursor) == 36 && uuidLike(cursor)))
}

type BookingNoticePage struct {
	IdentityID string          `json:"identity_id"`
	Items      []BookingNotice `json:"items"`
	Truncated  bool            `json:"truncated"`
}

type BookingNotice struct {
	ID            string                  `json:"notice_id"`
	BookingID     string                  `json:"booking_id"`
	Purpose       string                  `json:"purpose"`
	RecipientRole string                  `json:"recipient_role"`
	CreatedAt     time.Time               `json:"created_at"`
	Deliveries    []BookingNoticeDelivery `json:"deliveries"`
}

type BookingNoticeDelivery struct {
	Channel string `json:"channel"`
	State   string `json:"state"`
	Count   int    `json:"count"`
}
