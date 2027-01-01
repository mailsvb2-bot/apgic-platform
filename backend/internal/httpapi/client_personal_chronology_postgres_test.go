package httpapi

import (
	"context"
	"database/sql"
	"encoding/json"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

// Ordinary synthetic appointments only. No order, payment or provider command.
func TestClientPersonalAppointmentChronologyPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_PERSONAL_CHRONOLOGY_TEST_DATABASE_URL")
	parsed, err := url.Parse(dsn)
	if dsn == "" || err != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") {
		t.Skip("requires isolated local test database")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := runtimepostgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		t.Helper()
		var x string
		if e := db.QueryRow("SELECT gen_random_uuid()::text").Scan(&x); e != nil {
			t.Fatal(e)
		}
		return x
	}
	execSQL := func(q string, args ...any) {
		t.Helper()
		if _, e := db.Exec(q, args...); e != nil {
			t.Fatal(e)
		}
	}
	owner, seller := id(), id()
	execSQL("INSERT INTO identities(id) VALUES($1::uuid),($2::uuid)", owner, seller)
	if _, err = store.UpsertProfile(seller, "Хронология одного специалиста", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.UpdateClientPersonalPreferences(ctx, owner, clientpersonal.Preferences{DisplayName: "Chronology fixture", Locale: "ru", TimeZone: "Europe/Amsterdam"}); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	fall := time.Date(now.Year()+1, time.October, 31, 0, 30, 0, 0, time.UTC)
	for fall.Weekday() != time.Sunday {
		fall = fall.AddDate(0, 0, -1)
	}
	fixture := map[string]any{"ownerID": owner}
	intervals := []map[string]string{}
	for i, at := range []time.Time{fall, fall.Add(time.Hour), fall.Add(48 * time.Hour)} {
		slot, hold, booking := id(), id(), id()
		ends := at.Add(20 * time.Minute)
		execSQL("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive) VALUES($1,$2,'tenant/ci-chronology',$3,$4,true)", slot, seller, at, ends)
		var ok bool
		var reason string
		if e := db.QueryRow("SELECT acquired,reason_code FROM apgic_acquire_slot_hold($1::uuid,$2::uuid,$3::uuid,$4,$5)", hold, slot, owner, now.Add(10*time.Minute), now).Scan(&ok, &reason); e != nil || !ok {
			t.Fatalf("hold %v %s", e, reason)
		}
		if e := db.QueryRow("SELECT created,reason_code FROM apgic_create_booking_from_hold($1::uuid,$2::uuid,$3)", booking, hold, now).Scan(&ok, &reason); e != nil || !ok {
			t.Fatalf("booking %v %s", e, reason)
		}
		// This is test-fixture data on a fresh isolated database. Existing booking
		// transition triggers still run; no trigger bypass and no order.
		if i < 2 {
			execSQL("UPDATE bookings SET state='CANCELLED',updated_at=clock_timestamp() WHERE id=$1::uuid", booking)
		}
		intervals = append(intervals, map[string]string{"id": booking, "start": at.Format(time.RFC3339), "end": ends.Format(time.RFC3339)})
	}
	fixture["intervals"] = intervals
	key := []byte(strings.Repeat("x", 48))
	manager, e := newClientSessionManager(key, nil)
	if e != nil {
		t.Fatal(e)
	}
	cookie, e := manager.issue(owner)
	if e != nil {
		t.Fatal(e)
	}
	fixture["ownerCookie"] = cookie.Name + "=" + cookie.Value
	api := New(Options{ClientPersonal: store, ClientSessionKey: key})
	req := httptest.NewRequest("GET", "/v1/client/personal", nil)
	req.AddCookie(cookie)
	w := httptest.NewRecorder()
	api.ServeHTTP(w, req)
	var view clientpersonal.View
	if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &view) != nil || view.Preferences.TimeZone != "Europe/Amsterdam" || len(view.History) != 2 || len(view.Upcoming) != 1 {
		t.Fatalf("chronology projection %d %s", w.Code, w.Body.String())
	}
	if os.Getenv("APGIC_RUN_PERSONAL_CHRONOLOGY_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		encoded, _ := json.Marshal(fixture)
		harness, e := filepath.Abs("../../../apps/web/e2e/client-personal-chronology-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		chain, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(chain, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_PERSONAL_CHRONOLOGY_ORIGIN="+server.URL, "APGIC_PERSONAL_CHRONOLOGY_FIXTURE="+string(encoded))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual chronology journey %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	var orders int
	if e := db.QueryRow("SELECT COUNT(*) FROM orders o JOIN bookings b ON b.id=o.booking_id WHERE b.client_identity_id=$1::uuid", owner).Scan(&orders); e != nil || orders != 0 {
		t.Fatalf("chronology created order %d %v", orders, e)
	}
	t.Log("CLIENT_PERSONAL_APPOINTMENT_CHRONOLOGY_SIGNED_PG_OK")
}
