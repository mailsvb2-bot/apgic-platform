package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	execCommand "os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/notification"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Real PostgreSQL owners only; no conformance profile, Product, offer or price.
// This test must run against migrated PostgreSQL and never a fake checkout.
func TestLivePricedSpecialistToDurableHoldAfterRestart(t *testing.T) {
	databaseURL := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("specialist PostgreSQL integration URL is not configured")
	}
	store, err := Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	specialistIdentityID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	created, err := store.UpsertProfile(specialistIdentityID, "Тестовый проверенный специалист", "PSYCHOLOGIST")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.DeclareCapability(specialistIdentityID, "anxiety"); err != nil {
		t.Fatal(err)
	}
	profile, err := store.SubmitEvidence(specialistIdentityID, "anxiety", "DIPLOMA", "test-reviewed-document:live")
	if err != nil {
		t.Fatal(err)
	}
	if len(profile.Evidence) == 0 {
		t.Fatal("missing real evidence row")
	}
	if err := store.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:postgres-live-test"); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewProfile(specialistIdentityID, true, "reviewer:postgres-live-test"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.SavePublicDetails(context.Background(), specialistIdentityID, specialist.PublicDetails{Languages: []string{"ru", "en"}}); err != nil {
		t.Fatal(err)
	}
	if err := store.ReviewProfile(specialistIdentityID, true, "reviewer:postgres-live-test"); err != nil {
		t.Fatal(err)
	}
	published, err := store.Publish(specialistIdentityID, "anxiety")
	if err != nil || !published.Allowed {
		t.Fatalf("publish reviewed specialist: %#v, %v", published, err)
	}
	organization, err := store.CreateOrganization(specialistIdentityID, "Live-priced specialist organization")
	if err != nil {
		t.Fatal(err)
	}
	organization, err = store.CreateOrganizationDirection(specialistIdentityID, organization.ID, "Consultations", "CONSULTATION")
	if err != nil || len(organization.Directions) == 0 {
		t.Fatalf("create actual consultation direction: %#v, %v", organization, err)
	}
	product, err := store.CreateOrganizationProduct(specialistIdentityID, organization.ID, commerce.OrganizationProductDraft{
		Name:                  "Individual consultation",
		DirectionID:           organization.Directions[0].ID,
		CommercialOwnerRef:    "organization/" + organization.ID,
		AuthorRefs:            []string{"identity/" + specialistIdentityID},
		RevenueBeneficiaryRef: "identity/" + specialistIdentityID,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := store.CreateBookableOffer(specialistIdentityID, product.ID, "anxiety", 190000); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		// Draft Product is not authorized for payable offer.
		t.Fatalf("draft product accepted for live offer: %v", err)
	}
	if _, err := store.PublishOrganizationProduct(specialistIdentityID, organization.ID, product.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	offer, err := store.CreateBookableOffer(specialistIdentityID, product.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}
	tomorrow := time.Now().UTC().AddDate(0, 0, 1)
	start := time.Date(tomorrow.Year(), tomorrow.Month(), tomorrow.Day(), 10, 0, 0, 0, time.UTC)
	end := start.Add(50 * time.Minute)
	slot, err := store.AddBookableSlot(specialistIdentityID, offer.ID, start, end)
	if err != nil || slot.OfferID != offer.ID {
		t.Fatalf("persist real priced slot: %#v, err=%v", slot, err)
	}
	if _, err := store.AddBookableSlot(specialistIdentityID, offer.ID, start.Add(10*time.Minute), end.Add(10*time.Minute)); !errors.Is(err, specialist.ErrSlotConflict) {
		t.Fatalf("overlapping live slot not blocked: %v", err)
	}
	if _, err := store.AddBookableSlot("aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", offer.ID, start.Add(time.Hour), end.Add(time.Hour)); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("foreign identity mutated offer slot: %v", err)
	}
	passport, err := store.PublicProfile(context.Background(), created.ID)
	if err != nil || passport.TrustPassport == nil || len(passport.TrustPassport.Topics) != 1 ||
		!passport.TrustPassport.Topics[0].Documented || passport.TrustPassport.Topics[0].TopicID != "anxiety" ||
		passport.TrustPassport.ReliabilityPercent != nil {
		t.Fatalf("canonical trust passport: %#v, %v", passport.TrustPassport, err)
	}
	workspace, err := store.SpecialistWorkspace(context.Background(), specialistIdentityID, start.Add(-time.Minute), end.Add(time.Minute))
	if err != nil || len(workspace) != 1 || !workspace[0].Bookable || !workspace[0].Editable || workspace[0].Availability != "BOOKABLE" {
		t.Fatalf("owner workspace before hold: %#v, %v", workspace, err)
	}
	foreign, err := store.SpecialistWorkspace(context.Background(), "aaaaaaaa-aaaa-4aaa-8aaa-aaaaaaaaaaaa", start.Add(-time.Minute), end.Add(time.Minute))
	if err != nil || len(foreign) != 0 {
		t.Fatalf("foreign workspace disclosed slot: %#v, %v", foreign, err)
	}
	policy := specialist.SchedulePolicy{Timezone: "UTC", WorkingDays: 127, StartMinute: 540, EndMinute: 1080, BreakStart: 600, BreakEnd: 660, MaxMeetings: 6}
	if err := store.SaveSchedulePolicy(context.Background(), specialistIdentityID, policy); err != nil {
		t.Fatal(err)
	}
	readPolicy, err := store.ReadSchedulePolicy(context.Background(), specialistIdentityID)
	if err != nil || readPolicy == nil || *readPolicy != policy {
		t.Fatalf("schedule policy readback: %#v, %v", readPolicy, err)
	}
	blocked, err := store.PublicOffers(context.Background(), created.ID)
	if err != nil || len(blocked) != 0 {
		t.Fatalf("break slot advertised: %#v, %v", blocked, err)
	}
	workspace, err = store.SpecialistWorkspace(context.Background(), specialistIdentityID, start.Add(-time.Minute), end.Add(time.Minute))
	if err != nil || len(workspace) != 1 || workspace[0].Bookable || workspace[0].Availability != "UNAVAILABLE" {
		t.Fatalf("break slot available in workspace: %#v, %v", workspace, err)
	}
	policy.BreakStart, policy.BreakEnd = 0, 0
	if err := store.SaveSchedulePolicy(context.Background(), specialistIdentityID, policy); err != nil {
		t.Fatal(err)
	}
	publicBeforeHold, err := store.PublicOffers(context.Background(), created.ID)
	if err != nil || len(publicBeforeHold) != 1 || publicBeforeHold[0].ID != offer.ID ||
		publicBeforeHold[0].PriceMinor != 190000 || publicBeforeHold[0].Currency != "RUB" ||
		len(publicBeforeHold[0].Slots) != 1 || publicBeforeHold[0].Slots[0].SlotID != slot.ID {
		t.Fatalf("public directory fabricated or omitted live priced slot: %#v err=%v", publicBeforeHold, err)
	}
	offers, err := store.BookableOffers()
	if err != nil {
		t.Fatal(err)
	}
	found := false
	for _, candidate := range offers {
		if candidate.ID == offer.ID {
			if candidate.PriceMinor != 190000 || candidate.Profile.ID != created.ID ||
				len(candidate.Slots) != 1 || candidate.Slots[0].ID != slot.ID {
				t.Fatalf("live offer not sourced from canonical price and slot: %#v", candidate)
			}
			if len(candidate.Languages) != 2 || candidate.Languages[0] != "ru" || candidate.Languages[1] != "en" {
				t.Fatalf("canonical profile languages missing from matching supply: %v", candidate.Languages)
			}
			found = true
		}
	}
	if !found {
		t.Fatalf("real priced specialist absent from PostgreSQL supply")
	}

	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	clientIdentityID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	intent, err := service.CreateIntentForIdentity(clientIdentityID, "мне тревожно")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ConfirmIntent(intent.ID, []string{"anxiety"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	matches, topic, err := service.Matches(intent.ID, "anxiety")
	if err != nil {
		t.Fatal(err)
	}
	bookable := false
	for _, match := range matches {
		if match.OfferID == offer.ID {
			if topic != "anxiety" || match.PriceMinor != offer.PriceMinor || match.Sponsored {
				t.Fatalf("paid specialist fabricated or mispriced: %#v", match)
			}
			bookable = true
		}
	}
	if !bookable {
		t.Fatal("verified priced specialist not actionable in live match result")
	}
	slots, err := service.SlotsForOffer(created.ID, offer.ID)
	if err != nil || len(slots) != 1 || slots[0].ID != slot.ID {
		t.Fatalf("live slot list = %#v, err=%v", slots, err)
	}
	// The actual signed API rejects a confirmed intent for an unrelated
	// published capability; it must not create an impossible preference.
	key := []byte("isolated-specific-waitlist-api-session-key-0001")
	sign := func(actor string) *http.Cookie {
		t.Helper()
		session, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, session, time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	clientCookie, specialistCookie := sign(clientIdentityID), sign(specialistIdentityID)
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	call := func(handler http.Handler, method, path, body string, cookie *http.Cookie) *httptest.ResponseRecorder {
		t.Helper()
		r := httptest.NewRequest(method, path, strings.NewReader(body))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		w := httptest.NewRecorder()
		handler.ServeHTTP(w, r)
		if w.Header().Get("Cache-Control") != "private, no-store" {
			t.Fatalf("waitlist response cache: %s", w.Header().Get("Cache-Control"))
		}
		return w
	}
	createBody := func(intentID string, before time.Time) string {
		b, err := json.Marshal(demand.WaitRequest{IntentID: intentID, Mode: demand.WaitSpecific, SpecialistID: created.ID, Before: before})
		if err != nil {
			t.Fatal(err)
		}
		// Submit only the preference fields; server-owned ID and markers are absent.
		var payload map[string]any
		if err = json.Unmarshal(b, &payload); err != nil {
			t.Fatal(err)
		}
		delete(payload, "id")
		b, err = json.Marshal(payload)
		if err != nil {
			t.Fatal(err)
		}
		return string(b)
	}
	wrongIntent, err := service.CreateIntentForIdentity(clientIdentityID, "плохо сплю")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ConfirmIntent(wrongIntent.ID, []string{"sleep"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	if resp := call(api, http.MethodPost, "/v1/client/waitlist", createBody(wrongIntent.ID, end.Add(time.Hour)), clientCookie); resp.Code != 400 {
		t.Fatalf("unrelated published specialist accepted: %d %s", resp.Code, resp.Body.String())
	}
	if resp := call(api, http.MethodGet, "/v1/client/waitlist", "", nil); resp.Code != 401 {
		t.Fatalf("anonymous waitlist read: %d", resp.Code)
	}
	wait, err := service.JoinWaitlist(context.Background(), clientIdentityID, demand.WaitRequest{
		IntentID: intent.ID, Mode: demand.WaitSpecific, SpecialistID: created.ID, Before: end.Add(time.Hour),
	})
	if err != nil || wait.ID == "" {
		t.Fatalf("durable waitlist registration: %#v, %v", wait, err)
	}
	sameWait, err := service.JoinWaitlist(context.Background(), clientIdentityID, demand.WaitRequest{
		IntentID: intent.ID, Mode: demand.WaitSpecific, SpecialistID: created.ID, Before: end.Add(time.Hour),
	})
	if err != nil || sameWait.ID != wait.ID {
		t.Fatalf("waitlist registration replay: %#v, %v", sameWait, err)
	}
	views, err := service.Waitlist(context.Background(), clientIdentityID)
	if err != nil || len(views) != 1 || views[0].Status != demand.WaitStatusAvailable || views[0].SpecialistName != created.DisplayName || len(views[0].Candidates) != 1 || views[0].Candidates[0].Slot.ID != slot.ID || views[0].Candidates[0].PriceMinor != offer.PriceMinor {
		t.Fatalf("waitlist canonical candidates: %#v, %v", views, err)
	}
	// Withdraw the publication, not the preference. The owner sees an explicit
	// unavailable state without stale public name or selectable slot. No new
	// preference or hold is authorized until the real specialist republishes.
	if _, err = store.Unpublish(specialistIdentityID, "anxiety"); err != nil {
		t.Fatal(err)
	}
	if resp := call(api, http.MethodPost, "/v1/client/waitlist", createBody(intent.ID, end.Add(time.Hour)), clientCookie); resp.Code != 400 {
		t.Fatalf("unpublished specialist accepted: %d %s", resp.Code, resp.Body.String())
	}
	readView := func(handler http.Handler, cookie *http.Cookie) []demand.WaitView {
		t.Helper()
		resp := call(handler, http.MethodGet, "/v1/client/waitlist", "", cookie)
		var payload struct {
			Entries []demand.WaitView `json:"entries"`
		}
		if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &payload) != nil {
			t.Fatalf("waitlist read: %d %s", resp.Code, resp.Body.String())
		}
		return payload.Entries
	}
	if got := readView(api, clientCookie); len(got) != 1 || got[0].Status != demand.WaitStatusUnavailable || got[0].SpecialistName != "" || len(got[0].Candidates) != 0 {
		t.Fatalf("withdrawn profile disclosed as selectable: %#v", got)
	}
	if got := readView(api, specialistCookie); len(got) != 0 {
		t.Fatalf("specialist saw private preferences: %#v", got)
	}
	if resp := call(api, http.MethodPost, "/v1/client/waitlist/"+wait.ID+"/accept", fmt.Sprintf(`{"slot_id":%q}`, slot.ID), clientCookie); resp.Code == 201 {
		t.Fatal("withdrawn specialist hold created")
	}
	if published, err = store.Publish(specialistIdentityID, "anxiety"); err != nil || !published.Allowed {
		t.Fatalf("republish: %#v %v", published, err)
	}
	if got := readView(api, clientCookie); len(got) != 1 || got[0].Status != demand.WaitStatusAvailable || len(got[0].Candidates) != 1 {
		t.Fatalf("republished availability: %#v", got)
	}
	// Simulate the deadline passing for this synthetic row. Even a formerly
	// available slot cannot be accepted after the user's original window.
	if _, err = store.db.Exec(`UPDATE client_waitlist SET before_at=clock_timestamp()-interval '1 second' WHERE id=$1::uuid`, wait.ID); err != nil {
		t.Fatal(err)
	}
	if got := readView(api, clientCookie); len(got) != 1 || got[0].Status != demand.WaitStatusExpired || len(got[0].Candidates) != 0 {
		t.Fatalf("expired preference remains actionable: %#v", got)
	}
	if resp := call(api, http.MethodPost, "/v1/client/waitlist/"+wait.ID+"/accept", fmt.Sprintf(`{"slot_id":%q}`, slot.ID), clientCookie); resp.Code == 201 {
		t.Fatal("expired preference hold created")
	}
	if resp := call(api, http.MethodPost, "/v1/client/waitlist", createBody(intent.ID, end.Add(time.Hour)), clientCookie); resp.Code != 201 {
		t.Fatalf("renew preference: %d %s", resp.Code, resp.Body.String())
	}
	// Exercise actual candidate selection → durable notification intent before the
	// slot is held, using the same real PostgreSQL and demand owner. A failure
	// for an earlier candidate must not starve the next applicant.
	if !t.Run("waitlist_notice_isolation_and_retry", func(t *testing.T) {
		ctx := context.Background()
		other, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		otherIntent, err := service.CreateIntentForIdentity(other, "мне тревожно")
		if err != nil {
			t.Fatal(err)
		}
		if _, err = service.ConfirmIntent(otherIntent.ID, []string{"anxiety"}, nil, nil); err != nil {
			t.Fatal(err)
		}
		blocked, err := service.JoinWaitlist(ctx, other, demand.WaitRequest{IntentID: otherIntent.ID,
			Mode: demand.WaitSpecific, SpecialistID: created.ID, Before: end.Add(time.Hour)})
		if err != nil {
			t.Fatal(err)
		}
		defer func() {
			if err := service.LeaveWaitlist(ctx, other, blocked.ID); err != nil {
				t.Error(err)
			}
		}()
		// Negative fixture scoped to a single generated UUID, only on the explicit
		// integration database. It cannot affect another waitlist or real delivery.
		var quoted string
		if err = store.db.QueryRowContext(ctx, "SELECT quote_literal($1::uuid)", blocked.ID).Scan(&quoted); err != nil {
			t.Fatal(err)
		}
		if _, err = store.db.ExecContext(ctx, `ALTER TABLE notification_intents ADD CONSTRAINT ci_waitlist_block_one_candidate
			CHECK (waitlist_id IS DISTINCT FROM `+quoted+`::uuid) NOT VALID`); err != nil {
			t.Fatal(err)
		}
		defer func() {
			if _, err := store.db.ExecContext(ctx, "ALTER TABLE notification_intents DROP CONSTRAINT IF EXISTS ci_waitlist_block_one_candidate"); err != nil {
				t.Error(err)
			}
		}()
		if _, err = store.db.ExecContext(ctx, `UPDATE client_waitlist SET availability_checked_at=CASE WHEN id=$1::uuid THEN '2000-01-01'::timestamptz ELSE '2000-01-02'::timestamptz END
			WHERE id IN ($1::uuid,$2::uuid)`, blocked.ID, wait.ID); err != nil {
			t.Fatal(err)
		}
		if count, err := store.QueueWaitlistAvailability(ctx, 1000); err == nil || count < 1 {
			t.Fatalf("one candidate error must not prevent next notice: count=%d err=%v", count, err)
		}
		check := func(id string, want int, marked bool) {
			t.Helper()
			var count int
			var actual bool
			if err := store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM notification_intents WHERE waitlist_id=$1::uuid AND purpose='WAITLIST_AVAILABLE'), availability_notified_at IS NOT NULL FROM client_waitlist WHERE id=$1::uuid`, id).Scan(&count, &actual); err != nil || count != want || actual != marked {
				t.Fatalf("notice/marker mismatch: count=%d marked=%v err=%v", count, actual, err)
			}
		}
		check(blocked.ID, 0, false)
		check(wait.ID, 1, true)
		if _, err := store.db.ExecContext(ctx, "ALTER TABLE notification_intents DROP CONSTRAINT ci_waitlist_block_one_candidate"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.QueueWaitlistAvailability(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		check(blocked.ID, 1, true)
		check(wait.ID, 1, true)
		if _, err := store.QueueWaitlistAvailability(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		check(blocked.ID, 1, true)
		check(wait.ID, 1, true)
	}) {
		t.FailNow()
	}
	if !t.Run("waitlist_rearms_after_availability_disappears", func(t *testing.T) {
		ctx := context.Background()
		newID := func() string {
			t.Helper()
			id, err := persistentid.New()
			if err != nil {
				t.Fatal(err)
			}
			return id
		}
		readEvidence := func(state string) *demand.WaitlistNoticeEvidence {
			t.Helper()
			resp := call(api, http.MethodGet, "/v1/client/waitlist", "", clientCookie)
			var page struct {
				IdentityID string            `json:"identity_id"`
				Entries    []demand.WaitView `json:"entries"`
			}
			if resp.Code != 200 || json.Unmarshal(resp.Body.Bytes(), &page) != nil || page.IdentityID != clientIdentityID || len(page.Entries) != 1 || page.Entries[0].Request.ID != wait.ID {
				t.Fatal(resp.Body.String())
			}
			if strings.Contains(resp.Body.String(), "@example.invalid") || strings.Contains(resp.Body.String(), "secret://ci/availability") || strings.Contains(resp.Body.String(), "verified-account/") {
				t.Fatal("private transport endpoint leaked")
			}
			notice := page.Entries[0].Request.AvailabilityNotice
			if state == "" {
				if notice != nil {
					t.Fatalf("obsolete episode leaked %+v", notice)
				}
				return nil
			}
			if notice == nil || notice.State != state || page.Entries[0].Request.AvailabilityNotifiedAt == nil || !notice.EpisodeAt.Equal(*page.Entries[0].Request.AvailabilityNotifiedAt) {
				t.Fatalf("wanted %s, got %+v", state, notice)
			}
			return notice
		}
		noEmail := readEvidence("NO_VERIFIED_EMAIL")
		foreign := call(api, http.MethodGet, "/v1/client/waitlist", "", specialistCookie)
		if foreign.Code != 200 || strings.Contains(foreign.Body.String(), noEmail.IntentID) {
			t.Fatal("foreign waitlist episode")
		}
		denied := httptest.NewRequest(http.MethodGet, "/v1/client/waitlist", nil)
		denied.AddCookie(specialistCookie)
		denied.Header.Set("X-Waitlist-Identity", clientIdentityID)
		rec := httptest.NewRecorder()
		api.ServeHTTP(rec, denied)
		if rec.Code != 403 {
			t.Fatalf("waitlist identity fence %d", rec.Code)
		}
		if got := call(api, http.MethodGet, "/v1/client/waitlist?identity_id="+clientIdentityID, "", specialistCookie); got.Code != 400 {
			t.Fatalf("accepted query identity %d", got.Code)
		}
		provider := newID()
		email := clientIdentityID + "@example.invalid"
		if _, err := store.db.ExecContext(ctx, `INSERT INTO account_email_credentials(identity_id,email,password_hash,verified_at) VALUES ($1::uuid,$2,'test-only',now())`, clientIdentityID, email); err != nil {
			t.Fatal(err)
		}
		if _, err := store.db.ExecContext(ctx, `INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES ($1::uuid,'NOTIFICATION_PROVIDER','SMTP','ACTIVE',$2)`, provider, "secret://ci/availability/"+provider); err != nil {
			t.Fatal(err)
		}
		readEvidence("REGISTERED")
		transport, err := notification.NewTransportService(store)
		if err != nil {
			t.Fatal(err)
		}
		policyDelivery, err := notification.NewDeliveryPolicy("waitlist-email-v1", []notification.Channel{notification.ChannelEmail}, false, false)
		if err != nil {
			t.Fatal(err)
		}
		claimCurrent := func() notification.DeliveryPlan {
			t.Helper()
			n := notification.Intent{WaitlistID: wait.ID, Purpose: "WAITLIST_AVAILABLE", Transactional: true, DataClass: "PERSONAL"}
			if err := store.db.QueryRowContext(ctx, `SELECT i.id::text,i.idempotency_key,i.created_at FROM notification_intents i JOIN client_waitlist w ON w.id=i.waitlist_id AND w.availability_notified_at=i.waitlist_notice_at WHERE w.id=$1::uuid`, wait.ID).Scan(&n.ID, &n.IdempotencyKey, &n.CreatedAt); err != nil {
				t.Fatal(err)
			}
			plan, duplicate, err := transport.Claim(ctx, n, notification.DeliveryRequest{DeliveryID: newID(), AuditID: newID(), ActorID: "system:notification", Channel: notification.ChannelEmail, EndpointRef: "verified-account/" + clientIdentityID, ProviderInstanceID: provider, OccurredAt: time.Now().UTC()}, policyDelivery)
			if err != nil || duplicate || plan.State != notification.DeliveryPending {
				t.Fatalf("claim availability episode: %+v %v %v", plan, duplicate, err)
			}
			return plan
		}
		old := claimCurrent()
		if n := readEvidence("QUEUED"); n.IntentID != old.IntentID {
			t.Fatal(n)
		}
		withdrawn := policy
		withdrawn.BreakStart, withdrawn.BreakEnd = 600, 660
		if err := store.SaveSchedulePolicy(ctx, specialistIdentityID, withdrawn); err != nil {
			t.Fatal(err)
		}
		if _, err := store.QueueWaitlistAvailability(ctx, 1000); err != nil {
			t.Fatal(err)
		}
		views, err := service.Waitlist(ctx, clientIdentityID)
		if err != nil || len(views) != 1 || views[0].Status != demand.WaitStatusWaiting || views[0].SpecialistName != created.DisplayName || len(views[0].Candidates) != 0 || views[0].Request.AvailabilityNotifiedAt != nil {
			t.Fatalf("obsolete notice not cleared: %+v %v", views, err)
		}
		readEvidence("")
		if recipient, err := store.reserveWaitlistEmail(ctx, old); recipient != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("obsolete availability reserved email: %v %v", recipient != "", err)
		}
		if err := store.SaveSchedulePolicy(ctx, specialistIdentityID, policy); err != nil {
			t.Fatal(err)
		}
		for i := 0; i < 2; i++ {
			if _, err := store.QueueWaitlistAvailability(ctx, 1000); err != nil {
				t.Fatal(err)
			}
		}
		views, err = service.Waitlist(ctx, clientIdentityID)
		if err != nil || len(views) != 1 || len(views[0].Candidates) != 1 || views[0].Request.AvailabilityNotifiedAt == nil {
			t.Fatalf("new availability not surfaced: %+v %v", views, err)
		}
		var noticeCount int
		if err := store.db.QueryRowContext(ctx, `SELECT count(*) FROM notification_intents WHERE waitlist_id=$1::uuid`, wait.ID).Scan(&noticeCount); err != nil || noticeCount != 2 {
			t.Fatalf("expected immutable two episodes without duplicate: %d %v", noticeCount, err)
		}
		fresh := claimCurrent()
		if n := readEvidence("QUEUED"); n.IntentID != fresh.IntentID {
			t.Fatal(n)
		}
		if old.IntentID == fresh.IntentID {
			t.Fatal("new availability reused obsolete notification")
		}
		if recipient, err := store.reserveWaitlistEmail(ctx, old); recipient != "" || !errors.Is(err, sql.ErrNoRows) {
			t.Fatalf("old claim reactivated: %v %v", recipient != "", err)
		}
		// Actual notification worker with an in-process transport spy only.
		sends := 0
		spy := func(_ context.Context, recipient string) error {
			sends++
			if recipient != email {
				t.Fatal("foreign destination")
			}
			return nil
		}
		if count, err := store.DeliverWaitlistEmail(ctx, provider, 10, spy); count != 1 || err != nil || sends != 1 {
			t.Fatalf("synthetic SMTP accepted %d %v calls=%d", count, err, sends)
		}
		if n := readEvidence("SENT"); n.IntentID != fresh.IntentID {
			t.Fatal(n)
		}
		if count, err := store.DeliverWaitlistEmail(ctx, provider, 10, spy); count != 0 || err != nil || sends != 1 {
			t.Fatalf("replayed dispatch %d %v calls=%d", count, err, sends)
		}
		if os.Getenv("APGIC_RUN_WAITLIST_NOTICE_BROWSER") == "1" {
			server := httptest.NewServer(api)
			defer server.Close()
			cookieText := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
			payload, _ := json.Marshal(map[string]string{"owner": cookieText(clientCookie), "foreign": cookieText(specialistCookie), "ownerID": clientIdentityID, "foreignID": specialistIdentityID, "intent": fresh.IntentID})
			harness, e := filepath.Abs("../../../apps/web/e2e/waitlist-notice-real.mjs")
			if e != nil {
				t.Fatal(e)
			}
			runCtx, stop := context.WithTimeout(ctx, 2*time.Minute)
			defer stop()
			cmd := execCommand.CommandContext(runCtx, "node", harness)
			cmd.Env = append(os.Environ(), "APGIC_WAITLIST_NOTICE_ORIGIN="+server.URL, "APGIC_WAITLIST_NOTICE_FIXTURE="+string(payload))
			output, e := cmd.CombinedOutput()
			if e != nil {
				t.Fatalf("waitlist notice browser %v %s", e, output)
			}
			t.Logf("%s", output)
		}
		// A real delivery receipt is not available in this fixture; a synthetic
		// canonical state transition proves the distinct readback only.
		if _, err := store.db.ExecContext(ctx, "UPDATE notification_deliveries SET state='DELIVERED',updated_at=clock_timestamp() WHERE id=$1::uuid", fresh.DeliveryID); err != nil {
			t.Fatal(err)
		}
		readEvidence("DELIVERED")

	}) {
		t.FailNow()
	}
	if _, err := service.AcceptWaitlist(context.Background(), specialistIdentityID, wait.ID, slot.ID); !errors.Is(err, demand.ErrWaitlistNotFound) {
		t.Fatalf("foreign waitlist accepted: %v", err)
	}
	// The browser uses precisely this signed endpoint; a lost acknowledgement
	// recovers the same durable hold via the signed projection after restart.
	body := fmt.Sprintf(`{"slot_id":%q}`, slot.ID)
	path := "/v1/client/waitlist/" + wait.ID + "/accept"
	if denied := call(api, http.MethodPost, path, body, specialistCookie); denied.Code != 404 {
		t.Fatalf("foreign acceptance: %d %s", denied.Code, denied.Body.String())
	}
	receipt := call(api, http.MethodPost, path, body, clientCookie)
	var accepted demand.Hold
	if receipt.Code != 201 || json.Unmarshal(receipt.Body.Bytes(), &accepted) != nil || accepted.SlotID != slot.ID {
		t.Fatalf("real signed live hold: %d %s", receipt.Code, receipt.Body.String())
	}
	hold, err := service.AcceptWaitlist(context.Background(), clientIdentityID, wait.ID, slot.ID)
	if err != nil || hold.ID != accepted.ID || hold.BookingID != accepted.BookingID {
		t.Fatalf("real live slot replay failed: %v", err)
	}
	// A durable hold can precede creation of the booking row. Do not invent a booking ID in the workspace.
	workspace, err = store.SpecialistWorkspace(context.Background(), specialistIdentityID, start.Add(-time.Minute), end.Add(time.Minute))
	if err != nil || len(workspace) != 1 || workspace[0].Bookable || workspace[0].Editable || workspace[0].Availability != "RESERVED" || workspace[0].BookingID != "" {
		t.Fatalf("owner workspace after hold: %#v, %v", workspace, err)
	}
	// Reputation must be IMPOSSIBLE to mint from a reserved but unfinished
	// booking, even by its genuine signed client.
	if _, err := store.SubmitVerifiedFeedback(clientIdentityID, hold.BookingID, 5); !errors.Is(err, specialist.ErrFeedbackNotEligible) {
		t.Fatalf("unfinished live hold minted a verified client rating: %v", err)
	}
	if _, err := store.SubmitVerifiedFeedback(specialistIdentityID, hold.BookingID, 5); !errors.Is(err, specialist.ErrFeedbackNotEligible) {
		t.Fatalf("foreign booking owner minted verified feedback: %v", err)
	}
	// Public price and availability are computed against the same canonical held
	// slot state as the client journey. Once held, a slot cannot remain advertised.
	publicAfterHold, err := store.PublicOffers(context.Background(), created.ID)
	if err != nil || len(publicAfterHold) != 0 {
		t.Fatalf("held slot remained in public availability: %#v err=%v", publicAfterHold, err)
	}
	if hold.IntentID != intent.ID || hold.OfferID != offer.ID {
		t.Fatalf("lost immutable booking provenance: %#v", hold)
	}
	// Public supply must no longer advertise this exclusively occupied slot,
	// but exact origin-bound retries must not depend on public availability.
	hidden, err := store.BookableOffers()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range hidden {
		if item.ID == offer.ID {
			t.Fatalf("held slot still offered publicly: %#v", item)
		}
	}
	same, err := service.AcquireHold(intent.ID, slot.ID, clientIdentityID)
	if err != nil || same.ID != hold.ID {
		t.Fatalf("initial live retry was not idempotent: %#v err=%v", same, err)
	}
	// Simulate a new API process with the same PostgreSQL: readback cannot
	// depend on a browser tab-local cache or the old in-memory service.
	restarted, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	waitReplay, err := restarted.AcceptWaitlist(context.Background(), clientIdentityID, wait.ID, slot.ID)
	if err != nil || waitReplay.ID != hold.ID || waitReplay.WaitlistID != wait.ID {
		t.Fatalf("waitlist replay after restart: %#v, %v", waitReplay, err)
	}
	restartedAPI := httpapi.New(httpapi.Options{Demand: restarted, Specialists: store, ClientSessionKey: key})
	if got := readView(restartedAPI, clientCookie); len(got) != 1 || got[0].Status != demand.WaitStatusReserved || got[0].Hold == nil || got[0].Hold.ID != accepted.ID || got[0].Hold.BookingID != accepted.BookingID || got[0].Hold.SlotID != slot.ID {
		t.Fatalf("signed durable hold readback: %#v", got)
	}
	if _, err = store.Unpublish(specialistIdentityID, "anxiety"); err != nil {
		t.Fatal(err)
	}
	if got := readView(restartedAPI, clientCookie); len(got) != 1 || got[0].Status != demand.WaitStatusReserved || got[0].SpecialistName != "" || got[0].Hold == nil || got[0].Hold.ID != hold.ID {
		t.Fatalf("publication revocation hid an existing receipt: %#v", got)
	}
	if replay := call(restartedAPI, http.MethodPost, path, body, clientCookie); replay.Code != 201 {
		t.Fatalf("exact accepted reservation no longer recoverable: %d %s", replay.Code, replay.Body.String())
	}
	if published, err = store.Publish(specialistIdentityID, "anxiety"); err != nil || !published.Allowed {
		t.Fatalf("republish after receipt check: %#v %v", published, err)
	}
	views, err = restarted.Waitlist(context.Background(), clientIdentityID)
	if err != nil || len(views) != 1 || views[0].Hold == nil || views[0].Hold.ID != hold.ID || len(views[0].Candidates) != 0 {
		t.Fatalf("waitlist hold readback: %#v, %v", views, err)
	}
	status, err := restarted.ReadBookingStatus(hold.BookingID, clientIdentityID)
	if err != nil || status == nil || status.State != "HELD" ||
		status.HoldID != hold.ID {
		t.Fatalf("live booking vanished after API restart: %#v, err=%v", status, err)
	}
	if _, err := restarted.ReadBookingStatus(hold.BookingID, specialistIdentityID); !errors.Is(err, demand.ErrBookingNotFound) {
		t.Fatalf("cross-owner booking status leaked: %v", err)
	}
	afterRestartReplay, err := restarted.AcquireHold(intent.ID, slot.ID, clientIdentityID)
	if err != nil || afterRestartReplay.ID != hold.ID ||
		afterRestartReplay.IntentID != intent.ID || afterRestartReplay.OfferID != offer.ID {
		t.Fatalf("PostgreSQL-backed replay failed after restart: %#v err=%v", afterRestartReplay, err)
	}
	otherIntent, err := restarted.CreateIntentForIdentity(clientIdentityID, "мне опять тревожно")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := restarted.ConfirmIntent(otherIntent.ID, []string{"anxiety"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	// A different confirmed request from the same signed customer remains
	// ineligible for the original hold, regardless of matching topic. In both
	// in-memory and PostgreSQL-backed paths the canonical denial is UNAVAILABLE.
	if other, err := restarted.AcquireHold(otherIntent.ID, slot.ID, clientIdentityID); !errors.Is(err, demand.ErrSlotUnavailable) || other != nil {
		t.Fatalf("same client borrowed another intent's paid slot after restart: %#v err=%v", other, err)
	}
	paused, err := store.PauseBookableOffer(specialistIdentityID, offer.ID)
	if err != nil || paused.State != "PAUSED" {
		t.Fatalf("live offer pause = %#v, err=%v", paused, err)
	}
	paused, err = store.PauseBookableOffer(specialistIdentityID, offer.ID)
	if err != nil || paused.State != "PAUSED" {
		t.Fatalf("idempotent pause failed: %#v, err=%v", paused, err)
	}
	afterPause, err := store.BookableOffers()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range afterPause {
		if item.ID == offer.ID {
			t.Fatal("paused offer still purchasable")
		}
	}
	// Pause does not erase historical durable holds already issued to a client.
	afterRestart, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	status, err = afterRestart.ReadBookingStatus(hold.BookingID, clientIdentityID)
	if err != nil || status == nil || status.HoldID != hold.ID {
		t.Fatalf("paused offer erased historical hold: %#v, err=%v", status, err)
	}
	updatedOffer, err := store.CreateBookableOffer(specialistIdentityID, product.ID, "anxiety", 240000)
	if err != nil || updatedOffer.PriceMinor != 240000 || updatedOffer.ID == offer.ID {
		t.Fatalf("immutable price could not be corrected via new version: %#v, err=%v", updatedOffer, err)
	}
	// The revocation probe uses a NEW free slot. A held slot alone would
	// not prove that qualification blocks fresh booking acquisition.
	newStart := start.Add(3 * time.Hour)
	newSlot, err := store.AddBookableSlot(specialistIdentityID, updatedOffer.ID, newStart, newStart.Add(50*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	publicFresh, err := store.PublicOffers(context.Background(), created.ID)
	if err != nil || len(publicFresh) != 1 || publicFresh[0].ID != updatedOffer.ID ||
		len(publicFresh[0].Slots) != 1 || publicFresh[0].Slots[0].SlotID != newSlot.ID {
		t.Fatalf("real refreshed offer absent: %#v err=%v", publicFresh, err)
	}
	// An operator starts withdrawing the qualification while a client with a
	// stale screen tries to hold a genuine second slot. The DB serializes the
	// fresh hold against canonical mutable owners, not an old MVCC snapshot.
	revokeTx, err := store.db.BeginTx(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = revokeTx.ExecContext(context.Background(),
		`UPDATE specialist_capabilities SET verification_state='REVOKED',updated_at=now()
		  WHERE specialist_id=$1::uuid AND topic_id='anxiety'`, created.ID); err != nil {
		_ = revokeTx.Rollback()
		t.Fatal(err)
	}
	overlap := make(chan error, 1)
	go func() {
		_, acquireErr := restarted.AcquireHold(intent.ID, newSlot.ID, clientIdentityID)
		overlap <- acquireErr
	}()
	time.Sleep(75 * time.Millisecond)
	select {
	case premature := <-overlap:
		if premature == nil {
			_ = revokeTx.Rollback()
			t.Fatal("new slot was held during a concurrent revocation")
		}
	default:
	}
	if err := revokeTx.Commit(); err != nil {
		t.Fatal(err)
	}
	select {
	case outcome := <-overlap:
		if outcome == nil {
			t.Fatal("a client committed a new hold after qualification withdrawal")
		}
	case <-time.After(5 * time.Second):
		t.Fatal("qualification/hold serialization did not release canonical locks")
	}
	if err := store.RevokeCapability(created.ID, "anxiety", "reviewer:postgres-revoke"); err != nil {
		t.Fatal(err)
	}
	if err := store.RevokeCapability(created.ID, "anxiety", "reviewer:postgres-revoke"); err != nil {
		t.Fatalf("revocation replay must be idempotent: %v", err)
	}
	// Exercise the original long-lived service, which still caches the
	// previously eligible priced offer. Search must honor the current
	// PostgreSQL publication owner rather than resurrect that cache entry.
	withdrawnSearch, err := service.Search("anxiety")
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range withdrawnSearch.Entries {
		if entry.SpecialistID == created.ID {
			t.Fatal("revoked specialist leaked through stale live search cache")
		}
	}
	currentDirectory, err := store.PublicProfiles(context.Background(), "anxiety", 21, 0)
	if err != nil {
		t.Fatal(err)
	}
	for _, entry := range currentDirectory {
		if entry.ID == created.ID {
			t.Fatal("revoked qualification remained in public search")
		}
	}
	if _, err := store.PublicProfile(context.Background(), created.ID); !errors.Is(err, specialist.ErrPublicProfileNotFound) {
		t.Fatalf("revoked qualification still has public profile: %v", err)
	}
	if _, err := store.PublicOffers(context.Background(), created.ID); !errors.Is(err, specialist.ErrPublicProfileNotFound) {
		t.Fatalf("revoked qualification still has public offers: %v", err)
	}
	currentSupply, err := store.BookableOffers()
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range currentSupply {
		if item.ID == updatedOffer.ID {
			t.Fatal("revoked qualification remained in canonical available offers")
		}
	}
	afterRevoke, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	currentMatches, _, err := afterRevoke.Matches(intent.ID, "anxiety")
	if err != nil {
		t.Fatal(err)
	}
	for _, candidate := range currentMatches {
		if candidate.OfferID == updatedOffer.ID {
			t.Fatal("revoked qualification remained in confirmed HelpIntent matching")
		}
	}
	if _, err := afterRevoke.AcquireHold(intent.ID, newSlot.ID, clientIdentityID); err == nil {
		t.Fatal("revoked qualification accepted new hold from stale client view")
	}
	status, err = afterRevoke.ReadBookingStatus(hold.BookingID, clientIdentityID)
	if err != nil || status == nil || status.HoldID != hold.ID {
		t.Fatalf("revoke erased historical booking: %#v err=%v", status, err)
	}
	if decision, err := store.Publish(specialistIdentityID, "anxiety"); err != nil || decision.Allowed {
		t.Fatalf("revoked competence could republish without review: %#v err=%v", decision, err)
	}
}
