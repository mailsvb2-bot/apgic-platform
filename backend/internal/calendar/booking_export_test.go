package calendar

import (
	"strings"
	"testing"
	"time"
)

func TestBookingExportPrivateUTCAndStableRevision(t *testing.T) {
	id := "123e4567-e89b-42d3-a456-426614174001"
	now := time.Date(2026, 12, 25, 11, 0, 0, 0, time.UTC)
	start := time.Date(2026, 12, 26, 10, 37, 0, 0, time.FixedZone("MSK", 3*60*60))
	b := BookingExport{BookingID: id, State: "CONFIRMED", StartsAt: start, EndsAt: start.Add(50 * time.Minute), UpdatedAt: now.Add(-time.Hour)}
	first, err := RenderBookingICS(b, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(first, "BEGIN:VCALENDAR\r\n") || !strings.HasSuffix(first, "END:VCALENDAR\r\n") {
		t.Fatal("missing CRLF boundaries")
	}
	for _, line := range []string{"DTSTART:20261226T073700Z", "DTEND:20261226T082700Z", "DTSTAMP:20261225T100000Z", "SEQUENCE:0", "CLASS:PRIVATE", "SUMMARY:Встреча", "STATUS:CONFIRMED"} {
		if !strings.Contains(first, line+"\r\n") {
			t.Fatalf("missing %s", line)
		}
	}
	for _, forbidden := range []string{id, "ATTENDEE", "ORGANIZER", "DESCRIPTION", "LOCATION", "URL"} {
		if strings.Contains(first, forbidden) {
			t.Fatalf("private or external field %s", forbidden)
		}
	}
	uid := func(body string) string {
		for _, line := range strings.Split(body, "\r\n") {
			if strings.HasPrefix(line, "UID:") {
				return line
			}
		}
		return ""
	}
	b.Revision = 1
	b.StartsAt = b.StartsAt.Add(-7 * time.Minute)
	b.EndsAt = b.EndsAt.Add(-7 * time.Minute)
	b.UpdatedAt = now
	second, err := RenderBookingICS(b, now)
	if err != nil || uid(first) == "" || uid(first) != uid(second) || !strings.Contains(second, "SEQUENCE:1\r\n") || !strings.Contains(second, "DTSTART:20261226T073000Z\r\n") {
		t.Fatalf("unstable revision %v", err)
	}
	for _, state := range []string{"HELD", "PENDING_PAYMENT", "CANCELLED", "EXPIRED", "COMPLETED", "NO_SHOW"} {
		denied := b
		denied.State = state
		if _, err := RenderBookingICS(denied, now); err != ErrBookingNotExportable {
			t.Fatalf("exposed %s", state)
		}
	}
	for _, bad := range []BookingExport{
		{BookingID: id + "\r\nSUMMARY:injection", State: b.State, StartsAt: b.StartsAt, EndsAt: b.EndsAt, UpdatedAt: b.UpdatedAt},
		{BookingID: id, State: b.State, StartsAt: b.StartsAt, EndsAt: b.StartsAt, UpdatedAt: b.UpdatedAt},
		{BookingID: id, State: b.State, StartsAt: now.Add(-time.Hour), EndsAt: now, UpdatedAt: b.UpdatedAt},
		{BookingID: id, State: b.State, StartsAt: b.StartsAt, EndsAt: b.EndsAt, UpdatedAt: b.UpdatedAt, Revision: -1},
	} {
		if _, err := RenderBookingICS(bad, now); err != ErrBookingNotExportable {
			t.Fatal("invalid booking exported")
		}
	}
}

func TestLiveEventExportPrivateCanonicalSnapshot(t *testing.T) {
	now := time.Now().UTC().Truncate(time.Second)
	id := "123e4567-e89b-42d3-a456-426614174001"
	event := LiveEventExport{RegistrationID: id, EventState: "PUBLISHED", RegistrationState: "REGISTERED", Confirmed: true, StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour), UpdatedAt: now}
	body, err := RenderLiveEventICS(event, now)
	if err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(body, "PRODID:-//APGIC//Live Event Export//RU\r\n") || !strings.Contains(body, "SUMMARY:Встреча\r\nCLASS:PRIVATE\r\n") || strings.Contains(body, id) {
		t.Fatalf("unexpected snapshot %q", body)
	}
	same, err := RenderLiveEventICS(event, now.Add(time.Minute))
	if err != nil || same != body {
		t.Fatal("snapshot not stable")
	}
	for _, bad := range []LiveEventExport{{RegistrationID: id, EventState: "CANCELLED", RegistrationState: "REGISTERED", Confirmed: true, StartsAt: event.StartsAt, EndsAt: event.EndsAt, UpdatedAt: now}, {RegistrationID: id, EventState: "PUBLISHED", RegistrationState: "CANCELLED", Confirmed: true, StartsAt: event.StartsAt, EndsAt: event.EndsAt, UpdatedAt: now}, {RegistrationID: id, EventState: "PUBLISHED", RegistrationState: "REGISTERED", Confirmed: false, StartsAt: event.StartsAt, EndsAt: event.EndsAt, UpdatedAt: now}} {
		if _, err := RenderLiveEventICS(bad, now); err != ErrLiveEventNotExportable {
			t.Fatalf("export unexpectedly allowed %+v", bad)
		}
	}
	if _, err := RenderLiveEventICS(event, event.EndsAt); err != ErrLiveEventNotExportable {
		t.Fatal("ended event exported")
	}
}
