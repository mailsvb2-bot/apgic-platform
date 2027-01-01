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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestClientReservationWithdrawalSignedJourney(t *testing.T) {
	dsn := os.Getenv("APGIC_RESERVATION_WITHDRAWAL_TEST_DATABASE_URL")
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
	slot, hold := id(), id()
	now := time.Now().UTC().Truncate(time.Microsecond)
	start, end, expiry := now.Add(time.Hour), now.Add(time.Hour+30*time.Minute), now.Add(10*time.Minute)
	exec("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,specialist_offer_id) VALUES($1,$2,'specialist/live',$3,$4,$5)", slot, seller, start, end, offer.ID)
	exec("INSERT INTO booking_holds(id,slot_id,client_identity_id,state,expires_at,created_at,updated_at) VALUES($1,$2,$3,'ACTIVE',$4,$5,$5)", hold, slot, client, expiry, now)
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
	// A separate synthetic owner can continue beyond 50 and operate on the
	// exact remote hold without weakening old-device revision checks.
	pager := createDeletionOwner(t, store)
	var lastHold string
	for n := 0; n < 51; n++ {
		slotID, holdID := id(), id()
		at := start.Add(time.Duration(100+n) * time.Hour)
		exec("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,specialist_offer_id) VALUES($1,$2,'specialist/live',$3,$4,$5)", slotID, seller, at, at.Add(30*time.Minute), offer.ID)
		exec("INSERT INTO booking_holds(id,slot_id,client_identity_id,state,expires_at,created_at,updated_at) VALUES($1,$2,$3,'ACTIVE',$4,$5,$5)", holdID, slotID, pager, expiry, now)
		lastHold = holdID
	}
	parsePage := func(raw string) specialist.ReservationPage {
		t.Helper()
		var out specialist.ReservationPage
		if json.Unmarshal([]byte(raw), &out) != nil {
			t.Fatal(raw)
		}
		return out
	}
	listPath := "/v1/client/reservations"
	firstPage := parsePage(request(pager, "GET", listPath, "", 200))
	if len(firstPage.Items) != 50 || firstPage.NextCursor == "" {
		t.Fatalf("page size %d continuation %q", len(firstPage.Items), firstPage.NextCursor)
	}
	nextPath := listPath + "?after=" + firstPage.NextCursor
	secondPage := parsePage(request(pager, "GET", nextPath, "", 200))
	if len(secondPage.Items) != 1 || secondPage.Items[0].HoldID != lastHold || secondPage.NextCursor != "" || !secondPage.Items[0].CanWithdraw {
		t.Fatalf("second page %+v", secondPage)
	}
	request(client, "GET", nextPath, "", 409)
	request(pager, "GET", listPath+"?after=bad", "", 400)
	request(pager, "GET", listPath+"?after=%ZZ", "", 400)
	request(pager, "GET", listPath+"?other=x", "", 400)
	request(pager, "GET", nextPath+"&after=bad", "", 400)
	path := "/v1/client/reservations/" + hold + "/withdrawal"
	parse := func(raw string) specialist.ReservationWithdrawal {
		t.Helper()
		var out specialist.ReservationWithdrawal
		if json.Unmarshal([]byte(raw), &out) != nil {
			t.Fatal(raw)
		}
		return out
	}
	initial := parse(request(client, "GET", path, "", 200))
	if !initial.CanWithdraw || initial.BookingMaterialized || initial.State != "HELD" {
		t.Fatalf("initial %+v", initial)
	}
	if !strings.Contains(request(client, "GET", "/v1/client/reservations", "", 200), hold) {
		t.Fatal("cross-device hold missing")
	}
	request(foreign, "GET", path, "", 404)
	request(seller, "GET", path, "", 404)
	request("", "GET", path, "", 401)
	receiptPath := path + "?receipt_revision=" + initial.Revision
	request(client, "GET", receiptPath, "", 409)
	request(foreign, "GET", receiptPath, "", 404)
	request(client, "GET", path+"?receipt_revision=bad", "", 400)
	request(client, "GET", receiptPath+"&receipt_revision="+initial.Revision, "", 400)
	wrongOwner := httptest.NewRequest("GET", path, nil)
	wrongOwner.AddCookie(cookie(client))
	wrongOwner.Header.Set("X-Reservation-Identity", foreign)
	denied := httptest.NewRecorder()
	api.ServeHTTP(denied, wrongOwner)
	if denied.Code != 403 {
		t.Fatalf("explicit owner mismatch %d", denied.Code)
	}
	// Independent synthetic holders exercise fresh actual mutations in each client.
	fixtureHold := func(actor string, at time.Time) (string, string) {
		t.Helper()
		s, h := id(), id()
		exec("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,specialist_offer_id) VALUES($1,$2,'specialist/live',$3,$4,$5)", s, seller, at, at.Add(30*time.Minute), offer.ID)
		exec("INSERT INTO booking_holds(id,slot_id,client_identity_id,state,expires_at,created_at,updated_at) VALUES($1,$2,$3,'ACTIVE',$4,$5,$5)", h, s, actor, expiry, now)
		r := parse(request(actor, "GET", listPath+"/"+h+"/withdrawal", "", 200))
		return h, r.BookingID
	}
	mobileOwner, nativeOwner := createDeletionOwner(t, store), createDeletionOwner(t, store)
	mobileHold, mobileBooking := fixtureHold(mobileOwner, start.Add(300*time.Hour))
	nativeHold, _ := fixtureHold(nativeOwner, start.Add(301*time.Hour))
	body := `{"revision":"` + initial.Revision + `"}`
	request(foreign, "POST", path, body, 404)
	request(seller, "POST", path, body, 404)
	request(client, "POST", path, `{"revision":"`+strings.Repeat("a", 64)+`"}`, 409)
	if os.Getenv("APGIC_RUN_RESERVATION_WITHDRAWAL_BROWSER") == "1" {
		scopeOwner := createDeletionOwner(t, store)
		scopeHold, _ := fixtureHold(scopeOwner, start.Add(303*time.Hour))
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		payload, _ := json.Marshal(map[string]string{"hold": hold, "booking": initial.BookingID, "owner": signed(client), "foreign": signed(foreign), "pager": signed(pager), "page_hold": lastHold, "page_actor": pager, "owner_id": client, "mobile_owner": signed(mobileOwner), "mobile_owner_id": mobileOwner, "mobile_hold": mobileHold, "mobile_booking": mobileBooking, "native_owner": signed(nativeOwner), "native_owner_id": nativeOwner, "native_hold": nativeHold, "scope_owner": signed(scopeOwner), "scope_owner_id": scopeOwner, "scope_hold": scopeHold})
		harness, e := filepath.Abs("../../../apps/web/e2e/reservation-withdrawal-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_RESERVATION_TEST_ORIGIN="+server.URL, "APGIC_RESERVATION_TEST_FIXTURE="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real withdrawal %v %s", e, output)
		}
		t.Logf("%s", output)
		var scopeAuditCount int
		if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM audit_records WHERE action='BOOKING_WITHDRAWAL' AND old_state->>'hold_id'=$1", scopeHold).Scan(&scopeAuditCount); e != nil || scopeAuditCount != 1 {
			t.Fatalf("scope withdrawal audit count %d %v", scopeAuditCount, e)
		}
	}
	anchor := firstPage.Items[49]
	request(pager, "POST", listPath+"/"+anchor.HoldID+"/withdrawal", `{"revision":"`+anchor.Revision+`"}`, 200)
	request(pager, "GET", nextPath, "", 409)
	final := secondPage.Items[0]
	request(pager, "POST", listPath+"/"+final.HoldID+"/withdrawal", `{"revision":"`+final.Revision+`"}`, 200)
	cancelled := parse(request(client, "POST", path, body, 200))
	proof := parse(request(client, "GET", receiptPath, "", 200))
	if proof != cancelled {
		t.Fatalf("exact receipt mismatch %+v %+v", proof, cancelled)
	}
	request(client, "GET", path+"?receipt_revision="+strings.Repeat("b", 64), "", 409)
	request(foreign, "GET", receiptPath, "", 404)
	// Current terminal state without the original client audit is not proof.
	expiredOwner := createDeletionOwner(t, store)
	expiredHold, _ := fixtureHold(expiredOwner, start.Add(302*time.Hour))
	expiredPath := listPath + "/" + expiredHold + "/withdrawal"
	expiredPrior := parse(request(expiredOwner, "GET", expiredPath, "", 200))
	exec("UPDATE booking_holds SET state='EXPIRED',updated_at=clock_timestamp() WHERE id=$1", expiredHold)
	if expired := parse(request(expiredOwner, "GET", expiredPath, "", 200)); expired.State != "EXPIRED" {
		t.Fatal(expired)
	}
	request(expiredOwner, "GET", expiredPath+"?receipt_revision="+expiredPrior.Revision, "", 409)
	if cancelled.State != "CANCELLED" || cancelled.CanWithdraw || cancelled.BookingMaterialized {
		t.Fatalf("withdraw %+v", cancelled)
	}
	if again := parse(request(client, "POST", path, body, 200)); again.Revision != cancelled.Revision {
		t.Fatalf("replay %+v", again)
	}
	request(client, "POST", path, `{"revision":"`+strings.Repeat("b", 64)+`"}`, 409)
	if got := request(client, "GET", "/v1/bookings/"+initial.BookingID, "", 200); !strings.Contains(got, `"state":"CANCELLED"`) {
		t.Fatal(got)
	}
	if got := request(client, "GET", "/v1/slot-holds/"+hold, "", 200); !strings.Contains(got, `"state":"RELEASED"`) || !strings.Contains(got, `"booking_state":"CANCELLED"`) {
		t.Fatal(got)
	}
	var count int
	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM bookings WHERE hold_id=$1", hold).Scan(&count); e != nil || count != 0 {
		t.Fatalf("invented booking %d %v", count, e)
	}
	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM audit_records WHERE action='BOOKING_WITHDRAWAL' AND old_state->>'hold_id'=$1", hold).Scan(&count); e != nil || count != 1 {
		t.Fatalf("withdrawal audit count %d %v", count, e)
	}
	// Same slot can immediately be acquired through the canonical hold function.
	another := id()
	var acquired bool
	if e = store.db.QueryRowContext(ctx, "SELECT acquired FROM apgic_acquire_slot_hold($1::uuid,$2::uuid,$3::uuid,$4,$5)", another, slot, foreign, expiry, now).Scan(&acquired); e != nil || !acquired {
		t.Fatalf("slot did not reopen %v", e)
	}
	// Materialized booking with no order uses the existing cancellation owner.
	makeBooking := func(at time.Time) (string, string) {
		t.Helper()
		s, h, b := id(), id(), id()
		exec("INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,specialist_offer_id) VALUES($1,$2,'specialist/live',$3,$4,$5)", s, seller, at, at.Add(30*time.Minute), offer.ID)
		exec("INSERT INTO booking_holds(id,slot_id,client_identity_id,state,expires_at,created_at,updated_at) VALUES($1,$2,$3,'ACTIVE',$4,$5,$5)", h, s, client, expiry, now)
		exec("INSERT INTO bookings(id,slot_id,hold_id,client_identity_id,state,hold_expires_at,starts_at,ends_at,created_at,updated_at) VALUES($1,$2,$3,$4,'HELD',$5,$6,$7,$8,$8)", b, s, h, client, expiry, at, at.Add(30*time.Minute), now)
		return h, b
	}
	hold2, booking2 := makeBooking(start.Add(time.Hour))
	forge := func(book, recipient, key string) {
		t.Helper()
		if _, e := store.db.ExecContext(ctx, `INSERT INTO notification_intents(id,booking_id,recipient_identity_id,purpose,idempotency_key,transactional,data_class,channel_policy_version,created_at)
 VALUES($1,$2,$3,'BOOKING_CANCELLED_SPECIALIST',$4,true,'TRANSACTIONAL','notification-v1',now())`, id(), book, recipient, key); e == nil {
			t.Fatalf("forged notice accepted %s", key)
		}
	}
	forge(booking2, seller, "admin-booking-cancelled-specialist:"+booking2)
	calendarProvider, job := id(), id()
	exec("INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'CALENDAR_PROVIDER','CI','ACTIVE','synthetic-calendar')", calendarProvider)
	exec(`INSERT INTO calendar_sync_jobs(id,booking_id,booking_version,provider_instance_id,target_ref,idempotency_key,state,created_at,updated_at)
 VALUES($1,$2,1,$3,'synthetic-calendar',$4,'PENDING',$5,$5)`, job, booking2, calendarProvider, "ci-calendar:"+job, now)
	path2 := "/v1/client/reservations/" + hold2 + "/withdrawal"
	blocked := parse(request(client, "GET", path2, "", 200))
	if blocked.CanWithdraw || blocked.Reason != "REVIEW_REQUIRED" {
		t.Fatal(blocked)
	}
	request(client, "POST", path2, `{"revision":"`+blocked.Revision+`"}`, 409)
	exec("UPDATE calendar_sync_jobs SET state='SYNCED',provider_event_ref='synthetic-event',updated_at=now() WHERE id=$1", job)
	// One cancellation may project many provider destinations. A single
	// operation timestamp must satisfy the exact PENDING creation invariant
	// for every child, not depend on two volatile clock reads sharing a tick.
	const calendarTargets = 64
	addSettledCalendar := func(book string, targets int) {
		t.Helper()
		for i := 0; i < targets; i++ {
			j := id()
			exec(`INSERT INTO calendar_sync_jobs(id,booking_id,booking_version,provider_instance_id,target_ref,idempotency_key,state,created_at,updated_at)
 VALUES($1,$2,1,$3,$4,$5,'PENDING',$6,$6)`, j, book, calendarProvider, "synthetic-calendar:"+j, "ci-calendar:"+j, now)
			exec("UPDATE calendar_sync_jobs SET state='SYNCED',provider_event_ref=$2,updated_at=now() WHERE id=$1", j, "synthetic-event:"+j)
		}
	}
	assertCalendarCancellation := func(book string, want int) {
		t.Helper()
		var total, exact, timestamps int
		err := store.db.QueryRowContext(ctx, `
 SELECT count(*),count(*) FILTER(WHERE child.state='PENDING' AND child.created_at=child.updated_at
  AND child.provider_event_ref=parent.provider_event_ref AND child.idempotency_key='calendar-cancel:'||parent.booking_id::text||':'||parent.id::text
  AND parent.state='SYNCED' AND parent.booking_version=1),
 count(DISTINCT child.created_at)
 FROM calendar_sync_jobs child
 JOIN calendar_sync_jobs parent ON parent.booking_id=child.booking_id AND parent.provider_instance_id=child.provider_instance_id
  AND parent.target_ref=child.target_ref AND parent.booking_version=child.booking_version-1
 WHERE child.booking_id=$1 AND child.booking_version=2`, book).Scan(&total, &exact, &timestamps)
		if err != nil || total != want || exact != want || timestamps != 1 {
			t.Fatalf("calendar cancellation projection: total=%d exact=%d timestamps=%d want=%d err=%v", total, exact, timestamps, want, err)
		}
	}
	addSettledCalendar(booking2, calendarTargets-1)
	ready := parse(request(client, "GET", path2, "", 200))
	if !ready.CanWithdraw || !ready.BookingMaterialized || ready.Revision == blocked.Revision {
		t.Fatal(ready)
	}
	result := parse(request(client, "POST", path2, `{"revision":"`+ready.Revision+`"}`, 200))
	if result.State != "CANCELLED" || result.BookingID != booking2 {
		t.Fatal(result)
	}
	assertCalendarCancellation(booking2, calendarTargets)
	if replay := parse(request(client, "POST", path2, `{"revision":"`+ready.Revision+`"}`, 200)); replay.Revision != result.Revision {
		t.Fatal("materialized reservation replay changed receipt", replay)
	}
	var projectedAgain int
	if e = store.db.QueryRowContext(ctx, "SELECT apgic_enqueue_cancelled_calendar($1::uuid)", booking2).Scan(&projectedAgain); e != nil || projectedAgain != 0 {
		t.Fatalf("calendar projection replay %d %v", projectedAgain, e)
	}
	assertCalendarCancellation(booking2, calendarTargets)

	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM notification_intents WHERE booking_id=$1 AND purpose IN ('BOOKING_CANCELLED','BOOKING_CANCELLED_SPECIALIST')", booking2).Scan(&count); e != nil || count != 2 {
		t.Fatalf("notifications %d %v", count, e)
	}
	var notices clientpersonal.BookingNoticePage
	for _, pair := range []struct{ actor, purpose, role string }{{client, "BOOKING_CANCELLED", "CLIENT"}, {seller, "BOOKING_CANCELLED_SPECIALIST", "SPECIALIST"}} {
		raw := request(pair.actor, "GET", "/v1/client/booking-notices", "", 200)
		if json.Unmarshal([]byte(raw), &notices) != nil || notices.IdentityID != pair.actor || len(notices.Items) != 1 || notices.Items[0].BookingID != booking2 || notices.Items[0].Purpose != pair.purpose || notices.Items[0].RecipientRole != pair.role {
			t.Fatal(raw)
		}
	}
	// Synthetic, persisted transport states; no network provider is invoked.
	provider := id()
	exec("INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'NOTIFICATION_PROVIDER','CI','ACTIVE','synthetic-notice')", provider)
	var clientNotice string
	if e = store.db.QueryRowContext(ctx, "SELECT id::text FROM notification_intents WHERE booking_id=$1 AND purpose='BOOKING_CANCELLED'", booking2).Scan(&clientNotice); e != nil {
		t.Fatal(e)
	}
	for _, spec := range []struct{ channel, state string }{{"PUSH", "PENDING"}, {"EMAIL", "SENT"}, {"EMAIL", "DELIVERED"}, {"SMS", "FAILED_RETRYABLE"}, {"PUSH", "SUPPRESSED"}} {
		delivery := id()
		exec(`INSERT INTO notification_deliveries(id,intent_id,channel,endpoint_ref,provider_instance_id,delivery_idempotency_key,state,created_at,updated_at)
 VALUES($1,$2,$3,'private-endpoint-ci',$4,$5,'PENDING',$6,$6)`, delivery, clientNotice, spec.channel, provider, "ci:"+delivery, now)
		if spec.state == "DELIVERED" {
			exec("UPDATE notification_deliveries SET state='SENT',provider_reference='private-provider-ci',updated_at=now() WHERE id=$1", delivery)
		}
		if spec.state != "PENDING" {
			exec("UPDATE notification_deliveries SET state=$2,updated_at=now() WHERE id=$1", delivery, spec.state)
		}
	}
	stateRaw := request(client, "GET", "/v1/client/booking-notices", "", 200)
	if strings.Contains(stateRaw, "private-endpoint-ci") || strings.Contains(stateRaw, "private-provider-ci") || json.Unmarshal([]byte(stateRaw), &notices) != nil || len(notices.Items) != 1 || len(notices.Items[0].Deliveries) != 5 {
		t.Fatal(stateRaw)
	}
	seenStates := map[string]bool{}
	for _, delivery := range notices.Items[0].Deliveries {
		seenStates[delivery.State] = delivery.Count == 1
	}
	for _, state := range []string{"PENDING", "SENT", "DELIVERED", "FAILED_RETRYABLE", "SUPPRESSED"} {
		if !seenStates[state] {
			t.Fatal(stateRaw)
		}
	}
	raw := request(foreign, "GET", "/v1/client/booking-notices", "", 200)
	if json.Unmarshal([]byte(raw), &notices) != nil || len(notices.Items) != 0 {
		t.Fatal(raw)
	}
	if os.Getenv("APGIC_RUN_BOOKING_NOTICE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		signed := func(actor string) string { c := cookie(actor); return c.Name + "=" + c.Value }
		payload, _ := json.Marshal(map[string]string{"owner": signed(client), "seller": signed(seller), "foreign": signed(foreign), "ownerID": client, "sellerID": seller, "foreignID": foreign})
		harness, e := filepath.Abs("../../../apps/web/e2e/booking-notices-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
		defer stop()
		cmd := execCommand.CommandContext(runCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_NOTICE_TEST_ORIGIN="+server.URL, "APGIC_NOTICE_TEST_FIXTURE="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("booking notice browser %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	request(client, "GET", "/v1/client/booking-notices?identity_id="+seller, "", 400)
	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM orders WHERE booking_id=$1", booking2).Scan(&count); e != nil || count != 0 {
		t.Fatalf("financial mutation %d %v", count, e)
	}
	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM calendar_sync_jobs WHERE booking_id=$1 AND booking_version=2 AND state='PENDING' AND provider_event_ref='synthetic-event'", booking2).Scan(&count); e != nil || count != 1 {
		t.Fatalf("calendar cancellation %d %v", count, e)
	}
	forge(booking2, foreign, "admin-booking-cancelled-specialist:"+booking2+"-foreign")
	forge(booking2, seller, "wrong-specialist-cancellation:"+booking2)
	request(client, "GET", "/v1/bookings/"+booking2+"/calendar.ics", "", 409)
	hold3, booking3 := makeBooking(start.Add(2 * time.Hour))
	addSettledCalendar(booking3, 8)
	if e = store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic admin", false); e != nil {
		t.Fatal(e)
	}
	defer store.SetPlatformAdminGrant(ctx, admin, "ci-operator", "synthetic cleanup", true)
	encoded, e := store.ProvisionSpecialistModerator(ctx, admin, "ci-operator", "synthetic admin proof", adminKey)
	if e != nil {
		t.Fatal(e)
	}
	secret, e := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if e != nil {
		t.Fatal(e)
	}
	logicalNow = time.Now().UTC()
	decision := `{"reason":"synthetic cancellation","code":"` + financeMFACode(secret, logicalNow.Unix()/30) + `"}`
	request(foreign, "POST", "/v1/admin/bookings/"+booking3+"/cancel", decision, 403)
	request(admin, "POST", "/v1/admin/bookings/"+booking3+"/cancel", decision, 204)
	assertCalendarCancellation(booking3, 8)
	if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM notification_intents WHERE booking_id=$1 AND purpose IN ('BOOKING_CANCELLED','BOOKING_CANCELLED_SPECIALIST')", booking3).Scan(&count); e != nil || count != 2 {
		t.Fatalf("admin notices %d %v", count, e)
	}
	if state := parse(request(client, "GET", "/v1/client/reservations/"+hold3+"/withdrawal", "", 200)); state.State != "CANCELLED" || state.CanWithdraw {
		t.Fatal(state)
	}
	exec("INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", seller, admin)
	request(seller, "GET", "/v1/client/booking-notices", "", 403)

}
