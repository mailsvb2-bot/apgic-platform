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

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/clientpersonal"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/notification"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Stage a delivery claim, then revoke the underlying waitlist preference before
// the worker reaches the last authorization boundary. Transport is a spy, never SMTP.
func proveWaitlistNotificationRevocation(t *testing.T, store *Checker) {
	ctx, cancel := context.WithTimeout(context.Background(), 20*time.Second)
	defer cancel()
	newID := func() string {
		t.Helper()
		id, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		return id
	}
	exec := func(statement string, args ...any) {
		t.Helper()
		if _, err := store.db.ExecContext(ctx, statement, args...); err != nil {
			t.Fatal(err)
		}
	}
	owner, provider, help := newID(), newID(), newID()
	const specialist = "00000000-0000-0000-0000-000000001001"
	email := owner + "@example.invalid"
	exec("INSERT INTO identities(id) VALUES ($1::uuid)", owner)
	exec("INSERT INTO account_email_credentials(identity_id,email,password_hash,verified_at) VALUES ($1::uuid,$2,'test-only',now())", owner, email)
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref)
		VALUES ($1::uuid,'NOTIFICATION_PROVIDER','SMTP','ACTIVE',$2)`, provider, "secret://ci/waitlist/"+provider)
	exec(`INSERT INTO help_intents(id,identity_id,free_text,state)
		VALUES ($1::uuid,$2::uuid,'waitlist test','DRAFT')`, help, owner)
	exec(`UPDATE help_intents SET state='CONFIRMED',topics=ARRAY['anxiety'],confirmed_at=now(),updated_at=now()
		WHERE id=$1::uuid`, help)
	before := time.Now().UTC().Truncate(time.Microsecond).Add(time.Hour)
	makeNotice := func(at ...time.Time) notification.Intent {
		t.Helper()
		request, err := store.SaveWaitlist(ctx, owner, demand.WaitRequest{
			IntentID: help, SpecialistID: specialist, Mode: "SPECIFIC", Before: before,
		})
		if err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = store.DeleteWaitlist(context.Background(), owner, request.ID) })
		n := notification.Intent{
			ID: newID(), WaitlistID: request.ID, Purpose: "WAITLIST_AVAILABLE",
			IdempotencyKey: "test-waitlist:" + request.ID, Transactional: true, DataClass: "PERSONAL",
		}
		var fixedAt any
		if len(at) == 1 {
			fixedAt = at[0]
		}
		err = store.db.QueryRowContext(ctx, `WITH marked AS (
			UPDATE client_waitlist SET availability_notified_at=COALESCE($3::timestamptz,clock_timestamp()) WHERE id=$1::uuid
			RETURNING id,identity_id,availability_notified_at,before_at
		)
		INSERT INTO notification_intents(id,waitlist_id,waitlist_notice_at,purpose,idempotency_key,transactional,data_class,
		channel_policy_version,created_at,recipient_identity_id,template_version,channel_preferences,not_before,expires_at,consent_basis,sensitive_preview_policy)
		SELECT $2::uuid,id,availability_notified_at,'WAITLIST_AVAILABLE','waitlist:'||id::text||':'||extract(epoch from availability_notified_at)::text,true,'PERSONAL',
		'waitlist-email-v1',availability_notified_at,identity_id,'waitlist-available-v1',
		'{"PUSH":false,"EMAIL":true,"SMS":false}'::jsonb,availability_notified_at,before_at,'REQUESTED_WAITLIST','GENERIC_ONLY'
		FROM marked RETURNING created_at,idempotency_key`, request.ID, n.ID, fixedAt).Scan(&n.CreatedAt, &n.IdempotencyKey)
		if err != nil {
			t.Fatal(err)
		}
		return n
	}
	n := makeNotice()
	service, err := notification.NewTransportService(store)
	if err != nil {
		t.Fatal(err)
	}
	policy, err := notification.NewDeliveryPolicy("waitlist-email-v1", []notification.Channel{notification.ChannelEmail}, false, false)
	if err != nil {
		t.Fatal(err)
	}
	plan, duplicate, err := service.Claim(ctx, n, notification.DeliveryRequest{
		DeliveryID: newID(), AuditID: newID(), ActorID: "system:notification",
		Channel: notification.ChannelEmail, EndpointRef: "verified-account/" + owner, ProviderInstanceID: provider, OccurredAt: time.Now().UTC(),
	}, policy)
	if err != nil || duplicate || plan.State != notification.DeliveryPending {
		t.Fatalf("expected a pending delivery before cancellation: %+v duplicate=%v err=%v", plan, duplicate, err)
	}

	// Update and delete are both committed through the existing preference owner.
	changed, err := store.SaveWaitlist(ctx, owner, demand.WaitRequest{
		IntentID: help, SpecialistID: specialist, Mode: "SPECIFIC", Before: before.Add(time.Minute),
	})
	if err != nil || changed.ID != n.WaitlistID {
		t.Fatalf("update waiting request: %+v %v", changed, err)
	}
	if recipient, err := store.reserveWaitlistEmail(ctx, plan); recipient != "" || !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale claim escaped after changing the request: recipient present=%v err=%v", recipient != "", err)
	}
	if err = store.DeleteWaitlist(ctx, owner, n.WaitlistID); err != nil {
		t.Fatal(err)
	}
	if recipient, err := store.reserveWaitlistEmail(ctx, plan); recipient != "" || !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("stale claim escaped after cancellation: recipient present=%v err=%v", recipient != "", err)
	}
	var reserved int
	if err := store.db.QueryRowContext(ctx, "SELECT count(*) FROM notification_email_dispatches WHERE intent_id=$1::uuid", n.ID).Scan(&reserved); err != nil || reserved != 0 {
		t.Fatalf("cancelled notice acquired a dispatch reservation: %d %v", reserved, err)
	}

	// A new preference gets its own notice. An uncertain SMTP outcome keeps the
	// sole reservation and cannot cause automatic redispatch on the next cycle.
	replacement := makeNotice()
	if replacement.WaitlistID == n.WaitlistID {
		t.Fatal("new waitlist preference reused a cancelled ID")
	}
	calls := 0
	mock := func(_ context.Context, recipient string) error {
		calls++
		if recipient != email {
			t.Fatalf("incorrect destination for new waitlist notice")
		}
		return errors.New("fixture: outcome unknown")
	}
	if count, err := store.DeliverWaitlistEmail(ctx, provider, 10, mock); count != 0 || err == nil || calls != 1 {
		t.Fatalf("new preference dispatch: count=%d calls=%d err=%v", count, calls, err)
	}
	requests, err := store.ReadWaitlist(ctx, owner)
	if err != nil || len(requests) != 1 || requests[0].AvailabilityNotice == nil || requests[0].AvailabilityNotice.State != "DISPATCH_UNCONFIRMED" || requests[0].AvailabilityNotice.IntentID != replacement.ID {
		t.Fatalf("uncertain episode projection %+v %v", requests, err)
	}

	if count, err := store.DeliverWaitlistEmail(ctx, provider, 10, mock); count != 0 || err != nil || calls != 1 {
		t.Fatalf("uncertain dispatch was replayed: count=%d calls=%d err=%v", count, calls, err)
	}
	// Preserve the cancelled episode and uncertain transport as immutable
	// history. Exercise >50 real guarded intent inserts, no external sends.
	if err = store.DeleteWaitlist(ctx, owner, replacement.WaitlistID); err != nil {
		t.Fatal(err)
	}
	tieAt := time.Now().UTC().Truncate(time.Microsecond)
	for i := 0; i < 51; i++ {
		episode := makeNotice(tieAt)
		if err = store.DeleteWaitlist(ctx, owner, episode.WaitlistID); err != nil {
			t.Fatal(err)
		}
	}
	foreign := newID()
	exec("INSERT INTO identities(id) VALUES($1::uuid)", foreign)
	key := []byte("isolated-notice-history-owner-proof-key-0001")
	sign := func(id string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", id, newID(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{ClientPersonal: store, ClientSessionKey: key})
	ownCookie, foreignCookie := sign(owner), sign(foreign)
	call := func(role, cursor, expected string, cookie *http.Cookie, want int) clientpersonal.BookingNoticeHistoryPage {
		t.Helper()
		path := "/v1/client/booking-notices/history?role=" + role
		if cursor != "" {
			path += "&after=" + cursor
		}
		r := httptest.NewRequest("GET", path, nil)
		r.AddCookie(cookie)
		if expected != "" {
			r.Header.Set("X-Booking-Notice-Identity", expected)
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("history status %d want %d %s", w.Code, want, w.Body.String())
		}
		var page clientpersonal.BookingNoticeHistoryPage
		if want == 200 && (json.Unmarshal(w.Body.Bytes(), &page) != nil || page.IdentityID != expected || page.Role != role || !strings.Contains(w.Header().Get("Cache-Control"), "no-store")) {
			t.Fatalf("wrong notice page %s", w.Body.String())
		}
		return page
	}
	page := call("CLIENT", "", owner, ownCookie, 200)
	if len(page.Items) != 50 || page.NextCursor != page.Items[49].ID {
		t.Fatalf("first page %#v", page)
	}
	second := call("CLIENT", page.NextCursor, owner, ownCookie, 200)
	if len(second.Items) != 3 || second.NextCursor != "" {
		t.Fatalf("second page %#v", second)
	}
	seen := map[string]bool{}
	all := append(page.Items, second.Items...)
	for i, row := range all {
		if i > 0 && (row.CreatedAt.After(all[i-1].CreatedAt) || row.CreatedAt.Equal(all[i-1].CreatedAt) && row.ID >= all[i-1].ID) {
			t.Fatal("notice keyset order not deterministic")
		}
		if seen[row.ID] || row.SubjectKind != "WAITLIST" || row.Purpose != "WAITLIST_AVAILABLE" || row.RecipientRole != "CLIENT" {
			t.Fatalf("invalid archived row %#v", row)
		}
		seen[row.ID] = true
	}
	if !seen[n.ID] || !seen[replacement.ID] {
		t.Fatal("cancelled or uncertain old episode lost")
	}
	if specialistPage := call("SPECIALIST", "", owner, ownCookie, 200); len(specialistPage.Items) != 0 {
		t.Fatal("client notices crossed role scope")
	}
	call("SPECIALIST", page.NextCursor, owner, ownCookie, 404)
	call("CLIENT", page.NextCursor, foreign, foreignCookie, 404)
	call("CLIENT", "", foreign, ownCookie, 403)
	call("CLIENT", "", "", ownCookie, 403)
	call("CLIENT", "invalid", owner, ownCookie, 400)
	if foreignPage := call("CLIENT", "", foreign, foreignCookie, 200); len(foreignPage.Items) != 0 {
		t.Fatal("foreign history exposed")
	}
	if os.Getenv("APGIC_RUN_BOOKING_NOTICE_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		payload, _ := json.Marshal(map[string]string{"waitlist": "yes", "owner": ownCookie.Name + "=" + ownCookie.Value, "foreign": foreignCookie.Name + "=" + foreignCookie.Value, "ownerID": owner, "foreignID": foreign})
		harness, e := filepath.Abs("../../../apps/web/e2e/booking-notices-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		cmd := execCommand.CommandContext(ctx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_NOTICE_TEST_ORIGIN="+server.URL, "APGIC_NOTICE_TEST_FIXTURE="+string(payload))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("waitlist notice browser %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Use the very same still-signed cookie, with canonical restriction now
	// applied, to prove strict history authorization rather than bad signature.
	exec("INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", owner, foreign)
	call("CLIENT", "", owner, ownCookie, 403)
	call("CLIENT", page.NextCursor, owner, ownCookie, 403)
	if calls != 1 {
		t.Fatal("history operation invoked transport")
	}
}
