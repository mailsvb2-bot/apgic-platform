package runtimepostgres

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Normal owner preference renewal, no booking or payment. Expiration is seeded
// only in the isolated synthetic test database.
func TestSignedExpiredWaitlistRenewalNormalPostgres(t *testing.T) {
	if os.Getenv("APGIC_RUN_WAITLIST_RENEWAL_BROWSER") != "1" {
		t.Skip("explicit ordinary waitlist browser fixture required")
	}
	dsn := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	u, e := url.Parse(dsn)
	if e != nil || u.Hostname() != "127.0.0.1" || !strings.Contains(u.Path, "test") {
		t.Skip("requires isolated loopback synthetic PostgreSQL")
	}
	ctx := context.Background()
	store, e := Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	specialistID, e := persistentid.New()
	if e != nil {
		t.Fatal(e)
	}
	profile, e := store.UpsertProfile(specialistID, "Тестовый специалист ожидания", "PSYCHOLOGIST")
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.DeclareCapability(specialistID, "anxiety"); e != nil {
		t.Fatal(e)
	}
	reviewed, e := store.SubmitEvidence(specialistID, "anxiety", "DIPLOMA", "synthetic-reviewed-document")
	if e != nil || len(reviewed.Evidence) == 0 {
		t.Fatal("synthetic qualification unavailable", e)
	}
	if e = store.ReviewEvidence(reviewed.Evidence[0].ID, true, "reviewer:postgres-live-test"); e != nil {
		t.Fatal(e)
	}
	if e = store.ReviewProfile(specialistID, true, "reviewer:postgres-live-test"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.SavePublicDetails(ctx, specialistID, specialist.PublicDetails{Languages: []string{"ru", "en"}}); e != nil {
		t.Fatal(e)
	}
	if e = store.ReviewProfile(specialistID, true, "reviewer:postgres-live-test"); e != nil {
		t.Fatal(e)
	}
	published, e := store.Publish(specialistID, "anxiety")
	if e != nil || !published.Allowed {
		t.Fatal("publish synthetic specialist", e)
	}
	service, e := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if e != nil {
		t.Fatal(e)
	}
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, ClientSessionKey: []byte(strings.Repeat("r", 48))})
	type scenario struct {
		Owner   string `json:"owner"`
		Cookie  string `json:"cookie"`
		ID      string `json:"id"`
		Days    int    `json:"days"`
		Hours   int    `json:"hours"`
		Minutes int    `json:"minutes"`
	}
	seed := func(days, hours, minutes int) scenario {
		t.Helper()
		start := httptest.NewRequest(http.MethodPost, "https://apgic.ru/v1/help-intents", strings.NewReader(`{"free_text":"Synthetic consultation preference"}`))
		start.Header.Set("Content-Type", "application/json")
		start.Header.Set("Origin", "https://apgic.ru")
		w := httptest.NewRecorder()
		api.ServeHTTP(w, start)
		var intent demand.Intent
		cookies := w.Result().Cookies()
		if w.Code != 201 || json.Unmarshal(w.Body.Bytes(), &intent) != nil || intent.ClientIdentityID == "" || len(cookies) != 1 {
			t.Fatal("normal signed client creation unavailable", w.Code)
		}
		if _, e := service.ConfirmIntent(intent.ID, []string{"anxiety"}, nil, nil); e != nil {
			t.Fatal(e)
		}
		wait, e := service.JoinWaitlist(ctx, intent.ClientIdentityID, demand.WaitRequest{IntentID: intent.ID, Mode: demand.WaitSpecific, SpecialistID: profile.ID, Before: time.Now().UTC().AddDate(0, 0, 7)})
		if e != nil {
			t.Fatal(e)
		}
		if _, e = store.db.ExecContext(ctx, "UPDATE client_waitlist SET before_at=$2 WHERE id=$1::uuid", wait.ID, time.Now().UTC().Add(-time.Hour)); e != nil {
			t.Fatal(e)
		}
		return scenario{intent.ClientIdentityID, cookies[0].Name + "=" + cookies[0].Value, wait.ID, days, hours, minutes}
	}
	scenarios := map[string]scenario{"native": seed(0, 2, 37), "mobile": seed(3, 4, 15), "desktop": seed(42, 5, 20)}
	srv := httptest.NewServer(api)
	defer srv.Close()
	data, _ := json.Marshal(scenarios)
	harness, e := filepath.Abs("../../../apps/web/e2e/waitlist-renewal-normal-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	deadline, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(deadline, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_WAITLIST_RENEWAL_ORIGIN="+srv.URL, "APGIC_WAITLIST_RENEWAL_FIXTURE="+string(data))
	out, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("normal renewal real journey: %v %s", e, out)
	}
	t.Logf("%s", out)
	for _, scenario := range scenarios {
		var rows, holds int
		var id string
		var before time.Time
		if e = store.db.QueryRow("SELECT count(*),min(id::text),min(before_at) FROM client_waitlist WHERE identity_id=$1::uuid", scenario.Owner).Scan(&rows, &id, &before); e != nil || rows != 1 || id != scenario.ID || time.Until(before) < time.Duration(scenario.Days*1440+scenario.Hours*60+scenario.Minutes-1)*time.Minute {
			t.Fatalf("exact renewal not stored: rows=%d %v", rows, e)
		}
		if e = store.db.QueryRow("SELECT count(*) FROM booking_holds WHERE client_identity_id=$1::uuid", scenario.Owner).Scan(&holds); e != nil || holds != 0 {
			t.Fatal("preference is not a reservation", holds, e)
		}
	}
}
