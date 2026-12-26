package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	execCommand "os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestBookingServiceReportSignedJourney(t *testing.T) {
	dsn := os.Getenv("APGIC_BOOKING_REPORT_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated migrated database")
	}
	ctx := context.Background()
	store, e := Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer store.Close()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	exec := func(q string, args ...any) {
		t.Helper()
		if _, e := store.db.ExecContext(ctx, q, args...); e != nil {
			t.Fatal(e)
		}
	}
	client, seller, foreign, admin := createDeletionOwner(t, store), createDeletionOwner(t, store), createDeletionOwner(t, store), createDeletionOwner(t, store)
	if _, e = store.UpsertProfile(seller, "Report specialist", "PSYCHOLOGIST"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.DeclareCapability(seller, "anxiety"); e != nil {
		t.Fatal(e)
	}
	profile, e := store.SubmitEvidence(seller, "anxiety", "DIPLOMA", "ci-reviewed-"+id())
	if e != nil {
		t.Fatal(e)
	}
	if e = store.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:ci"); e != nil {
		t.Fatal(e)
	}
	if e = store.ReviewProfile(seller, true, "reviewer:ci"); e != nil {
		t.Fatal(e)
	}
	if _, e = store.SavePublicDetails(ctx, seller, specialist.PublicDetails{Languages: []string{"ru"}}); e != nil {
		t.Fatal(e)
	}
	if e = store.ReviewProfile(seller, true, "reviewer:ci"); e != nil {
		t.Fatal(e)
	}
	if pub, e := store.Publish(seller, "anxiety"); e != nil || !pub.Allowed {
		t.Fatalf("publish %+v %v", pub, e)
	}
	org, e := store.CreateOrganization(seller, "Report organization")
	if e != nil {
		t.Fatal(e)
	}
	org, e = store.CreateOrganizationDirection(seller, org.ID, "Consultation", "CONSULTATION")
	if e != nil {
		t.Fatal(e)
	}
	product, e := store.CreateOrganizationProduct(seller, org.ID, commerce.OrganizationProductDraft{Name: "Consultation", DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + seller}, RevenueBeneficiaryRef: "identity/" + seller})
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.PublishOrganizationProduct(seller, org.ID, product.ID, time.Now().UTC()); e != nil {
		t.Fatal(e)
	}
	offer, e := store.CreateBookableOffer(seller, product.ID, "anxiety", 190000)
	if e != nil {
		t.Fatal(e)
	}
	slot, hold, booking := id(), id(), id()
	now := time.Now().UTC().Truncate(time.Microsecond)
	start, end, expiry := now.Add(time.Hour), now.Add(time.Hour+30*time.Minute), now.Add(time.Minute)
	exec("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,specialist_offer_id) VALUES($1,$2,'specialist/live',$3,$4,$5)", slot, seller, start, end, offer.ID)
	exec("INSERT INTO booking_holds(id,slot_id,client_identity_id,state,expires_at,created_at,updated_at) VALUES($1,$2,$3,'ACTIVE',$4,$5,$5)", hold, slot, client, expiry, now)
	exec("INSERT INTO bookings(id,slot_id,hold_id,client_identity_id,state,hold_expires_at,starts_at,ends_at,created_at,updated_at) VALUES($1,$2,$3,$4,'HELD',$5,$6,$7,$8,$8)", booking, slot, hold, client, expiry, start, end, now)
	exec("UPDATE bookings SET state='CANCELLED',updated_at=now() WHERE id=$1", booking)
	key := []byte(strings.Repeat("r", 48))
	adminKey := [32]byte{1, 2, 3}
	logicalNow := time.Now().UTC()
	service, e := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if e != nil {
		t.Fatal(e)
	}
	api := httpapi.New(httpapi.Options{Specialists: store, ClientPersonal: store, Demand: service, ClientSessionKey: key, ModerationMFAKey: adminKey, Now: func() time.Time { return logicalNow }})
	cookie := func(actor string) *http.Cookie {
		payload := base64.RawURLEncoding.EncodeToString([]byte(actor + "|" + id() + "|" + strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
		data := "v2." + payload
		mac := hmac.New(sha256.New, key)
		_, _ = mac.Write([]byte(data))
		return &http.Cookie{Name: "__Host-apgic_session", Value: data + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	request := func(actor, method, path, body string, want int) string {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-APGIC-Moderation", "decision-v1")
		if actor != "" {
			r.AddCookie(cookie(actor))
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s %s: got %d want %d %s", method, path, w.Code, want, w.Body.String())
		}
		return w.Body.String()
	}
	path := "/v1/client/bookings/" + booking + "/service-reports"
	request(client, "GET", path, "", 200)
	request(client, "POST", "/v1/booking-service-reports", `{"booking_id":"`+booking+`","kind":"TECHNICAL_FAILURE"}`, 403)
	body := `{"booking_id":"` + booking + `","kind":"COMPLAINT"}`
	first := request(client, "POST", "/v1/booking-service-reports", body, 200)
	var receipt struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if json.Unmarshal([]byte(first), &receipt) != nil || receipt.ID == "" || receipt.State != "RECEIVED" {
		t.Fatal(first)
	}
	if request(client, "POST", "/v1/booking-service-reports", body, 200) != first {
		t.Fatal("replay changed receipt")
	}
	if !strings.Contains(request(client, "GET", path, "", 200), receipt.ID) {
		t.Fatal("report missing")
	}
	request(foreign, "GET", path, "", 403)
	request(seller, "GET", path, "", 403)
	request("", "GET", path, "", 401)
	request(foreign, "POST", "/v1/booking-service-reports", body, 403)
	if e = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic report review", false); e != nil {
		t.Fatal(e)
	}
	defer store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic cleanup", true)
	encoded, e := store.ProvisionSpecialistModerator(ctx, admin, "ci-operator", "synthetic report proof", adminKey)
	if e != nil {
		t.Fatal(e)
	}
	secret, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if e != nil {
		t.Fatal(e)
	}
	code := financeMFACode(secret, logicalNow.Unix()/30)
	decision := `{"outcome":"CONFIRMED","reason":"private-synthetic-evidence","code":"` + code + `"}`
	request(seller, "POST", "/v1/admin/booking-service-reports/"+receipt.ID+"/decision", decision, 403)
	request(admin, "POST", "/v1/admin/booking-service-reports/"+receipt.ID+"/decision", decision, 204)
	out := request(client, "GET", path, "", 200)
	if !strings.Contains(out, "CONFIRMED") || strings.Contains(out, "private-synthetic-evidence") || strings.Contains(out, admin) {
		t.Fatal(out)
	}
	replay := request(client, "POST", "/v1/booking-service-reports", body, 200)
	if !strings.Contains(replay, "CONFIRMED") {
		t.Fatal(replay)
	}
	// Native transport and real desktop/mobile browser use the same signed API
	// and actual canonical report records (not a mocked fulfilled request).
	if os.Getenv("APGIC_RUN_BOOKING_REPORT_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		payload, _ := json.Marshal(map[string]string{"booking": booking, "owner": signed(client), "foreign": signed(foreign), "receipt": receipt.ID})
		harness, e := filepath.Abs("../../../apps/web/e2e/booking-service-report-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_BOOKING_REPORT_ORIGIN="+server.URL, "APGIC_BOOKING_REPORT_FIXTURE="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real journey %v %s", e, output)
		}
		t.Logf("%s", output)
	}

	// Submit/recover the other kind on every CI run, even without browser.
	safety := request(client, "POST", "/v1/booking-service-reports", `{"booking_id":"`+booking+`","kind":"SAFETY_REPORT"}`, 200)
	var safetyReceipt struct {
		ID    string `json:"id"`
		State string `json:"state"`
	}
	if json.Unmarshal([]byte(safety), &safetyReceipt) != nil || safetyReceipt.ID == "" || safetyReceipt.State != "RECEIVED" {
		t.Fatal(safety)
	}
	logicalNow = logicalNow.Add(30 * time.Second)
	code = financeMFACode(secret, logicalNow.Unix()/30)
	decision = `{"outcome":"NOT_CONFIRMED","reason":"private-synthetic-evidence-2","code":"` + code + `"}`
	request(admin, "POST", "/v1/admin/booking-service-reports/"+safetyReceipt.ID+"/decision", decision, 204)
	out = request(client, "GET", path, "", 200)
	if !strings.Contains(out, "NOT_CONFIRMED") || strings.Contains(out, "private-synthetic-evidence") {
		t.Fatal(out)
	}
	// Restriction suppresses both receipt read and replay; no new record.
	logicalNow = logicalNow.Add(30 * time.Second)
	if e = store.AdminSetAccountRestriction(ctx, admin, client, financeMFACode(secret, logicalNow.Unix()/30), "synthetic restriction", true, adminKey, logicalNow); e != nil {
		t.Fatal(e)
	}
	request(client, "GET", path, "", 403)
	request(client, "POST", "/v1/booking-service-reports", body, 403)
	expectedCount := 2
	var count int
	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM booking_service_reports WHERE booking_id=$1", booking).Scan(&count); e != nil || count != expectedCount {
		t.Fatalf("count %d %v", count, e)
	}
}
