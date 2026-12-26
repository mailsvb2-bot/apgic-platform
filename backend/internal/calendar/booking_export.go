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
	return renderPrivateSnapshot("apgic-calendar-v1:", "Booking Export", b.BookingID, b.StartsAt, b.EndsAt, b.UpdatedAt, b.Revision), nil
}

// LiveEventExport uses the canonical registration owner. The shared renderer
// cannot confer registration, payment, or media admission.
type LiveEventExport struct {
	RegistrationID              string
	EventState                  string
	RegistrationState           string
	Confirmed                   bool
	StartsAt, EndsAt, UpdatedAt time.Time
}

var ErrLiveEventNotExportable = errors.New("live event participation is not currently exportable")

func RenderLiveEventICS(e LiveEventExport, now time.Time) (string, error) {
	if !bookingUUID.MatchString(e.RegistrationID) || !e.Confirmed || e.RegistrationState != "REGISTERED" ||
		(e.EventState != "PUBLISHED" && e.EventState != "LIVE") || e.StartsAt.IsZero() || !e.EndsAt.After(e.StartsAt) || !e.EndsAt.After(now) || e.UpdatedAt.IsZero() || e.UpdatedAt.After(now) {
		return "", ErrLiveEventNotExportable
	}
	// A published live event's schedule is immutable; only registration state
	// can change. Stable UID is per canonical registration, not a public event ID.
	return renderPrivateSnapshot("apgic-live-calendar-v1:", "Live Event Export", e.RegistrationID, e.StartsAt, e.EndsAt, e.UpdatedAt, 0), nil
}

func renderPrivateSnapshot(namespace, product, id string, start, end, updated time.Time, revision int64) string {
	digest := sha256.Sum256([]byte(namespace + id))
	utc := func(t time.Time) string { return t.UTC().Format("20060102T150405Z") }
	// Stable private UID across all participants/moves; no private names,
	// consultation topic, payment details, join links, or raw IDs.
	lines := []string{
		"BEGIN:VCALENDAR", "VERSION:2.0", "PRODID:-//APGIC//" + product + "//RU",
		"CALSCALE:GREGORIAN", "BEGIN:VEVENT", fmt.Sprintf("UID:%x@apgic.ru", digest[:16]),
		fmt.Sprintf("SEQUENCE:%d", revision), "DTSTAMP:" + utc(updated), "LAST-MODIFIED:" + utc(updated),
		"DTSTART:" + utc(start), "DTEND:" + utc(end), "SUMMARY:Встреча", "CLASS:PRIVATE",
		"STATUS:CONFIRMED", "END:VEVENT", "END:VCALENDAR", "",
	}
	return strings.Join(lines, "\r\n")
}
