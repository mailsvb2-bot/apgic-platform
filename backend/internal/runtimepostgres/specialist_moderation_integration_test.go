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
	// Exercise both document decisions through the same grant and possession
	// proof, including a stale decision that must not consume a new code.
	if _, err := db.DeclareCapability(other, "anxiety"); err != nil {
		t.Fatal(err)
	}
	for i, approved := range []bool{true, false} {
		profile, err := db.SubmitEvidence(other, "anxiety", "DIPLOMA", []string{"private-doc-approve", "private-doc-reject"}[i])
		if err != nil {
			t.Fatal(err)
		}
		var evidenceID string
		if err := db.db.QueryRowContext(ctx, `SELECT id::text FROM specialist_evidence
			WHERE specialist_id=$1::uuid AND evidence_ref=$2`, profile.ID, []string{"private-doc-approve", "private-doc-reject"}[i]).Scan(&evidenceID); err != nil {
			t.Fatal(err)
		}
		at := now.Add(time.Duration(i+2) * 30 * time.Second)
		if err := db.ModerateSpecialist(ctx, actor, evidenceID, "evidence", approved, financeMFACode(secret, at.Unix()/30), key, at); err != nil {
			t.Fatalf("document decision: %v", err)
		}
		want := "REJECTED"
		if approved {
			want = "ACCEPTED"
		}
		if err := db.db.QueryRowContext(ctx, `SELECT state FROM specialist_evidence WHERE id=$1::uuid`, evidenceID).Scan(&state); err != nil || state != want {
			t.Fatalf("document state=%s want=%s err=%v", state, want, err)
		}
		next := at.Add(30 * time.Second)
		if err := db.ModerateSpecialist(ctx, actor, evidenceID, "evidence", approved, financeMFACode(secret, next.Unix()/30), key, next); !errors.Is(err, specialist.ErrEvidenceInvalid) {
			t.Fatalf("stale document decision: %v", err)
		}
	}
	// Exercise the actual binary document owner, not just reference metadata.
	payload := []byte("%PDF-1.4\nqualification integration fixture\n%%EOF\n")
	profile, err := db.SubmitEvidenceDocument(other, "anxiety", "DIPLOMA", payload)
	if err != nil {
		t.Fatal(err)
	}
	var documentID string
	if err := db.db.QueryRowContext(ctx, `SELECT e.id::text FROM specialist_evidence e JOIN specialist_evidence_documents d ON d.evidence_id=e.id WHERE e.specialist_id=$1::uuid`, profile.ID).Scan(&documentID); err != nil {
		t.Fatal(err)
	}
	if _, err := db.SubmitEvidenceDocument(other, "anxiety", "DIPLOMA", payload); err != nil {
		t.Fatal(err)
	}
	var documents int
	if err := db.db.QueryRowContext(ctx, `SELECT count(*) FROM specialist_evidence e JOIN specialist_evidence_documents d ON d.evidence_id=e.id WHERE e.specialist_id=$1::uuid`, profile.ID).Scan(&documents); err != nil || documents != 1 {
		t.Fatalf("document retry duplicated storage: %d %v", documents, err)
	}
	for _, reader := range []struct {
		id        string
		moderator bool
	}{{other, false}, {actor, true}} {
		media, got, err := db.ReadEvidenceDocument(ctx, reader.id, documentID, reader.moderator)
		if err != nil || media != "application/pdf" || string(got) != string(payload) {
			t.Fatalf("authorized document read: %s %v", media, err)
		}
	}
	for _, reader := range []struct {
		id        string
		moderator bool
	}{{target, false}, {target, true}, {other, true}, {actor, false}} {
		if _, _, err := db.ReadEvidenceDocument(ctx, reader.id, documentID, reader.moderator); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
			t.Fatalf("unauthorized document read: %v", err)
		}
	}
	if err := db.RevokeSpecialistModerator(ctx, actor); err != nil {
		t.Fatal(err)
	}
	if _, _, err := db.ReadEvidenceDocument(ctx, actor, documentID, true); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("revoked moderator retained private document access: %v", err)
	}
	if active, err := db.ActiveSpecialistModerator(ctx, actor); err != nil || active {
		t.Fatalf("revoked moderator active: %v %v", active, err)
	}
	if err := db.ModerateSpecialist(ctx, actor, other, "profile", false, financeMFACode(secret, now.Unix()/30+1), key, now.Add(30*time.Second)); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("revoked moderator wrote decision: %v", err)
	}
}
