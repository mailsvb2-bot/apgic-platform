package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/privacy"
)

func deletionTestPolicy(t *testing.T, refs []string, absent bool) ([]byte, ed25519.PublicKey, string) {
	t.Helper()
	pub, priv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	policy := privacy.DeletionPolicy{
		Version: "approved-postgres-test-v1", Scope: "PRODUCTION",
		ProductionApproved: true, Jurisdiction: "CI-TEST",
		ApprovedAt: now.Add(-time.Minute), ExpiresAt: now.Add(time.Hour),
		RetentionReason: "CI retention of immutable consultation and finance evidence",
		ProviderRefs:    refs, NoExternalData: absent,
		DataClasses: map[string]string{
			"PROFILE": "ERASE", "HELP_INTENT": "ANONYMIZE",
			"CONSULTATION_EVIDENCE": "RETAIN_WITH_REASON",
			"FINANCIAL_EVIDENCE":    "RETAIN_WITH_REASON",
			"CLIENT_OUTCOME":        "RETAIN_WITH_REASON", "CREDENTIAL": "ERASE",
		},
	}
	material, err := json.Marshal(policy)
	if err != nil {
		t.Fatal(err)
	}
	envelope, err := json.Marshal(privacy.SignedDeletionPolicy{
		Policy: policy, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(priv, material)),
	})
	if err != nil {
		t.Fatal(err)
	}
	return envelope, pub, policy.Version
}

func createDeletionOwner(t *testing.T, db *Checker) string {
	t.Helper()
	id, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.db.ExecContext(context.Background(), "INSERT INTO identities(id) VALUES($1::uuid)", id); err != nil {
		t.Fatal(err)
	}
	return id
}

