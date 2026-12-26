package specialist

import (
	"errors"
	"time"
)

var (
	ErrFeedbackInvalid     = errors.New("verified specialist feedback rating or booking id invalid")
	ErrFeedbackNotEligible = errors.New("client has no completed live booking for feedback")
	ErrFeedbackDuplicate   = errors.New("verified feedback already submitted for this booking")
	ErrFeedbackNotFound    = errors.New("verified feedback not found")
)

type FeedbackSubmission struct {
	ID     string `json:"id"`
	State  string `json:"state"`
	Notice string `json:"notice"`
}

// FeedbackStore is the canonical evidence-based reputation owner.
// Only signed booking-client identity can submit; only a trusted reviewer
// can approve. Caller-provided specialist identity is never accepted.
type FeedbackStore interface {
	SubmitVerifiedFeedback(clientIdentityID, bookingID string, rating int) (FeedbackSubmission, error)
	ReviewVerifiedFeedback(feedbackID string, approved bool, reviewerRef string) error
}

// FeedbackReceipt is the client's own immutable public-rating submission.
// Moderation state is read from the same existing reputation record, never
// the private progress or match-satisfaction outcomes.
type FeedbackReceipt struct {
	ID          string    `json:"id"`
	Rating      int       `json:"rating"`
	State       string    `json:"state"`
	SubmittedAt time.Time `json:"submitted_at"`
}

type FeedbackView struct {
	IdentityID string           `json:"identity_id"`
	BookingID  string           `json:"booking_id"`
	Eligible   bool             `json:"eligible"`
	Feedback   *FeedbackReceipt `json:"feedback,omitempty"`
}
