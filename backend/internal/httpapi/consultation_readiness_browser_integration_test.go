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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

func TestSignedConsultationReadinessAcknowledgementBrowser(t *testing.T) {
	dsn := os.Getenv("APGIC_READINESS_RECEIPT_TEST_DATABASE_URL")
	u, parseErr := url.Parse(dsn)
	if parseErr != nil || u.Hostname() != "127.0.0.1" || !strings.HasPrefix(u.Path, "/apgic_readiness_receipt_") || os.Getenv("APGIC_RUN_READINESS_RECEIPT_BROWSER") != "1" {
		t.Skip("isolated readiness receipt browser DB not configured")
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
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	runSQL := func(q string, args ...any) {
		t.Helper()
		if _, e := db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	secret := []byte("isolated-readiness-browser-session-key-0001")
	manager, e := newClientSessionManager(secret, time.Now)
	if e != nil {
		t.Fatal(e)
	}
	type fixture struct {
		Booking    string `json:"booking"`
		Specialist string `json:"specialist"`
		Cookie     string `json:"cookie"`
	}
	fixtures := []fixture{}
	for n := 0; n < 2; n++ {
		client, specialist, slot, hold, booking := id(), id(), id(), id(), id()
		stamp := time.Now().UTC().Truncate(time.Microsecond)
		runSQL("INSERT INTO identities(id) VALUES($1),($2)", client, specialist)
		runSQL("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive) VALUES($1,$2,'tenant/readiness-receipt-test',$3,$4,true)", slot, specialist, stamp.Add(10*time.Minute), stamp.Add(40*time.Minute))
		runSQL("SELECT * FROM apgic_acquire_slot_hold($1,$2,$3,$4,$5)", hold, slot, client, stamp.Add(5*time.Minute), stamp)
		runSQL("SELECT * FROM apgic_create_booking_from_hold($1,$2,$3)", booking, hold, stamp.Add(time.Millisecond))
		runSQL("UPDATE bookings SET state='CONFIRMED',updated_at=$2 WHERE id=$1", booking, stamp.Add(2*time.Millisecond))
		ready, e := store.ConfirmConsultationReady(ctx, booking, client, time.Now().UTC())
		if e != nil || ready == nil || ready.ClientReadyAt == nil || ready.SpecialistReadyAt != nil {
			t.Fatalf("ordinary initial readiness: %+v %v", ready, e)
		}
		cookie, e := manager.issue(specialist)
		if e != nil {
			t.Fatal(e)
		}
		fixtures = append(fixtures, fixture{Booking: booking, Specialist: specialist, Cookie: cookie.Name + "=" + cookie.Value})
	}
	server := httptest.NewServer(New(Options{ClientSessionKey: secret, ConsultationJourney: store}))
	defer server.Close()
	data, e := json.Marshal(fixtures)
	if e != nil {
		t.Fatal(e)
	}
	harness, e := filepath.Abs("../../../apps/web/e2e/consultation-readiness-receipt-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	chain, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(chain, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_READINESS_ORIGIN="+server.URL, "APGIC_READINESS_FIXTURES="+string(data))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("actual readiness acknowledgement browser: %v %s", e, output)
	}
	t.Logf("%s", output)
	for _, f := range fixtures {
		ready, e := store.ReadConsultationReady(ctx, f.Booking, f.Specialist)
		if e != nil || ready == nil || ready.Role != "SPECIALIST" || ready.ClientReadyAt == nil || ready.SpecialistReadyAt == nil {
			t.Fatalf("durable ordinary readiness: %+v %v", ready, e)
		}
		var readyCount, joinCount int
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM consultation_participant_readiness WHERE booking_id=$1::uuid", f.Booking).Scan(&readyCount); e != nil || readyCount != 2 {
			t.Fatalf("readiness rows=%d %v", readyCount, e)
		}
		if e = db.QueryRowContext(ctx, "SELECT count(*) FROM communication_join_authorizations WHERE booking_id=$1::uuid", f.Booking).Scan(&joinCount); e != nil || joinCount != 0 {
			t.Fatalf("unexpected join rows=%d %v", joinCount, e)
		}
	}
}
