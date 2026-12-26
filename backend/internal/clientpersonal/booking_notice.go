package clientpersonal

import (
	"errors"
	"time"
)

const BookingNoticeLimit = 50

var ErrBookingNoticeDenied = errors.New("booking notice access denied")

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
