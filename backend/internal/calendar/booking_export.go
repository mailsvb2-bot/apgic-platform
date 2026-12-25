package calendar

import (
	"crypto/sha256"
	"errors"
	"fmt"
	"regexp"
	"strings"
	"time"
)

// BookingExport is a read-only projection of the existing booking owner.
// Revision counts applied canonical moves, never unaccepted proposals.
type BookingExport struct {
	BookingID                   string
	State                       string
	StartsAt, EndsAt, UpdatedAt time.Time
	Revision                    int64
}

var (
	ErrBookingNotExportable = errors.New("booking is not currently exportable")
	bookingUUID             = regexp.MustCompile(`^[0-9a-f]{8}-(?:[0-9a-f]{4}-){3}[0-9a-f]{12}$`)
)

func RenderBookingICS(b BookingExport, now time.Time) (string, error) {
	if !bookingUUID.MatchString(b.BookingID) || b.State != "CONFIRMED" ||
		b.StartsAt.IsZero() || !b.EndsAt.After(b.StartsAt) || !b.EndsAt.After(now) ||
		b.UpdatedAt.IsZero() || b.UpdatedAt.After(now) || b.Revision < 0 || b.Revision > 2147483647 {
		return "", ErrBookingNotExportable
	}
	digest := sha256.Sum256([]byte("apgic-calendar-v1:" + b.BookingID))
	utc := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	// Stable private UID across all participants/moves; no private names,
	// consultation topic, payment details, join links, or raw IDs.
	lines := []string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//APGIC//Booking Export//RU",
		"CALSCALE:GREGORIAN", "BEGIN:VEVENT", fmt.Sprintf("UID:%x@apgic.ru", digest[:16]),
		fmt.Sprintf("SEQUENCE:%d", b.Revision), "DTSTAMP:" + utc(b.UpdatedAt), "LAST-MODIFIED:" + utc(b.UpdatedAt),
		"DTSTART:" + utc(b.StartsAt), "DTEND:" + utc(b.EndsAt), "SUMMARY:Встреча", "CLASS:PRIVATE",
		"STATUS:CONFIRMED", "END:VEVENT", "END:VCALENDAR", "",
	}
	return strings.Join(lines, "\r\n"), nil
}
