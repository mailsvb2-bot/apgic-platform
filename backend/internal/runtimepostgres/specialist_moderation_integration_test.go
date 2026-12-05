package runtimepostgres

import (
	"context"
	"encoding/base32"
	"errors"
	"os"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestSpecialistModeratorDecisionAndRevocation(t *testing.T) {
	url := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("no specialist PostgreSQL integration database")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	actor := createDeletionOwner(t, db)
	target := createDeletionOwner(t, db)
	other := createDeletionOwner(t, db)
	if _, err := db.UpsertProfile(target, "Review target", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.UpsertProfile(other, "Other target", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	key := [32]byte{1, 2, 3}
	encoded, err := db.ProvisionSpecialistModerator(ctx, actor, "test-operator", "test-approval", key)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(encoded)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	code := financeMFACode(secret, now.Unix()/30)
	if err := db.ModerateSpecialist(ctx, other, target, "profile", true, code, key, now); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("ungranted actor: %v", err)
	}
	if err := db.ModerateSpecialist(ctx, actor, target, "profile", false, code, key, now); err != nil {
		t.Fatal(err)
	}
	var state string
	if err := db.db.QueryRowContext(ctx, `SELECT review_state FROM specialist_profiles WHERE identity_id=$1::uuid`, target).Scan(&state); err != nil || state != "REJECTED" {
		t.Fatalf("decision not persisted: state=%s err=%v", state, err)
	}
	if err := db.ModerateSpecialist(ctx, actor, other, "profile", false, code, key, now); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("replayed factor: %v", err)
	}
	approvalTime := now.Add(30 * time.Second)
	if err := db.ModerateSpecialist(ctx, actor, other, "profile", true, financeMFACode(secret, approvalTime.Unix()/30), key, approvalTime); err != nil {
		t.Fatalf("approve specialist: %v", err)
	}
	if err := db.db.QueryRowContext(ctx, `SELECT review_state FROM specialist_profiles WHERE identity_id=$1::uuid`, other).Scan(&state); err != nil || state != "APPROVED" {
		t.Fatalf("approval not persisted: state=%s err=%v", state, err)
	}
	var audited bool
	if err := db.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM audit_records a JOIN specialist_profiles p
		ON a.resource_ref='specialist:'||p.id::text WHERE p.identity_id=$1::uuid AND a.actor_id=$2
		AND a.action='SPECIALIST_PROFILE_REVIEW' AND a.new_state->>'review_state'='APPROVED')`, other, actor).Scan(&audited); err != nil || !audited {
		t.Fatalf("approval audit missing: %v %v", audited, err)
	}
	if err := db.RevokeSpecialistModerator(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if active, err := db.ActiveSpecialistModerator(ctx, actor); err != nil || active {
		t.Fatalf("revoked moderator active: %v %v", active, err)
	}
	if err := db.ModerateSpecialist(ctx, actor, other, "profile", false, financeMFACode(secret, now.Unix()/30+1), key, now.Add(30*time.Second)); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("revoked moderator wrote decision: %v", err)
	}
}
