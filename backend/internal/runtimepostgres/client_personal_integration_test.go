package runtimepostgres

import (
	"context"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// This is an actual PostgreSQL owner/readback test, never a mocked Web route.
// It proves that the personal workspace does not invent a completed booking,
// survives a fresh API store connection and cannot read another identity's data.
func TestClientPersonalOwnerIsolationAndRestartReadback(t *testing.T) {
	databaseURL := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("client personal PostgreSQL integration URL is not configured")
	}
	ctx := context.Background()
	first, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	owner, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{owner, foreign} {
		if _, err := first.db.ExecContext(ctx, "INSERT INTO identities(id) VALUES($1::uuid)", id); err != nil {
			t.Fatal(err)
		}
	}
	prefs := clientpersonal.Preferences{DisplayName: "Проверенный клиент", Locale: "ru", TimeZone: "Europe/Moscow"}
	if _, err := first.UpdateClientPersonalPreferences(ctx, owner, prefs); err != nil {
		t.Fatal(err)
	}
	// The first confirmed HelpIntent is the actual entrance to a waitlist.
	// PostgreSQL text[] must round-trip through the database/sql driver;
	// an empty personal account alone cannot prove this user path.
	requestID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	draftID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{requestID, draftID} {
		if _, err = first.db.ExecContext(ctx, `INSERT INTO help_intents(id,identity_id,free_text,state) VALUES($1::uuid,$2::uuid,'private synthetic text','DRAFT')`, id, owner); err != nil {
			t.Fatal(err)
		}
	}
	if _, err = first.db.ExecContext(ctx, `UPDATE help_intents SET state='CONFIRMED',topics=ARRAY['anxiety','sleep'],confirmed_at=clock_timestamp(),updated_at=clock_timestamp() WHERE id=$1::uuid`, requestID); err != nil {
		t.Fatal(err)
	}
	assertRequests := func(view clientpersonal.View) {
		t.Helper()
		if len(view.Requests) != 2 {
			t.Fatalf("expected confirmed and draft requests: %#v", view.Requests)
		}
		got := map[string]clientpersonal.Request{}
		for _, request := range view.Requests {
			got[request.ID] = request
		}
		confirmed, draft := got[requestID], got[draftID]
		if confirmed.State != "CONFIRMED" || len(confirmed.Topics) != 2 || confirmed.Topics[0] != "anxiety" || confirmed.Topics[1] != "sleep" || draft.State != "DRAFT" || len(draft.Topics) != 0 || draft.Topics == nil {
			t.Fatalf("canonical personal topics failed: %#v", view.Requests)
		}
	}
	now := time.Now().UTC()
	a, err := first.ReadClientPersonal(ctx, owner, 10, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if a.IdentityID != owner || a.Preferences.DisplayName != prefs.DisplayName ||
		len(a.Upcoming) != 0 || len(a.History) != 0 {
		t.Fatalf("personal read invented a booking or lost preferences: %#v", a)
	}
	assertRequests(a)
	// Two devices with the same exact stored preference must not overwrite
	// each other. A legacy write also advances the same canonical timestamp.
	w1, w2 := prefs, prefs
	w1.TimeZone, w2.TimeZone = "UTC", "Europe/Berlin"
	results := make(chan error, 2)
	go func() {
		_, e := first.UpdateClientPersonalPreferencesExpected(ctx, owner, a.Preferences, w1)
		results <- e
	}()
	go func() {
		_, e := first.UpdateClientPersonalPreferencesExpected(ctx, owner, a.Preferences, w2)
		results <- e
	}()
	x, y := <-results, <-results
	if !((x == nil && errors.Is(y, clientpersonal.ErrPersonalChanged)) || (y == nil && errors.Is(x, clientpersonal.ErrPersonalChanged))) {
		t.Fatalf("concurrent preference CAS: %v / %v", x, y)
	}
	current, e := first.ReadClientPersonal(ctx, owner, 10, nil, now)
	if e != nil || current.Preferences.UpdatedAt == nil || current.Preferences.UpdatedAt.Equal(*a.Preferences.UpdatedAt) {
		t.Fatalf("preference incarnation: %#v %v", current.Preferences, e)
	}
	if _, e = first.UpdateClientPersonalPreferences(ctx, owner, prefs); e != nil {
		t.Fatal(e)
	}
	if _, e = first.UpdateClientPersonalPreferencesExpected(ctx, owner, a.Preferences, w1); !errors.Is(e, clientpersonal.ErrPersonalChanged) {
		t.Fatalf("ABA stale preference update: %v", e)
	}
	// Default (missing row) is an exact expectation, not a wildcard.
	if _, e = first.UpdateClientPersonalPreferencesExpected(ctx, foreign, a.Preferences, w1); !errors.Is(e, clientpersonal.ErrPersonalChanged) {
		t.Fatalf("foreign preference expectation accepted: %v", e)
	}
	b, err := first.ReadClientPersonal(ctx, foreign, 10, nil, now)
	if err != nil {
		t.Fatal(err)
	}
	if b.IdentityID != foreign || b.Preferences.DisplayName != "" ||
		len(b.Upcoming) != 0 || len(b.History) != 0 || len(b.Requests) != 0 {
		t.Fatalf("foreign identity accessed another owner's facts: %#v", b)
	}
	unknown, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := first.ReadClientPersonal(ctx, unknown, 10, nil, now); !errors.Is(err, clientpersonal.ErrIdentityNotFound) {
		t.Fatalf("unknown signed identity read personal data: %v", err)
	}
	missingBooking, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	checkin := clientpersonal.CheckInInput{BookingID: missingBooking, ProgressCode: "UNSURE"}
	if _, err := first.CreateClientCheckIn(ctx, owner, checkin); !errors.Is(err, clientpersonal.ErrCheckInNotEligible) {
		t.Fatalf("client minted a provider-completed report without booking: %v", err)
	}
	if _, err := first.CreateClientCheckIn(ctx, owner, clientpersonal.CheckInInput{BookingID: missingBooking, ProgressCode: "CURED"}); !errors.Is(err, clientpersonal.ErrCheckInInvalid) {
		t.Fatalf("clinical claim accepted as client-reported nonmedical outcome: %v", err)
	}
	if err := first.Close(); err != nil {
		t.Fatal(err)
	}
	restarted, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	after, err := restarted.ReadClientPersonal(ctx, owner, 10, nil, now.Add(time.Minute))
	if err != nil || after.IdentityID != owner || after.Preferences.DisplayName != prefs.DisplayName ||
		len(after.History) != 0 {
		t.Fatalf("verified owner readback failed across API store restart: %#v, %v", after, err)
	}
	assertRequests(after)
	again, err := restarted.ReadClientPersonal(ctx, foreign, 10, nil, now.Add(time.Minute))
	if err != nil || again.Preferences.DisplayName != "" {
		t.Fatalf("restart disclosed owner data across identities: %#v, %v", again, err)
	}
	// The store itself must deny a restricted account, even if a signed
	// request passed session lookup immediately before restriction changed.
	if _, err = restarted.db.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", owner, foreign); err != nil {
		t.Fatal(err)
	}
	if _, err = restarted.ReadClientPersonal(ctx, owner, 10, nil, now); !errors.Is(err, clientpersonal.ErrIdentityNotFound) {
		t.Fatalf("restricted private preferences/requests exposed: %v", err)
	}
	if _, err = restarted.UpdateClientPersonalPreferencesExpected(ctx, owner, after.Preferences, prefs); !errors.Is(err, clientpersonal.ErrIdentityNotFound) {
		t.Fatalf("restricted preference update: %v", err)
	}
	if _, err = restarted.CreateClientCheckIn(ctx, owner, checkin); !errors.Is(err, clientpersonal.ErrIdentityNotFound) {
		t.Fatalf("restricted check-in write: %v", err)
	}
}