func TestR5CanonicalDeletionTransactionAndVerifiedTerminalRevocation(t *testing.T) {
	url := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PostgreSQL deletion proof URL not configured")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner := createDeletionOwner(t, db)
	foreign := createDeletionOwner(t, db)
	pairID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	deviceID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	code, proof, cookie := strings.Repeat("1", 64), strings.Repeat("2", 64), strings.Repeat("3", 64)
	if err = db.CreateAccountDevicePair(pairID, code, proof, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if ok, e := db.ApproveAccountDevicePair(code, owner); e != nil || !ok {
		t.Fatalf("approve pairing: %v %v", ok, e)
	}
	if err = db.RegisterAccountPairedSession(deviceID, owner, cookie, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	peer, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer peer.Close()
	foreignDevice, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	foreignCookie := strings.Repeat("4", 64)
	if err = peer.RegisterAccountPairedSession(foreignDevice, foreign, foreignCookie, time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO client_personal_preferences
		(identity_id,display_name) VALUES ($1::uuid,'Секретное имя'),($2::uuid,'Чужой профиль')`, owner, foreign); err != nil {
		t.Fatal(err)
	}
	installationID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO client_installations
		(id, identity_id, platform, push_endpoint, state, updated_at)
		VALUES($1::uuid,$2::uuid,'IOS','https://push.example/device-secret','ACTIVE',now())`,
		installationID, owner); err != nil {
		t.Fatal(err)
	}
	intentID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	_, err = db.db.ExecContext(ctx, `INSERT INTO help_intents
		(id,identity_id,free_text,topics,goals,context)
		VALUES($1::uuid,$2::uuid,'личная информация',ARRAY['sleep'],ARRAY['goal'],'{"private":"sensitive"}'::jsonb)`, intentID, owner)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.SubmitAccountDeletionRequest(ctx, owner, "WEB"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ReadAccountDeletionRequest(ctx, foreign); !errors.Is(err, sql.ErrNoRows) {
		t.Fatalf("foreign identity accessed deletion request: %v", err)
	}
	if _, err = db.ReconfirmAccountDeletionRequest(ctx, owner, "session:"+strings.Repeat("c", 48), time.Now()); err != nil {
		t.Fatal(err)
	}
	signed, pub, version := deletionTestPolicy(t, nil, true)
	bad, _, _ := deletionTestPolicy(t, nil, true)
	if _, err = db.AdvanceApprovedDeletion(ctx, bad, pub, version); err == nil {
		t.Fatal("foreign policy signature authorized erasure")
	}
	var before string
	if err = db.db.QueryRowContext(ctx, "SELECT display_name FROM client_personal_preferences WHERE identity_id=$1::uuid", owner).Scan(&before); err != nil || before != "Секретное имя" {
		t.Fatal("invalid policy already changed private data")
	}
	raceDevice, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	raceCookie := strings.Repeat("8", 64)
	start := make(chan struct{})
	registered := make(chan error, 1)
	go func() {
		<-start
		registered <- peer.RegisterAccountPairedSession(raceDevice, owner, raceCookie, time.Now().Add(time.Hour))
	}()
	close(start)
	ok, err := db.AdvanceApprovedDeletion(ctx, signed, pub, version)
	// Either admission wins before erasure and is revoked, or it is denied
	// after erasure; neither ordering can leave an active credential.
	<-registered
	if active, e := peer.AccountPairedSessionActive(owner, raceCookie); e != nil || active {
		t.Fatalf("concurrent admission survived deletion: %v %v", active, e)
	}
	if err != nil || !ok {
		t.Fatalf("approved local transaction failed: %v moved=%v", err, ok)
	}
	if active, e := peer.AccountPairedSessionActive(owner, cookie); e != nil || active {
		t.Fatalf("paired credential survived erasure: %v %v", active, e)
	}
	if active, e := peer.AccountPairedSessionActive(foreign, foreignCookie); e != nil || !active {
		t.Fatalf("foreign credential changed: %v %v", active, e)
	}
	if actor, claimed, e := peer.ClaimAccountDevicePair(pairID, proof); e != nil || claimed || actor != "" {
		t.Fatalf("deleted pairing remained claimable: %q %v %v", actor, claimed, e)
	}
	lateDevice, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if e := peer.RegisterAccountPairedSession(lateDevice, owner, strings.Repeat("5", 64), time.Now().Add(time.Hour)); e == nil {
		t.Fatal("new paired session admitted after local erasure")
	}
	latePair, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	lateCode := strings.Repeat("6", 64)
	if err = peer.CreateAccountDevicePair(latePair, lateCode, strings.Repeat("7", 64), time.Now().Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	if approved, e := peer.ApproveAccountDevicePair(lateCode, owner); e != nil || approved {
		t.Fatalf("deleted owner approved pairing: %v %v", approved, e)
	}
	var count int
	if err = db.db.QueryRowContext(ctx, "SELECT count(*) FROM client_personal_preferences WHERE identity_id=$1::uuid", owner).Scan(&count); err != nil || count != 0 {
		t.Fatalf("personal preferences not erased count=%d err=%v", count, err)
	}
	if err = db.db.QueryRowContext(ctx, "SELECT count(*) FROM client_personal_preferences WHERE identity_id=$1::uuid", foreign).Scan(&count); err != nil || count != 1 {
		t.Fatalf("foreign preferences mutated count=%d err=%v", count, err)
	}
	var pushState string
	var pushEndpoint sql.NullString
	if err = db.db.QueryRowContext(ctx, `SELECT state,push_endpoint FROM client_installations
		WHERE id=$1::uuid`, installationID).Scan(&pushState, &pushEndpoint); err != nil ||
		pushState != "REVOKED" || pushEndpoint.Valid {
		t.Fatalf("push credential survived erasure: state=%s endpoint=%v err=%v", pushState, pushEndpoint, err)
	}
	// A help request without canonical downstream references is physically
	// removed, not merely anonymized or unlinked from the identity.
	if err = db.db.QueryRowContext(ctx, "SELECT count(*) FROM help_intents WHERE id=$1::uuid", intentID).Scan(&count); err != nil || count != 0 {
		t.Fatalf("unreferenced personal request must be physically erased: count=%d err=%v", count, err)
	}
	if err = db.db.QueryRowContext(ctx, "SELECT count(*) FROM help_intents WHERE identity_id=$1::uuid", owner).Scan(&count); err != nil || count != 0 {
		t.Fatalf("owned help intents survived local erasure: count=%d err=%v", count, err)
	}
	if revoked, err := db.ClientIdentityDeleted(ctx, owner); err != nil || !revoked {
		t.Fatal("normal client session retained access after local erasure")
	}
	if revoked, err := db.ClientIdentityDeleted(ctx, foreign); err != nil || revoked {
		t.Fatal("local erasure revoked unrelated identity")
	}
	// A late internal write must not turn a stale local receipt into a
	// misleading completed deletion status. The terminal gate rechecks
	// owner-linked personal records before revoking the identity.
	lateIntentID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO help_intents
		(id,identity_id,free_text) VALUES($1::uuid,$2::uuid,'late personal request')`, lateIntentID, owner); err != nil {
		t.Fatal(err)
	}
	if done, err := db.FinalizeVerifiedDeletion(ctx); err == nil || done {
		t.Fatalf("terminal deletion accepted leftover personal request: done=%v err=%v", done, err)
	}
	if _, err = db.db.ExecContext(ctx, `UPDATE help_intents
		SET identity_id=NULL,free_text='[удалено по запросу владельца]',
		    topics=ARRAY[]::text[],goals=ARRAY[]::text[],context='{}'::jsonb
		WHERE id=$1::uuid AND identity_id=$2::uuid`, lateIntentID, owner); err != nil {
		t.Fatal(err)
	}
	done, err := db.FinalizeVerifiedDeletion(ctx)
	if err != nil || !done {
		t.Fatalf("approved terminal transition failed: %v done=%v", err, done)
	}
	if revoked, err := db.ClientIdentityDeleted(ctx, owner); err != nil || !revoked {
		t.Fatal("terminal account retained old signed session access")
	}
	if revoked, err := db.ClientIdentityDeleted(ctx, foreign); err != nil || revoked {
		t.Fatal("another identity was revoked")
	}
	receipt, err := db.ReadAccountDeletionRequest(ctx, owner)
	if err != nil || receipt.State != "PARTIALLY_RETAINED_WITH_REASON" ||
		receipt.CompletedAt == nil || receipt.RetainedReason == "" ||
		receipt.PendingProviders != 0 {
		t.Fatalf("final receipt is misleading or incomplete: %#v %v", receipt, err)
	}
	if moved, err := db.AdvanceApprovedDeletion(ctx, signed, pub, version); err != nil || moved {
		t.Fatalf("completed request reprocessed: moved=%v err=%v", moved, err)
	}
}

func TestR5ProviderErasureRetrySignedProofAndRestartRecovery(t *testing.T) {
	url := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PostgreSQL deletion proof URL not configured")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	owner := createDeletionOwner(t, db)
	if _, err = db.SubmitAccountDeletionRequest(ctx, owner, "ANDROID"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ReconfirmAccountDeletionRequest(ctx, owner, "session:"+strings.Repeat("d", 48), time.Now()); err != nil {
		t.Fatal(err)
	}
	policy, policyKey, version := deletionTestPolicy(t, []string{"provider-ci"}, false)
	moved, err := db.AdvanceApprovedDeletion(ctx, policy, policyKey, version)
	if err != nil || !moved {
		t.Fatalf("failed to enqueue provider job: %v", err)
	}
	// Local erasure and the pending provider job are a single transaction.
	// Once it commits, no ordinary session may repopulate private records,
	// even if the provider is offline or the worker restarts.
	if revoked, err := db.ClientIdentityDeleted(ctx, owner); err != nil || !revoked {
		t.Fatalf("pending provider erasure left owner session active: revoked=%v err=%v", revoked, err)
	}
	pending, err := db.ReadAccountDeletionRequest(ctx, owner)
	if err != nil || pending.State != "PROVIDER_ERASURE_PENDING" || pending.PendingProviders == 0 {
		t.Fatalf("pending deletion receipt not readable after session revocation: %#v err=%v", pending, err)
	}
	job, err := db.ClaimProviderErasure(ctx)
	if err != nil || job == nil || job.IdentityID != owner {
		t.Fatalf("claimed wrong job: %#v %v", job, err)
	}
	if err = db.FailProviderErasure(ctx, *job, "HTTP_UNAVAILABLE"); err != nil {
		t.Fatal(err)
	}
	if err = db.Close(); err != nil {
		t.Fatal(err)
	}
	reopened, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer reopened.Close()
	_, err = reopened.db.ExecContext(ctx, `UPDATE deletion_provider_dispatch
		SET next_attempt_at=now()-interval '1 second'
		WHERE request_id=$1::uuid AND provider_ref=$2`, job.RequestID, job.ProviderRef)
	if err != nil {
		t.Fatal(err)
	}
	retried, err := reopened.ClaimProviderErasure(ctx)
	if err != nil || retried == nil || retried.Attempt <= job.Attempt {
		t.Fatalf("lost leased provider delivery after process restart: %#v %v", retried, err)
	}
	if done, err := reopened.FinalizeVerifiedDeletion(ctx); err != nil || done {
		t.Fatal("terminal deletion succeeded before external erasure proof")
	}
	providerPub, providerPriv, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	proof := privacy.ProviderErasureAttestation{
		RequestID: retried.RequestID, ProviderRef: retried.ProviderRef,
		IdentityID: owner, EvidenceRef: "provider-ci/verified/receipt",
		Erased: true, ErasedAt: time.Now().UTC(),
	}
	material, err := json.Marshal(proof)
	if err != nil {
		t.Fatal(err)
	}
	signed, err := json.Marshal(privacy.SignedProviderErasureAttestation{
		Attestation: proof, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(providerPriv, material)),
	})
	if err != nil {
		t.Fatal(err)
	}
	wrong, _, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	if err = reopened.SaveProviderErasure(ctx, *retried, signed, wrong); err == nil {
		t.Fatal("untrusted external provider signature accepted")
	}
	if err = reopened.SaveProviderErasure(ctx, *job, signed, providerPub); err == nil {
		t.Fatal("superseded provider worker committed a signed receipt")
	}
	var staleReceiptCount int
	if err = reopened.db.QueryRowContext(ctx, `SELECT count(*) FROM deletion_provider_verified_receipts
		WHERE request_id=$1::uuid AND provider_ref=$2`,
		retried.RequestID, retried.ProviderRef).Scan(&staleReceiptCount); err != nil || staleReceiptCount != 0 {
		t.Fatalf("stale provider worker persisted a receipt: count=%d err=%v", staleReceiptCount, err)
	}
	// A valid signature must not override a lease that has timed out.
	if _, err = reopened.db.ExecContext(ctx, `UPDATE deletion_provider_dispatch
		SET lease_until=now()-interval '1 second'
		WHERE request_id=$1::uuid AND provider_ref=$2`,
		retried.RequestID, retried.ProviderRef); err != nil {
		t.Fatal(err)
	}
	if err = reopened.SaveProviderErasure(ctx, *retried, signed, providerPub); err == nil {
		t.Fatal("expired provider lease accepted a signed receipt")
	}
	if err = reopened.FailProviderErasure(ctx, *retried, "HTTP_UNAVAILABLE"); err != nil {
		t.Fatal(err)
	}
	var expiredLeaseStillRecorded bool
	if err = reopened.db.QueryRowContext(ctx, `SELECT lease_until IS NOT NULL
		FROM deletion_provider_dispatch WHERE request_id=$1::uuid AND provider_ref=$2`,
		retried.RequestID, retried.ProviderRef).Scan(&expiredLeaseStillRecorded); err != nil || !expiredLeaseStillRecorded {
		t.Fatalf("expired worker cleared the lease without owning it: present=%v err=%v", expiredLeaseStillRecorded, err)
	}
	reclaimed, err := reopened.ClaimProviderErasure(ctx)
	if err != nil || reclaimed == nil || reclaimed.Attempt <= retried.Attempt {
		t.Fatalf("expired provider job could not be safely reclaimed: %#v %v", reclaimed, err)
	}
	if err = reopened.SaveProviderErasure(ctx, *reclaimed, signed, providerPub); err != nil {
		t.Fatal(err)
	}
	if done, err := reopened.FinalizeVerifiedDeletion(ctx); err != nil || !done {
		t.Fatalf("verified external erasure not finalized: done=%v err=%v", done, err)
	}
	if deleted, err := reopened.ClientIdentityDeleted(ctx, owner); err != nil || !deleted {
		t.Fatal("provider-proven terminal deletion failed to revoke client sessions")
	}
}

func TestR5UnreferencedSpecialistProfileErasure(t *testing.T) {
	url := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PostgreSQL deletion proof URL not configured")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner := createDeletionOwner(t, db)
	other := createDeletionOwner(t, db)
	for _, identity := range []string{owner, other} {
		id, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := db.db.ExecContext(ctx, `INSERT INTO specialist_profiles
			(id,identity_id,display_name,profession_code) VALUES($1::uuid,$2::uuid,'Private name','PSYCHOLOGIST')`, id, identity); err != nil {
			t.Fatal(err)
		}
		if _, err := db.db.ExecContext(ctx, `INSERT INTO specialist_public_details(specialist_id,about) VALUES($1::uuid,'Private biography')`, id); err != nil {
			t.Fatal(err)
		}
	}
	if _, err := db.SubmitAccountDeletionRequest(ctx, owner, "WEB"); err != nil {
		t.Fatal(err)
	}
	if _, err := db.ReconfirmAccountDeletionRequest(ctx, owner, "session:"+strings.Repeat("c", 48), time.Now()); err != nil {
		t.Fatal(err)
	}
	signed, pub, version := deletionTestPolicy(t, nil, true)
	if moved, err := db.AdvanceApprovedDeletion(ctx, signed, pub, version); err != nil || !moved {
		t.Fatalf("specialist erasure: moved=%v err=%v", moved, err)
	}
	var ownCount, otherCount int
	if err := db.db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE identity_id=$1::uuid),
		count(*) FILTER(WHERE identity_id=$2::uuid) FROM specialist_profiles`, owner, other).Scan(&ownCount, &otherCount); err != nil || ownCount != 0 || otherCount != 1 {
		t.Fatalf("specialist profile isolation: owner=%d other=%d err=%v", ownCount, otherCount, err)
	}
	if done, err := db.FinalizeVerifiedDeletion(ctx); err != nil || !done {
		t.Fatalf("specialist terminal erasure: done=%v err=%v", done, err)
	}
}

func TestR5ReferencedSpecialistErasurePreservesQualificationHistory(t *testing.T) {
	url := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PostgreSQL deletion proof URL not configured")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner := createDeletionOwner(t, db)
	other := createDeletionOwner(t, db)
	profile, err := db.UpsertProfile(owner, "Private specialist", "PSYCHOLOGIST")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.UpsertProfile(other, "Other specialist", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.DeclareCapability(owner, "anxiety"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO specialist_public_details(specialist_id,about) VALUES($1::uuid,'Private biography')`, profile.ID); err != nil {
		t.Fatal(err)
	}
	evidenceID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO specialist_evidence(id,specialist_id,topic_id,kind,evidence_ref)
		VALUES($1::uuid,$2::uuid,'anxiety','DIPLOMA','private-document-reference')`, evidenceID, profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO specialist_evidence_documents(evidence_id,media_type,payload)
		VALUES($1::uuid,'application/pdf',$2)`, evidenceID, []byte("%PDF-1.4 fixture")); err != nil {
		t.Fatal(err)
	}
	evaluationID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO qualification_evaluations
		(id,specialist_id,topic_id,jurisdiction,service_format,age_group,decision,policy_version,reason_codes,evidence_refs,
		capability_evidence_state,capability_verification_state,evaluated_at)
		VALUES($1::uuid,$2::uuid,'anxiety','CI','ONLINE','ADULT','MANUAL_REVIEW','qualification-v1',
		ARRAY['TEST'],ARRAY['private-document-reference'],'SELF_DECLARED','NOT_APPLICABLE',now())`, evaluationID, profile.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = db.SubmitAccountDeletionRequest(ctx, owner, "WEB"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ReconfirmAccountDeletionRequest(ctx, owner, "session:"+strings.Repeat("c", 48), time.Now()); err != nil {
		t.Fatal(err)
	}
	if _, err = db.UpsertProfile(owner, "Recreated specialist", "PSYCHOLOGIST"); err == nil {
		t.Fatal("confirmed deletion allowed profile recreation")
	}
	signed, pub, version := deletionTestPolicy(t, nil, true)
	if moved, err := db.AdvanceApprovedDeletion(ctx, signed, pub, version); err != nil || !moved {
		t.Fatalf("referenced erasure: moved=%v err=%v", moved, err)
	}
	var residue, history, isolated bool
	if err = db.db.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM specialist_profiles WHERE id=$1::uuid)
		OR EXISTS(SELECT 1 FROM specialist_public_details WHERE specialist_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM specialist_capabilities WHERE specialist_id=$1::uuid)
		OR EXISTS(SELECT 1 FROM specialist_evidence WHERE specialist_id=$1::uuid),
		EXISTS(SELECT 1 FROM qualification_evaluations WHERE id=$2::uuid AND specialist_id=$1::uuid
			AND decision='MANUAL_REVIEW' AND cardinality(evidence_refs)=0),
		EXISTS(SELECT 1 FROM specialist_profiles WHERE identity_id=$3::uuid)`,
		profile.ID, evaluationID, other).Scan(&residue, &history, &isolated); err != nil || residue || !history || !isolated {
		t.Fatalf("erasure verification: residue=%v history=%v isolated=%v err=%v", residue, history, isolated, err)
	}
	var attachments int
	if err = db.db.QueryRowContext(ctx, `SELECT count(*) FROM specialist_evidence_documents WHERE evidence_id=$1::uuid`, evidenceID).Scan(&attachments); err != nil || attachments != 0 {
		t.Fatalf("qualification attachment residue: %d %v", attachments, err)
	}
	// The shared terminal predicate must cover live specialist data, not only
	// client preferences and session credentials.
	tx, err := db.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer tx.Rollback()
	lateProfile, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = tx.ExecContext(ctx, `INSERT INTO specialist_profiles
		(id,identity_id,display_name,profession_code)
		VALUES($1::uuid,$2::uuid,'Late profile','PSYCHOLOGIST')`, lateProfile, owner); err != nil {
		t.Fatal(err)
	}
	if residue, err := deletionPersonalResidueTx(ctx, tx, owner); err != nil || !residue {
		t.Fatalf("terminal predicate missed specialist residue: %v %v", residue, err)
	}
	if err = tx.Rollback(); err != nil {
		t.Fatal(err)
	}
	if done, err := db.FinalizeVerifiedDeletion(ctx); err != nil || !done {
		t.Fatalf("referenced terminal erasure: done=%v err=%v", done, err)
	}
}

func TestR5DeletionWithdrawsOrganizationMembershipWithoutDestroyingOrganization(t *testing.T) {
	url := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PostgreSQL deletion proof URL not configured")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner := createDeletionOwner(t, db)
	survivor := createDeletionOwner(t, db)
	org, err := db.CreateOrganization(survivor, "Surviving organization")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO organization_memberships(organization_id,identity_id,status)
		VALUES($1::uuid,$2::uuid,'ACTIVE')`, org.ID, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = db.db.ExecContext(ctx, `INSERT INTO organization_ownerships(organization_id,identity_id,status)
		VALUES($1::uuid,$2::uuid,'ACTIVE')`, org.ID, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = db.SubmitAccountDeletionRequest(ctx, owner, "WEB"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ReconfirmAccountDeletionRequest(ctx, owner, "session:"+strings.Repeat("c", 48), time.Now()); err != nil {
		t.Fatal(err)
	}
	signed, pub, version := deletionTestPolicy(t, nil, true)
	if moved, err := db.AdvanceApprovedDeletion(ctx, signed, pub, version); err != nil || !moved {
		t.Fatalf("organization withdrawal: %v %v", moved, err)
	}
	var membership, ownership string
	if err = db.db.QueryRowContext(ctx, `SELECT m.status,o.status FROM organization_memberships m
		JOIN organization_ownerships o USING(organization_id,identity_id)
		WHERE m.organization_id=$1::uuid AND m.identity_id=$2::uuid`, org.ID, owner).Scan(&membership, &ownership); err != nil || membership != "LEFT" || ownership != "REVOKED" {
		t.Fatalf("authority remained: %s %s %v", membership, ownership, err)
	}
	if _, err = db.Organization(survivor, org.ID); err != nil {
		t.Fatalf("surviving organization lost: %v", err)
	}
	if done, err := db.FinalizeVerifiedDeletion(ctx); err != nil || !done {
		t.Fatalf("terminal deletion: %v %v", done, err)
	}
}

func TestR5DeletionArchivesPersonalOrganizationWithoutDeletingHistory(t *testing.T) {
	url := os.Getenv("APGIC_PERSONAL_TEST_DATABASE_URL")
	if url == "" {
		t.Skip("PostgreSQL deletion proof URL not configured")
	}
	ctx := context.Background()
	db, err := Open(ctx, url)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	owner := createDeletionOwner(t, db)
	org, err := db.CreateOrganization(owner, "Personal practice")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.CreateOrganizationDirection(owner, org.ID, "Consultation", "SERVICE"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.SubmitAccountDeletionRequest(ctx, owner, "WEB"); err != nil {
		t.Fatal(err)
	}
	if _, err = db.ReconfirmAccountDeletionRequest(ctx, owner, "session:"+strings.Repeat("c", 48), time.Now()); err != nil {
		t.Fatal(err)
	}
	signed, pub, version := deletionTestPolicy(t, nil, true)
	if moved, err := db.AdvanceApprovedDeletion(ctx, signed, pub, version); err != nil || !moved {
		t.Fatalf("personal organization deletion: %v %v", moved, err)
	}
	var archived, authority, direction bool
	if err = db.db.QueryRowContext(ctx, `SELECT
		EXISTS(SELECT 1 FROM organizations WHERE id=$1::uuid AND status='ARCHIVED'),
		EXISTS(SELECT 1 FROM organization_ownerships WHERE organization_id=$1::uuid AND identity_id=$2::uuid AND status='REVOKED'),
		EXISTS(SELECT 1 FROM organization_directions WHERE organization_id=$1::uuid AND status='ARCHIVED')`, org.ID, owner).Scan(&archived, &authority, &direction); err != nil || !archived || !authority || !direction {
		t.Fatalf("archive proof: %v %v %v %v", archived, authority, direction, err)
	}
	if done, err := db.FinalizeVerifiedDeletion(ctx); err != nil || !done {
		t.Fatalf("terminal deletion: %v %v", done, err)
	}
}
