package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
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
	makeNotice := func() notification.Intent {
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
		err = store.db.QueryRowContext(ctx, `WITH marked AS (
			UPDATE client_waitlist SET availability_notified_at=clock_timestamp() WHERE id=$1::uuid
			RETURNING id,identity_id,availability_notified_at,before_at
		)
		INSERT INTO notification_intents(id,waitlist_id,waitlist_notice_at,purpose,idempotency_key,transactional,data_class,
		channel_policy_version,created_at,recipient_identity_id,template_version,channel_preferences,not_before,expires_at,consent_basis,sensitive_preview_policy)
		SELECT $2::uuid,id,availability_notified_at,'WAITLIST_AVAILABLE','waitlist:'||id::text||':'||extract(epoch from availability_notified_at)::text,true,'PERSONAL',
		'waitlist-email-v1',availability_notified_at,identity_id,'waitlist-available-v1',
		'{"PUSH":false,"EMAIL":true,"SMS":false}'::jsonb,availability_notified_at,before_at,'REQUESTED_WAITLIST','GENERIC_ONLY'
		FROM marked RETURNING created_at,idempotency_key`, request.ID, n.ID).Scan(&n.CreatedAt, &n.IdempotencyKey)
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
}
