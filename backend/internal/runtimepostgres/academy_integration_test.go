package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/rand"
	"database/sql"
	"encoding/base64"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	_ "github.com/jackc/pgx/v5/stdlib"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
)

// TestAcademyVersioningRequiresVerifiedAccess proves the author -> curriculum ->
// publication boundary against actual PostgreSQL and refuses synthetic enrollment.
// Run against the isolated CI migration database, never a production database.
func TestAcademyVersioningRequiresVerifiedAccess(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated Academy database not configured")
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	author, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	foreign, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	product, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range []string{author, foreign} {
		if _, err = db.Exec("INSERT INTO identities(id) VALUES($1::uuid)", id); err != nil {
			t.Fatal(err)
		}
	}
	_, err = db.Exec(`INSERT INTO products(
 id,owner_type,owner_id,commercial_owner_ref,revenue_beneficiary_ref,
 author_refs,name,status,published_at
 )VALUES($1::uuid,'IDENTITY',$2::uuid,$3,$4,ARRAY[$3]::text[],
 'Learning contract','PUBLISHED',now())`,
		product, author, "identity/"+author, "identity/"+author)
	if err != nil {
		t.Fatal(err)
	}
	// The author picker must use the exact same Commerce ownership rule as
	// AcademyCreateCourse, and must never offer an unpublished draft.
	draftProduct, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO products(
 id,owner_type,owner_id,commercial_owner_ref,revenue_beneficiary_ref,
 author_refs,name,status
 ) VALUES($1::uuid,'IDENTITY',$2::uuid,$3,$4,ARRAY[$3]::text[],
 'Unpublished course product','DRAFT')`,
		draftProduct, author, "identity/"+author, "identity/"+author); err != nil {
		t.Fatal(err)
	}
	eligible, err := store.AcademyAuthorProducts(author)
	if err != nil {
		t.Fatal(err)
	}
	foundPublished, foundDraft := false, false
	for _, p := range eligible {
		if p.ID == product && p.Name == "Learning contract" {
			foundPublished = true
		}
		if p.ID == draftProduct {
			foundDraft = true
		}
	}
	if !foundPublished || foundDraft {
		t.Fatalf("author Commerce product picker leaked draft or hid published product: %+v", eligible)
	}
	foreignProducts, err := store.AcademyAuthorProducts(foreign)
	if err != nil {
		t.Fatal(err)
	}
	for _, p := range foreignProducts {
		if p.ID == product || p.ID == draftProduct {
			t.Fatalf("foreign identity discovered another owner's Commerce product: %+v", p)
		}
	}
	if _, err = store.AcademyCreateCourse(foreign, academy.Course{ProductID: product, Title: "Foreign course"}); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("foreign author must not publish other user's product: %v", err)
	}
	created, err := store.AcademyCreateCourse(author, academy.Course{
		ProductID: product, Title: "Canonical learning", Description: "Structured course"})
	if err != nil {
		t.Fatal(err)
	}
	if created.VersionNo != 1 || created.State != "DRAFT" {
		t.Fatalf("bad first version: %+v", created)
	}
	if _, err = store.AcademyNewVersion(author, created.ID); !errors.Is(err, academy.ErrState) {
		t.Fatalf("parallel draft version permitted: %v", err)
	}
	if _, err = store.AcademyPublish(author, created.ID, created.VersionID); !errors.Is(err, academy.ErrState) {
		t.Fatalf("empty version was published: %v", err)
	}
	m, err := store.AcademyAddModule(author, created.ID, created.VersionID,
		academy.Module{Title: "Introduction", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	l, err := store.AcademyAddLesson(author, created.ID, created.VersionID, m.ID,
		academy.Lesson{Title: "Start here", Kind: academy.Reading, Ordinal: 1, Body: "Learning evidence matters."})
	if err != nil {
		t.Fatal(err)
	}
	// Draft-only scheduling uses the same author and immutable version owner.
	releaseAt := time.Now().UTC().Add(time.Hour)
	if err = store.AcademySetLessonSchedule(foreign, l.ID, &releaseAt, nil); !errors.Is(err, academy.ErrNotFound) {
		t.Fatalf("foreign author changed lesson schedule: %v", err)
	}
	if err = store.AcademySetLessonSchedule(author, l.ID, &releaseAt, nil); err != nil {
		t.Fatalf("draft author could not schedule lesson: %v", err)
	}
	_, err = store.AcademyAddLesson(foreign, created.ID, created.VersionID, m.ID,
		academy.Lesson{Title: "Hijack", Kind: academy.Reading, Ordinal: 2, Body: "attack"})
	if !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("foreign author modified draft: %v", err)
	}
	if _, err = store.AcademyPublish(author, created.ID, created.VersionID); !errors.Is(err, academy.ErrState) {
		t.Fatalf("published without author ownership declaration: %v", err)
	}
	if _, err = store.AcademyDeclareOriginalRights(foreign, created.ID, created.VersionID, "original/unauthorized-author"); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("foreign author attested a course: %v", err)
	}
	original, err := store.AcademyDeclareOriginalRights(author, created.ID, created.VersionID, "original/training-materials-created-by-author")
	if err != nil || len(original.CurriculumSHA256) != 64 {
		t.Fatalf("failed to attest original curriculum: %+v %v", original, err)
	}
	replayed, err := store.AcademyDeclareOriginalRights(author, created.ID, created.VersionID, "original/another-replayed-source")
	if err != nil || replayed.ID != original.ID || replayed.ProvenanceRef != original.ProvenanceRef {
		t.Fatalf("replay changed immutable original rights evidence: old=%+v replay=%+v err=%v", original, replayed, err)
	}
	var declarations int
	if err = db.QueryRow("SELECT count(*) FROM academy_original_rights WHERE version_id=$1::uuid", created.VersionID).Scan(&declarations); err != nil || declarations != 1 {
		t.Fatalf("duplicate author declaration was persisted: count=%d err=%v", declarations, err)
	}
	// Privileged direct SQL still cannot fabricate authorship or rewrite the
	// immutable provenance after the original learner's course is published.
	forgedID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.Exec(`INSERT INTO academy_original_rights
 (id,version_id,author_id,rights_basis,provenance_ref,policy_version,curriculum_sha256)
 VALUES($1::uuid,$2::uuid,$3::uuid,'ORIGINAL_AUTHOR_DECLARATION',
 'forged/third-party-copyright','academy-original-rights-v1',$4)`,
		forgedID, created.VersionID, foreign, original.CurriculumSHA256); err == nil {
		t.Fatal("direct SQL forged foreign author's rights to copyrighted curriculum")
	}
	if _, err = db.Exec("UPDATE academy_original_rights SET provenance_ref='forged/rewrite' WHERE id=$1::uuid", original.ID); err == nil {
		t.Fatal("original author attestation was rewritten")
	}
	if _, err = db.Exec("DELETE FROM academy_original_rights WHERE id=$1::uuid", original.ID); err == nil {
		t.Fatal("original author attestation was deleted")
	}
	if _, err = db.Exec("UPDATE academy_modules SET title='Changed after declaration' WHERE id=$1::uuid", m.ID); err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyPublish(author, created.ID, created.VersionID); !errors.Is(err, academy.ErrState) {
		t.Fatalf("publication ignored changed curriculum after author declaration: %v", err)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, created.ID, created.VersionID, "original/updated-materials-created-by-author"); err != nil {
		t.Fatalf("updated curriculum declaration failed: %v", err)
	}
	published, err := store.AcademyPublish(author, created.ID, created.VersionID)
	if err != nil {
		t.Fatal(err)
	}
	if published.State != "PUBLISHED" {
		t.Fatalf("missing publication: %+v", published)
	}
	if _, err = store.AcademyDeclareOriginalRights(author, created.ID, created.VersionID, "original/post-publication-retcon"); !errors.Is(err, academy.ErrState) {
		t.Fatalf("accepted a new rights declaration after immutable publication: %v", err)
	}
	_, err = store.AcademyAddLesson(author, created.ID, created.VersionID, m.ID,
		academy.Lesson{Title: "Retcon", Kind: academy.Reading, Ordinal: 2, Body: "rewrite"})
	if !errors.Is(err, academy.ErrState) {
		t.Fatalf("published lesson changed: %v", err)
	}
	if err = store.AcademySetLessonSchedule(author, l.ID, &releaseAt, nil); !errors.Is(err, academy.ErrState) {
		t.Fatalf("published lesson schedule could be changed: %v", err)
	}
	if _, err = db.Exec("UPDATE academy_lesson_schedules SET release_at=now() WHERE lesson_id=$1::uuid", l.ID); err == nil {
		t.Fatal("direct SQL changed published schedule")
	}
	if _, err = db.Exec("UPDATE academy_lessons SET body='tampered' WHERE id=$1::uuid", l.ID); err == nil {
		t.Fatal("direct SQL changed immutable published lesson")
	}
	// Unpaid course must not appear as purchasable access to any identity.
	unpaid, err := store.AcademyMyCourseAccess(foreign)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range unpaid {
		if id == created.ID {
			t.Fatal("unverified course appeared as purchased access")
		}
	}
	if _, err = store.AcademyEnroll(author, created.ID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("enrollment without provider verified entitlement accepted: %v", err)
	}
	if _, err = store.AcademyEnroll(foreign, created.ID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("foreign enrollment without payment accepted: %v", err)
	}
	var count int
	if err = db.QueryRow("SELECT count(*) FROM academy_enrollments WHERE version_id=$1::uuid", created.VersionID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 0 {
		t.Fatalf("unverified payment created %d enrollments", count)
	}
	second, err := store.AcademyNewVersion(author, created.ID)
	if err != nil {
		t.Fatal(err)
	}
	if second.VersionNo != 2 || second.VersionID == created.VersionID {
		t.Fatalf("version did not advance: %+v", second)
	}

	// SQL privilege-level regression: neither UPDATE/DELETE nor moving records
	// into a fresh draft may rewrite the original published learning evidence.
	for _, mutation := range []struct {
		label, statement string
		args             []any
	}{
		{"delete published module", "DELETE FROM academy_modules WHERE id=$1::uuid", []any{m.ID}},
		{"delete published lesson", "DELETE FROM academy_lessons WHERE id=$1::uuid", []any{l.ID}},
		{"move published module to draft", "UPDATE academy_modules SET version_id=$2::uuid WHERE id=$1::uuid", []any{m.ID, second.VersionID}},
		{"retitle published snapshot", "UPDATE academy_course_versions SET title_snapshot='Tampered Certificate' WHERE id=$1::uuid", []any{created.VersionID}},
		{"rewrite published rubric", "UPDATE academy_course_versions SET completion_policy_version='forged-v9' WHERE id=$1::uuid", []any{created.VersionID}},
	} {
		if _, err = db.Exec(mutation.statement, mutation.args...); err == nil {
			t.Fatalf("direct SQL illegally modified published evidence: %s", mutation.label)
		}
	}
	// The credential verifier must not depend on mutable marketing copy.
	var historicalTitle string
	if err = db.QueryRow("SELECT title_snapshot FROM academy_course_versions WHERE id=$1::uuid", created.VersionID).Scan(&historicalTitle); err != nil {
		t.Fatal(err)
	}
	if historicalTitle != "Canonical learning" {
		t.Fatalf("published title snapshot changed: %s", historicalTitle)
	}
	if _, err = db.Exec("UPDATE academy_courses SET title='Marketing title' WHERE id=$1::uuid", created.ID); err != nil {
		t.Fatal(err)
	}
	if err = db.QueryRow("SELECT title_snapshot FROM academy_course_versions WHERE id=$1::uuid", created.VersionID).Scan(&historicalTitle); err != nil {
		t.Fatal(err)
	}
	if historicalTitle != "Canonical learning" {
		t.Fatalf("updated course marketing title rewrote original version: %s", historicalTitle)
	}

	var oldText string
	if err = db.QueryRow("SELECT body FROM academy_lessons WHERE id=$1::uuid", l.ID).Scan(&oldText); err != nil {
		t.Fatal(err)
	}
	if oldText != "Learning evidence matters." {
		t.Fatalf("completed lesson history changed: %q", oldText)
	}
	var outboxCount int
	if err = db.QueryRow("SELECT count(*) FROM outbox_events WHERE aggregate_ref='academy/course/'||$1", created.ID).Scan(&outboxCount); err != nil {
		t.Fatal(err)
	}
	if outboxCount < 3 {
		t.Fatalf("durable author events missing: %d", outboxCount)
	}
	var brokenOrdering int
	if err = db.QueryRow(`SELECT count(*) FROM (
  SELECT aggregate_ref,aggregate_version,count(*) AS duplicates
  FROM outbox_events WHERE producer='apgic-academy'
  GROUP BY aggregate_ref,aggregate_version
  HAVING aggregate_version IS NULL OR aggregate_version < 1 OR count(*) > 1
 ) invalid_events`).Scan(&brokenOrdering); err != nil {
		t.Fatal(err)
	}
	if brokenOrdering != 0 {
		t.Fatalf("Academy emitted %d unordered or duplicate-version durable event groups", brokenOrdering)
	}
}

// TestAcademyStoreVerifiedPaidJourneySurvivesRestart exercises the full
// persisted learner journey against a store transaction that was verified by
// the existing canonical PAYMENT_EFFECT -> LEDGER -> STORE_VERIFICATION gates.
// The preceding ci_r2_mobile_store_invariants.sql supplies a synthetic,
// provider-verified CI transaction. It is not evidence of a live payment.
func TestAcademyStoreVerifiedPaidJourneySurvivesRestart(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated PostgreSQL Academy journey database not configured")
	}
	// This is a synthetic CI certification fixture, never a production release
	// admission. Production has no certificate until live provider acceptance.
	sourceSHA := strings.Repeat("c", 40)
	t.Setenv("APGIC_ACADEMY_VIDEO_PUBLISH_ENABLED", "true")
	t.Setenv("APGIC_COMMIT_SHA", sourceSHA)
	const author = "00000000-0000-0000-0000-00000000b001"
	const learner = "00000000-0000-0000-0000-00000000b003"
	const product = "00000000-0000-0000-0000-00000000af03"
	const paidEntitlement = "00000000-0000-0000-0000-00000000a902"
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	var commercialScopeActive bool
	if err := store.db.QueryRowContext(ctx, `SELECT apgic_product_scope_active($1::uuid)`, product).Scan(&commercialScopeActive); err != nil || commercialScopeActive {
		t.Fatalf("archived direction must not accept new commerce: active=%v err=%v", commercialScopeActive, err)
	}
	// The existing verified learner purchase still requires course fulfillment.
	course, err := store.AcademyCreateCourse(author, academy.Course{ProductID: product, Title: "Verified paid course", Description: "Commercial learning journey"})
	if err != nil {
		t.Fatalf("author cannot create the store-bound course: %v", err)
	}
	// The same Commerce order used for a verified course purchase still has a
	// legacy Booking reference. It must never enter the consultation-only
	// Finance settlement/payout worker, even via a direct SettleOrder call.
	// Academy author income requires independent Finance reconciliation.
	const courseOrderID = "00000000-0000-0000-0000-00000000a501"
	// A direct SQL writer must not bypass the Go Finance guard. The new
	// PostgreSQL trigger runs before the consultation settlement guard and
	// foreign-key checks, even if an external worker uses raw SQL.
	_, directErr := store.db.ExecContext(ctx, `INSERT INTO finance_settlement_instructions (
	 id,idempotency_key,order_id,commission_snapshot_id,payment_attempt_id,
	 capture_payment_effect_id,capture_ledger_entry_id,provider_config_id,
	 provider_profile_id,execution_owner,consultation_session_id,
	 completion_evidence_ref,currency,total_amount_minor,beneficiary_ref,
	 beneficiary_amount_minor,platform_fee_recipient_ref,platform_fee_minor,created_at
	) VALUES (
	 '00000000-0000-0000-0000-00000000a999','academy-sql-settlement-denied',$1::uuid,
	 '00000000-0000-0000-0000-00000000a999','00000000-0000-0000-0000-00000000a999',
	 '00000000-0000-0000-0000-00000000a999','00000000-0000-0000-0000-00000000a999',
	 '00000000-0000-0000-0000-00000000a999','00000000-0000-0000-0000-00000000a999',
	 'EXTERNAL_PROVIDER','00000000-0000-0000-0000-00000000a999',
	 'academy-must-not-settle','RUB',10000,'identity/academy-author',10000,
	 'platform/none',0,now()
	)`, courseOrderID)
	if directErr == nil || !strings.Contains(directErr.Error(), "academy order cannot use consultation settlement") {
		t.Fatalf("direct SQL bypassed Academy Finance boundary or failed for another reason: %v", directErr)
	}
	if outcome, err := store.SettleOrder(ctx, courseOrderID); !errors.Is(err, ErrFinanceAcademySettlementBlocked) ||
		outcome.Status != "" || outcome.SettlementInstructionID != "" {
		t.Fatalf("academy order entered consultation settlement: %+v %v", outcome, err)
	}
	var settlementCount int
	if err := store.db.QueryRowContext(ctx,
		"SELECT count(*) FROM finance_settlement_instructions WHERE order_id=$1::uuid", courseOrderID).
		Scan(&settlementCount); err != nil || settlementCount != 0 {
		t.Fatalf("academy settlement side effect: count=%d err=%v", settlementCount, err)
	}
	// The candidate scan must also exclude the Academy product before any
	// future consultation lifecycle event could accidentally make it eligible.
	candidates, err := store.db.QueryContext(ctx, financeCandidateSQL, 1000)
	if err != nil {
		t.Fatal(err)
	}
	for candidates.Next() {
		var orderID string
		if err := candidates.Scan(&orderID); err != nil {
			candidates.Close()
			t.Fatal(err)
		}
		if orderID == courseOrderID {
			candidates.Close()
			t.Fatal("Academy sale leaked into consultation settlement batch")
		}
	}
	if err := candidates.Err(); err != nil {
		candidates.Close()
		t.Fatal(err)
	}
	candidates.Close()
	module, err := store.AcademyAddModule(author, course.ID, course.VersionID, academy.Module{Title: "Module A", Ordinal: 1})
	if err != nil {
		t.Fatal(err)
	}
	reading, err := store.AcademyAddLesson(author, course.ID, course.VersionID, module.ID, academy.Lesson{
		Title: "Persisting progress", Kind: academy.Reading, Ordinal: 1, Body: "Knowledge persists after a restart.",
	})
	if err != nil {
		t.Fatal(err)
	}
	assessment, err := store.AcademyAddLesson(author, course.ID, course.VersionID, module.ID, academy.Lesson{
		Title: "Checked understanding", Kind: academy.Assessment, Ordinal: 2, PassingScore: 70, RubricVersion: "rubric-pay-v1",
	})
	if err != nil {
		t.Fatal(err)
	}
	video, err := store.AcademyAddLesson(author, course.ID, course.VersionID, module.ID, academy.Lesson{
		Title: "Protected video", Kind: academy.Video, Ordinal: 3,
	})
	if err != nil {
		t.Fatal(err)
	}
	// The test imports synthetic metadata under a fresh OAuth generation. It
	// exercises database binding only; no real Yandex token or CDN is used.
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_cloud_connections(
 author_id,provider,encrypted_access_token
) VALUES($1::uuid,'YANDEX_DISK',repeat('x',64))
ON CONFLICT(author_id,provider) DO UPDATE SET
 encrypted_access_token=EXCLUDED.encrypted_access_token,generation=gen_random_uuid()`, author); err != nil {
		t.Fatal(err)
	}
	var mediaGeneration string
	if err = store.db.QueryRowContext(ctx, `SELECT generation::text FROM academy_cloud_connections
 WHERE author_id=$1::uuid AND provider='YANDEX_DISK'`, author).Scan(&mediaGeneration); err != nil {
		t.Fatal(err)
	}
	const videoDigest = "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	mediaItems, err := store.academyImportCloudMediaWithGeneration(author, []AcademyCloudMedia{{
		Provider: "YANDEX_DISK", ProviderFileRef: "disk:/ci-r8-protected-video.mp4",
		Title: "CI protected video", ResourceID: "ci-r8-protected-video-resource",
		SHA256: videoDigest, FileSize: 1024,
	}}, mediaGeneration)
	if err != nil || len(mediaItems) != 1 {
		t.Fatalf("synthetic author media import failed: %+v %v", mediaItems, err)
	}
	if err = store.AcademyAssignCloudMedia(author, course.ID, course.VersionID, []AcademyMediaAssignment{{
		LessonID: video.ID, MediaID: mediaItems[0].ID, Ordinal: 1,
	}}); err != nil {
		t.Fatalf("author could not assign the verified video: %v", err)
	}
	providerInstanceID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO connector_instances(
 id,capability_class,provider_kind,status,config_ref
) VALUES($1::uuid,'CDN_PROVIDER','test-cdn','ACTIVE',$2)`,
		providerInstanceID, "ci/r8/cdn/"+providerInstanceID); err != nil {
		t.Fatal(err)
	}
	// A paid lesson's immutable draft schedule and assessment cutoff must
	// survive publication and agree with both learner readback and writes.
	released := time.Now().UTC().Add(-time.Hour)
	closesAt := time.Now().UTC().Add(2 * time.Hour)
	if err = store.AcademySetLessonSchedule(author, reading.ID, &released, &closesAt); err != nil {
		t.Fatalf("author could not schedule paid reading: %v", err)
	}
	if err = store.AcademySetLessonSchedule(author, assessment.ID, &released, &closesAt); err != nil {
		t.Fatalf("author could not schedule paid assessment: %v", err)
	}
	if err = store.AcademySetAssessmentLimits(author, assessment.ID, 1, &closesAt); err != nil {
		t.Fatalf("author could not set paid assessment deadline: %v", err)
	}
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); !errors.Is(err, academy.ErrState) {
		t.Fatalf("paid course published without provider certification: %v", err)
	}
	providerKeyID := "ci-ed25519-v1"
	certifiedAt := time.Now().UTC()
	stepUpAt := certifiedAt.Add(-time.Minute)
	acceptanceSHA := strings.Repeat("b", 64)
	acceptanceRef := "ci/r8/synthetic-video-acceptance"
	auditState := `{"decision":"ALLOW","risk":"HIGH_RISK","action":"academy.video.provider.certify","contract_version":"cdn-playback-v2","provider_instance_id":"` + providerInstanceID + `","provider_kind":"test-cdn","key_id":"` + providerKeyID + `","acceptance_sha256":"` + acceptanceSHA + `","acceptance_ref":"` + acceptanceRef + `","tested_source_sha":"` + sourceSHA + `"}`

	// A plausible evidence reference is not an authorization decision. Prove
	// that a non-authorization audit cannot certify the provider instance.
	invalidAuditID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at
) VALUES($1::uuid,$2,'manual.note','academy.video.provider.certify',$3,$4::jsonb,$5,'r8-provider-cert-v1',$6)`,
		invalidAuditID, author, "connector/"+providerInstanceID, auditState,
		"CI negative authorization fixture", stepUpAt); err != nil {
		t.Fatal(err)
	}
	invalidCertificationID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_video_provider_certifications(
 id,connector_instance_id,contract_version,provider_kind,key_id,acceptance_sha256,
 acceptance_ref,tested_source_sha,accepted_by,step_up_audit_ref,accepted_at,expires_at
) VALUES($1::uuid,$2::uuid,'cdn-playback-v2','test-cdn',$3,$4,$5,$6,$7::uuid,$8::uuid,$9,$10)`,
		invalidCertificationID, providerInstanceID, providerKeyID, acceptanceSHA,
		acceptanceRef, sourceSHA, author,
		invalidAuditID, certifiedAt, certifiedAt.Add(time.Hour)); err == nil {
		t.Fatal("CDN certification accepted a non-authorization audit record")
	}

	missingStateAuditID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at
) VALUES($1::uuid,$2,'authorization.decision','academy.video.provider.certify',$3,NULL,$4,'r8-provider-cert-v1',$5)`,
		missingStateAuditID, author, "connector/"+providerInstanceID,
		"CI missing decision state", stepUpAt); err != nil {
		t.Fatal(err)
	}
	missingStateCertificationID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_video_provider_certifications(
 id,connector_instance_id,contract_version,provider_kind,key_id,acceptance_sha256,
 acceptance_ref,tested_source_sha,accepted_by,step_up_audit_ref,accepted_at,expires_at
) VALUES($1::uuid,$2::uuid,'cdn-playback-v2','test-cdn',$3,$4,$5,$6,$7::uuid,$8::uuid,$9,$10)`,
		missingStateCertificationID, providerInstanceID, providerKeyID, acceptanceSHA,
		acceptanceRef, sourceSHA, author,
		missingStateAuditID, certifiedAt, certifiedAt.Add(time.Hour)); err == nil {
		t.Fatal("CDN certification accepted an authorization audit without decision state")
	}

	// A valid high-risk decision for a different connector must not authorize
	// this provider instance, even when the JSON decision names this instance.
	wrongResourceAuditID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at
) VALUES($1::uuid,$2,'authorization.decision','academy.video.provider.certify',$3,$4::jsonb,$5,'r8-provider-cert-v1',$6)`,
		wrongResourceAuditID, author, "connector/00000000-0000-0000-0000-000000000099",
		auditState, "CI wrong-resource authorization fixture", stepUpAt); err != nil {
		t.Fatal(err)
	}
	wrongResourceCertificationID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_video_provider_certifications(
 id,connector_instance_id,contract_version,provider_kind,key_id,acceptance_sha256,
 acceptance_ref,tested_source_sha,accepted_by,step_up_audit_ref,accepted_at,expires_at
) VALUES($1::uuid,$2::uuid,'cdn-playback-v2','test-cdn',$3,$4,$5,$6,$7::uuid,$8::uuid,$9,$10)`,
		wrongResourceCertificationID, providerInstanceID, providerKeyID, acceptanceSHA,
		acceptanceRef, sourceSHA, author,
		wrongResourceAuditID, certifiedAt, certifiedAt.Add(time.Hour)); err == nil {
		t.Fatal("CDN certification accepted a high-risk authorization decision for another connector")
	}

	// The step-up scope must be the certification action, not merely a
	// matching action field inside a different authorization record.
	wrongScopeAuditID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at
) VALUES($1::uuid,$2,'authorization.decision','connector:execute:CDN_PROVIDER',$3,$4::jsonb,$5,'r8-provider-cert-v1',$6)`,
		wrongScopeAuditID, author, "connector/"+providerInstanceID,
		auditState, "CI wrong-scope authorization fixture", stepUpAt); err != nil {
		t.Fatal(err)
	}
	wrongScopeCertificationID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_video_provider_certifications(
 id,connector_instance_id,contract_version,provider_kind,key_id,acceptance_sha256,
 acceptance_ref,tested_source_sha,accepted_by,step_up_audit_ref,accepted_at,expires_at
) VALUES($1::uuid,$2::uuid,'cdn-playback-v2','test-cdn',$3,$4,$5,$6,$7::uuid,$8::uuid,$9,$10)`,
		wrongScopeCertificationID, providerInstanceID, providerKeyID, acceptanceSHA,
		acceptanceRef, sourceSHA, author,
		wrongScopeAuditID, certifiedAt, certifiedAt.Add(time.Hour)); err == nil {
		t.Fatal("CDN certification accepted a high-risk decision from a different authorization scope")
	}

	// Authorization must cover the exact immutable acceptance digest, not
	// merely the general action and provider instance.
	wrongEvidenceAuditID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	wrongEvidenceState := strings.Replace(auditState, acceptanceSHA, strings.Repeat("c", 64), 1)
	if _, err = store.db.ExecContext(ctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at
) VALUES($1::uuid,$2,'authorization.decision','academy.video.provider.certify',$3,$4::jsonb,$5,'r8-provider-cert-v1',$6)`,
		wrongEvidenceAuditID, author, "connector/"+providerInstanceID,
		wrongEvidenceState, "CI wrong-evidence authorization fixture", stepUpAt); err != nil {
		t.Fatal(err)
	}
	wrongEvidenceCertificationID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_video_provider_certifications(
 id,connector_instance_id,contract_version,provider_kind,key_id,acceptance_sha256,
 acceptance_ref,tested_source_sha,accepted_by,step_up_audit_ref,accepted_at,expires_at
) VALUES($1::uuid,$2::uuid,'cdn-playback-v2','test-cdn',$3,$4,$5,$6,$7::uuid,$8::uuid,$9,$10)`,
		wrongEvidenceCertificationID, providerInstanceID, providerKeyID, acceptanceSHA,
		acceptanceRef, sourceSHA, author,
		wrongEvidenceAuditID, certifiedAt, certifiedAt.Add(time.Hour)); err == nil {
		t.Fatal("CDN certification accepted an authorization decision for a different evidence digest")
	}

	// The positive fixture uses the canonical audit owner and a fresh
	// high-risk ALLOW decision bound to the accepting identity.
	stepUpAuditID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at
) VALUES($1::uuid,$2,'authorization.decision','academy.video.provider.certify',$3,$4::jsonb,$5,'r8-provider-cert-v1',$6)`,
		stepUpAuditID, author, "connector/"+providerInstanceID, auditState,
		"CI synthetic high-risk provider certification", stepUpAt); err != nil {
		t.Fatal(err)
	}
	certificationID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_video_provider_certifications(
 id,connector_instance_id,contract_version,provider_kind,key_id,acceptance_sha256,
 acceptance_ref,tested_source_sha,accepted_by,step_up_audit_ref,accepted_at,expires_at
) VALUES($1::uuid,$2::uuid,'cdn-playback-v2','test-cdn',$3,$4,$5,$6,$7::uuid,$8::uuid,$9,$10)`,
		certificationID, providerInstanceID, providerKeyID, acceptanceSHA,
		acceptanceRef, sourceSHA, author,
		stepUpAuditID, certifiedAt, certifiedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// Direct Yandex delivery is a separate, first-party release mode. A CDN
	// certificate must NOT enable it. Synthetic CI acceptance exercises the
	// immutable high-risk audit guard only; it is never real provider evidence.
	if _, err = store.AcademyPublish(author, course.ID, course.VersionID); !errors.Is(err, academy.ErrState) {
		t.Fatalf("CDN certificate incorrectly admitted direct Yandex video: %v", err)
	}
	directAuditID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	directState := `{"decision":"ALLOW","risk":"HIGH_RISK","action":"academy.video.direct.certify","tested_source_sha":"` + sourceSHA + `","acceptance_sha256":"` + acceptanceSHA + `","acceptance_ref":"` + acceptanceRef + `","real_yandex_range":"PASS","signed_learner_entitlement":"PASS","committed_revocation":"PASS","video_lesson_completion":"PASS","payment_reconciliation":"PASS"}`
	if _, err = store.db.ExecContext(ctx, `INSERT INTO audit_records(
 id,actor_id,action,scope,resource_ref,new_state,reason,policy_version,occurred_at
) VALUES($1::uuid,$2,'authorization.decision','academy.video.direct.certify',
 'academy/direct-yandex',$3::jsonb,$4,'r8-direct-yandex-ci-v1',$5)`,
		directAuditID, author, directState, "CI isolated direct Yandex acceptance fixture", stepUpAt); err != nil {
		t.Fatal(err)
	}
	directCertID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, `INSERT INTO academy_video_direct_yandex_acceptances(
 id,tested_source_sha,acceptance_sha256,acceptance_ref,
 accepted_by,step_up_audit_ref,accepted_at,expires_at
) VALUES($1::uuid,$2,$3,$4,$5::uuid,$6::uuid,$7,$8)`,
		directCertID, sourceSHA, acceptanceSHA, acceptanceRef,
		author, directAuditID, certifiedAt, certifiedAt.Add(time.Hour)); err != nil {
		t.Fatal(err)
	}
	// The isolated fixture carries both independent approvals. Preserve
	// CDN certification as a real future mode instead of deleting its SQL
	// contract. This only tests release-selection logic, not a live CDN.
	for _, tc := range []struct {
		mode string
		want bool
	}{
		{mode: "direct", want: true},
		{mode: "cdn", want: true},
		{mode: "unsupported", want: false},
	} {
		modeTx, err := store.db.BeginTx(ctx, nil)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := modeTx.ExecContext(ctx,
			"SELECT set_config('apgic.academy_video_delivery_mode',$1,true)",
			tc.mode); err != nil {
			modeTx.Rollback()
			t.Fatal(err)
		}
		var authorized bool
		err = modeTx.QueryRowContext(ctx,
			"SELECT academy_video_delivery_release_available($1)",
			sourceSHA).Scan(&authorized)
		modeTx.Rollback()
		if err != nil || authorized != tc.want {
			t.Fatalf("synthetic acceptance mode=%q got=%t want=%t err=%v",
				tc.mode, authorized, tc.want, err)
		}
	}
	// Both the Go publication gate and the PostgreSQL version trigger must
	// depend on the same direct-Yandex release owner. A stale CDN-only trigger
	// would silently reject every legitimate direct production publication.
	var publishTriggerDefinition string
	if err = store.db.QueryRowContext(ctx,
		"SELECT pg_get_functiondef('academy_version_publish_guard()'::regprocedure)",
	).Scan(&publishTriggerDefinition); err != nil {
		t.Fatal(err)
	}
	if strings.Contains(publishTriggerDefinition, "academy_video_delivery_release_available") ||
		!strings.Contains(publishTriggerDefinition, "academy_curriculum_fingerprint") ||
		!strings.Contains(publishTriggerDefinition, "cannot publish course without lessons") {
		t.Fatal("Academy publication trigger must enforce rights and content, not release approval")
	}
	var learnerGateDefinition string
	if err = store.db.QueryRowContext(ctx,
		"SELECT pg_get_functiondef('academy_video_learner_delivery_ready(uuid)'::regprocedure)",
	).Scan(&learnerGateDefinition); err != nil {
		t.Fatal(err)
	}
	if !strings.Contains(learnerGateDefinition, "academy_video_delivery_release_available") ||
		!strings.Contains(learnerGateDefinition, "academy_lesson_media") {
		t.Fatal("learner release gate must verify exact source SHA and assigned media")
	}
	// A certificate for another source tree cannot give the learner access,
	// but curriculum publication is independent of the video release.
	t.Setenv("APGIC_COMMIT_SHA", strings.Repeat("d", 40))
	if access, err := store.AcademyMyCourseAccess(learner); err != nil {
		t.Fatal(err)
	} else {
		for _, id := range access {
			if id == course.ID {
				t.Fatal("unapproved SHA granted learner access")
			}
		}
	}
	t.Setenv("APGIC_COMMIT_SHA", sourceSHA)
	if _, err = store.AcademyDeclareOriginalRights(author, course.ID, course.VersionID, "original/verified-paid-curriculum-authored-content"); err != nil {
		t.Fatalf("failed to attest paid curriculum: %v", err)
	}
	// The unconnected CDN cannot serve a learner even when authoring is complete.
	t.Setenv("APGIC_ACADEMY_VIDEO_DELIVERY_MODE", "cdn")
	if access, err := store.AcademyMyCourseAccess(learner); err != nil {
		t.Fatal(err)
	} else {
		for _, id := range access {
			if id == course.ID {
				t.Fatal("unwired CDN granted learner access")
			}
		}
	}
	t.Setenv("APGIC_ACADEMY_VIDEO_DELIVERY_MODE", "direct")
	published, err := store.AcademyPublish(author, course.ID, course.VersionID)
	if err != nil || published.State != "PUBLISHED" {
		t.Fatalf("published course missing: %+v: %v", published, err)
	}
	if _, err = store.AcademyEnroll(author, course.ID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("author without purchased entitlement enrolled: %v", err)
	}
	// The learner-facing catalog projection must agree with the exact
	// canonical verification predicate used by the enrollment writer.
	verifiedCourses, err := store.AcademyMyCourseAccess(learner)
	if err != nil {
		t.Fatal(err)
	}
	foundPaidCourse := false
	for _, id := range verifiedCourses {
		if id == course.ID {
			foundPaidCourse = true
		}
	}
	if !foundPaidCourse {
		t.Fatal("verified captured course missing from learner purchase readback")
	}
	foreignAccess, err := store.AcademyMyCourseAccess(author)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range foreignAccess {
		if id == course.ID {
			t.Fatal("unpaid author saw another identity's purchased course")
		}
	}
	// A verified purchase can be eligible for enrollment without yet being
	// an active learning seat. Preserve historical gross, but do not label
	// this unstarted course as current access in the author's report.
	unenrolledReport, err := store.AcademyAuthorReport(author)
	if err != nil {
		t.Fatal(err)
	}
	foundUnenrolledPurchase := false
	for _, capture := range unenrolledReport.GrossCaptures {
		if capture.CourseID == course.ID {
			foundUnenrolledPurchase = true
			if capture.CapturedCount != 1 || capture.CapturedGrossMinor != 10000 ||
				capture.ActiveCount != 0 || capture.ActiveGrossMinor != 0 {
				t.Fatalf("unenrolled purchase falsely shown as active learning: %+v", capture)
			}
		}
	}
	if !foundUnenrolledPurchase {
		t.Fatal("verified purchase missing from historical gross before enrollment")
	}
	enrollment, err := store.AcademyEnroll(learner, course.ID)
	if err != nil {
		t.Fatalf("store-verified purchase did not unlock enrollment: %v", err)
	}
	if enrollment.EntitlementID != paidEntitlement || enrollment.State != "ACTIVE" {
		t.Fatalf("course granted access without bound verified purchase: %+v", enrollment)
	}
	scheduledLessons, err := store.AcademyLearning(learner, enrollment.ID)
	if err != nil || len(scheduledLessons) != 3 ||
		!scheduledLessons[0].Available || !scheduledLessons[1].Available || !scheduledLessons[2].Available ||
		scheduledLessons[0].Body != "Knowledge persists after a restart." {
		t.Fatalf("published paid lesson schedule did not unlock readback: %+v %v", scheduledLessons, err)
	}
	// Replay must preserve the exact historical purchase basis and enrollment ID.
	// A second enrollment may not silently attach a different payment.
	replayedEnrollment, err := store.AcademyEnroll(learner, course.ID)
	if err != nil || replayedEnrollment.ID != enrollment.ID ||
		replayedEnrollment.EntitlementID != paidEntitlement || replayedEnrollment.AccessState != "ACTIVE" {
		t.Fatalf("verified enrollment replay changed immutable payment basis: %+v %v", replayedEnrollment, err)
	}
	// A newer independent purchase must not make a terminal enrollment
	// look actionable in the learner catalog. Probe the exact shared SQL
	// inside a rollback-only transaction: immutable production history stays
	// untouched for the remainder of the complete paid learning journey.
	probeTx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer probeTx.Rollback()
	var canonicalCaptureActive bool
	if err = probeTx.QueryRowContext(ctx,
		"SELECT academy_entitlement_is_active($1::uuid)", paidEntitlement).Scan(&canonicalCaptureActive); err != nil || !canonicalCaptureActive {
		t.Fatalf("verified captured purchase not accepted by shared Academy gate: active=%v err=%v", canonicalCaptureActive, err)
	}
	if _, err = probeTx.ExecContext(ctx,
		"UPDATE academy_enrollments SET state='REVOKED' WHERE id=$1::uuid", enrollment.ID); err != nil {
		t.Fatalf("terminal enrollment probe failed: %v", err)
	}
	var incorrectlyOffered bool
	if err = probeTx.QueryRowContext(ctx,
		`SELECT EXISTS(SELECT 1 `+academyVerifiedEnrollmentFrom+`
		 AND c.id=$2::uuid)`, learner, course.ID).Scan(&incorrectlyOffered); err != nil {
		t.Fatal(err)
	}
	if incorrectlyOffered {
		t.Fatal("terminal historical enrollment was offered again despite immutable purchase binding")
	}
	// Read the exact production enrollment-history SQL inside the rollback
	// probe. A captured purchase cannot make a REVOKED enrollment actionable
	// in Web or native, even though its underlying entitlement remains ACTIVE.
	var terminalHistory academy.Enrollment
	err = probeTx.QueryRowContext(ctx, academyMyEnrollmentsSQL, learner).Scan(
		&terminalHistory.ID, &terminalHistory.VersionID, &terminalHistory.State,
		&terminalHistory.EnrolledAt, &terminalHistory.CompletedAt,
		&terminalHistory.AccessState, &terminalHistory.CourseID,
		&terminalHistory.CourseTitle, &terminalHistory.VersionNo)
	if err != nil {
		t.Fatalf("terminal enrollment history projection failed: %v", err)
	}
	if terminalHistory.ID != enrollment.ID || terminalHistory.State != "REVOKED" ||
		terminalHistory.AccessState != "REVOKED" {
		t.Fatalf("terminal enrollment falsely offered lesson access: %+v", terminalHistory)
	}
	if err = probeTx.Rollback(); err != nil {
		t.Fatal(err)
	}
	// A real store-verified enrollment can join a scheduled cohort, but only
	// through the canonical Academy writer and within the purchased version.
	starts := time.Now().UTC().Add(4 * time.Hour)
	closes := starts.Add(-time.Hour)
	cohort, err := store.AcademyCreateCohort(author, course.VersionID, "October cohort", 1, &starts, &closes)
	if err != nil {
		t.Fatalf("author cannot create scheduled cohort: %v", err)
	}
	if _, err = store.AcademyCreateCohort(learner, course.VersionID, "Foreign cohort", 1, &starts, &closes); !errors.Is(err, academy.ErrNotFound) {
		t.Fatalf("learner created another author's cohort: %v", err)
	}
	cohorts, err := store.AcademyListCohorts(author)
	if err != nil || len(cohorts) == 0 {
		t.Fatalf("author cannot see cohort: %+v %v", cohorts, err)
	}
	available, err := store.AcademyLearnerCohorts(learner, enrollment.ID)
	if err != nil || len(available) != 1 || available[0].ID != cohort.ID || available[0].IsMember {
		t.Fatalf("learner cohort discovery did not expose only the paid version before joining: %+v %v", available, err)
	}
	if _, err = store.AcademyLearnerCohorts(author, enrollment.ID); !errors.Is(err, academy.ErrNotFound) {
		t.Fatalf("foreign identity enumerated paid learner's cohorts: %v", err)
	}
	if err = store.AcademyJoinCohort(author, cohort.ID, enrollment.ID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("foreign identity joined paid cohort: %v", err)
	}
	if err = store.AcademyJoinCohort(learner, cohort.ID, enrollment.ID); err != nil {
		t.Fatalf("paid learner cannot join cohort: %v", err)
	}
	if err = store.AcademyJoinCohort(learner, cohort.ID, enrollment.ID); err != nil {
		t.Fatalf("idempotent cohort replay failed: %v", err)
	}
	joined, err := store.AcademyLearnerCohorts(learner, enrollment.ID)
	if err != nil || len(joined) != 1 || !joined[0].IsMember || joined[0].Members != 1 {
		t.Fatalf("cohort membership did not persist into learner readback: %+v %v", joined, err)
	}
	var members int
	if err = store.db.QueryRow(`SELECT count(*) FROM academy_cohort_memberships WHERE cohort_id=$1::uuid`, cohort.ID).Scan(&members); err != nil || members != 1 {
		t.Fatalf("cohort replay created duplicate membership: count=%d err=%v", members, err)
	}
	otherCohort, err := store.AcademyCreateCohort(author, course.VersionID, "Parallel cohort", 2, &starts, &closes)
	if err != nil {
		t.Fatal(err)
	}
	if err = store.AcademyJoinCohort(learner, otherCohort.ID, enrollment.ID); !errors.Is(err, academy.ErrConflict) {
		t.Fatalf("enrollment admitted to two parallel cohorts: %v", err)
	}
	if _, err = store.db.Exec(`INSERT INTO academy_cohort_memberships(cohort_id,enrollment_id)
 VALUES($1::uuid,$2::uuid)`, otherCohort.ID, enrollment.ID); err == nil {
		t.Fatal("direct SQL bypassed one-cohort-per-enrollment invariant")
	}
	if _, err = store.db.Exec(`DELETE FROM academy_cohort_memberships
 WHERE cohort_id=$1::uuid AND enrollment_id=$2::uuid`, cohort.ID, enrollment.ID); err == nil {
		t.Fatal("direct SQL deleted immutable cohort admission evidence")
	}
	learnerHistory, err := store.AcademyMyEnrollments(learner)
	if err != nil {
		t.Fatalf("learner history unavailable: %v", err)
	}
	seenCourse := false
	for _, item := range learnerHistory {
		if item.ID == enrollment.ID {
			seenCourse = true
			if item.CourseID != course.ID || item.CourseTitle != "Verified paid course" ||
				item.VersionNo != 1 || item.State != "ACTIVE" || item.AccessState != "ACTIVE" {
				t.Fatalf("learner history lost the immutable published course identity: %+v", item)
			}
		}
	}
	if !seenCourse {
		t.Fatal("paid course missing from learner history")
	}
	foreignHistory, err := store.AcademyMyEnrollments(author)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range foreignHistory {
		if item.ID == enrollment.ID {
			t.Fatalf("learner history leaked to unrelated identity: %+v", item)
		}
	}
	if _, err = store.AcademyLearning(author, enrollment.ID); err == nil {
		t.Fatal("non-learner read purchased content")
	}
	if err = store.AcademyMarkProgress(learner, enrollment.ID, assessment.ID); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("assessment bypass without review: %v", err)
	}
	if _, err = store.AcademyComplete(learner, enrollment.ID); !errors.Is(err, academy.ErrState) {
		t.Fatalf("early completion bypassed lesson evidence: %v", err)
	}
	// Direct Yandex completion is based only on fully copied, canonical
	// server-side byte intervals, then the learner's explicit acknowledgement.
	// It is deliberately NOT proof that a human watched the display.
	videoSize := mediaItems[0].FileSize
	midpoint := videoSize / 2
	if err = store.AcademyRecordDirectVideoDelivery(author, enrollment.ID, video.ID,
		mediaItems[0].ID, videoDigest, videoSize, 0, midpoint); err == nil {
		t.Fatal("another identity forged the learner's video delivery receipt")
	}
	if err = store.AcademyRecordDirectVideoDelivery(learner, enrollment.ID, video.ID,
		mediaItems[0].ID, strings.Repeat("b", 64), videoSize, 0, midpoint); err == nil {
		t.Fatal("wrong media fingerprint created a direct delivery receipt")
	}
	if err = store.AcademyRecordDirectVideoDelivery(learner, enrollment.ID, video.ID,
		mediaItems[0].ID, videoDigest, videoSize, 0, midpoint); err != nil {
		t.Fatalf("first verified direct video chunk was rejected: %v", err)
	}
	if err = store.AcademyMarkProgress(learner, enrollment.ID, video.ID); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("partial direct video delivery unlocked course progress: %v", err)
	}
	if err = store.AcademyRecordDirectVideoDelivery(learner, enrollment.ID, video.ID,
		mediaItems[0].ID, videoDigest, videoSize, midpoint, videoSize); err != nil {
		t.Fatalf("second verified direct video chunk was rejected: %v", err)
	}
	// Exact retries are idempotent and cannot create conflicting facts.
	if err = store.AcademyRecordDirectVideoDelivery(learner, enrollment.ID, video.ID,
		mediaItems[0].ID, videoDigest, videoSize, midpoint, videoSize); err != nil {
		t.Fatalf("direct delivery retry was not idempotent: %v", err)
	}
	if err = store.AcademyMarkProgress(learner, enrollment.ID, video.ID); err != nil {
		t.Fatalf("fully delivered direct Yandex video cannot be acknowledged: %v", err)
	}
	var directEvidenceRef string
	if err = store.db.QueryRowContext(ctx, `SELECT evidence_ref FROM academy_progress
 WHERE enrollment_id=$1::uuid AND lesson_id=$2::uuid`, enrollment.ID, video.ID).Scan(&directEvidenceRef); err != nil ||
		!strings.HasPrefix(directEvidenceRef, "academy/direct-delivery-v1/") {
		t.Fatalf("direct Yandex video lacks canonical progress evidence: %q %v", directEvidenceRef, err)
	}
	if err = store.AcademyMarkProgress(learner, enrollment.ID, reading.ID); err != nil {
		t.Fatal(err)
	}
	attempt, err := store.AcademySubmitAttempt(learner, enrollment.ID, assessment.ID, "Course progress is transactional PostgreSQL state.")
	if err != nil {
		t.Fatalf("student assessment not submitted: %v", err)
	}

	// The learner sees their own pending work but a foreign identity cannot
	// enumerate grading outcomes. No instructor evidence is projected.
	if _, err = store.AcademyLearnerAttempts(author, enrollment.ID); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("foreign identity read learner assessment history: %v", err)
	}
	pendingHistory, err := store.AcademyLearnerAttempts(learner, enrollment.ID)
	if err != nil || len(pendingHistory) != 1 || pendingHistory[0].ID != attempt.ID ||
		pendingHistory[0].Result != "PENDING" || pendingHistory[0].Score != nil {
		t.Fatalf("pending attempt history is incorrect: %+v %v", pendingHistory, err)
	}
	// Author reporting must distinguish immutable historical enrollment from
	// actionable access and review work. A terminal enrollment with an
	// otherwise still captured entitlement cannot be counted as active or
	// eligible for grading. Exercise the production query under rollback so
	// the learner can continue the real paid journey afterward.
	beforeReport, err := store.AcademyAuthorReport(author)
	if err != nil {
		t.Fatal(err)
	}
	foundActionable := false
	for _, item := range beforeReport.Courses {
		if item.CourseID == course.ID {
			foundActionable = true
			if item.ActiveAccess != 1 || item.PendingAssessments != 1 {
				t.Fatalf("paid learner's active access and pending review not reported: %+v", item)
			}
		}
	}
	if !foundActionable {
		t.Fatal("published paid course missing from author report")
	}
	metricsProbeTx, err := store.db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	defer metricsProbeTx.Rollback()
	if _, err = metricsProbeTx.ExecContext(ctx,
		"UPDATE academy_enrollments SET state='REVOKED' WHERE id=$1::uuid", enrollment.ID); err != nil {
		t.Fatalf("cannot probe terminal enrollment report: %v", err)
	}
	metricsRows, err := metricsProbeTx.QueryContext(ctx, academyAuthorCourseMetricsQuery, author)
	if err != nil {
		t.Fatal(err)
	}
	foundHistorical := false
	for metricsRows.Next() {
		var id, title string
		var total, completed, active, pending, passed int
		if err = metricsRows.Scan(&id, &title, &total, &completed, &active, &pending, &passed); err != nil {
			metricsRows.Close()
			t.Fatal(err)
		}
		if id == course.ID {
			foundHistorical = true
			if total != 1 || completed != 0 || active != 0 || pending != 0 || passed != 0 {
				metricsRows.Close()
				t.Fatalf("terminal enrollment inflated actionable author metrics: total=%d completed=%d active=%d pending=%d passed=%d", total, completed, active, pending, passed)
			}
		}
	}
	if err = metricsRows.Err(); err != nil {
		metricsRows.Close()
		t.Fatal(err)
	}
	metricsRows.Close()
	// The original CAPTURED order remains financial history, but a
	// REVOKED enrollment is not an active learning seat even when its
	// canonical entitlement remains ACTIVE. Query the production SQL
	// inside this rollback-only transaction to catch misleading reports.
	captureRows, err := metricsProbeTx.QueryContext(ctx, academyAuthorCapturedGrossQuery, author)
	if err != nil {
		t.Fatal(err)
	}
	foundCaptured := false
	for captureRows.Next() {
		var capture academy.CapturedGrossEvidence
		if err = captureRows.Scan(&capture.CourseID, &capture.Currency,
			&capture.CapturedCount, &capture.CapturedGrossMinor,
			&capture.ActiveCount, &capture.ActiveGrossMinor); err != nil {
			captureRows.Close()
			t.Fatal(err)
		}
		if capture.CourseID == course.ID {
			foundCaptured = true
			if capture.Currency != "RUB" || capture.CapturedCount != 1 ||
				capture.CapturedGrossMinor != 10000 || capture.ActiveCount != 0 ||
				capture.ActiveGrossMinor != 0 {
				captureRows.Close()
				t.Fatalf("terminal enrollment inflated effective captured learning access: %+v", capture)
			}
		}
	}
	if err = captureRows.Err(); err != nil {
		captureRows.Close()
		t.Fatal(err)
	}
	captureRows.Close()
	if !foundCaptured {
		t.Fatal("terminal enrollment erased historical captured purchase")
	}
	if !foundHistorical {
		t.Fatal("terminal historical enrollment disappeared from author reporting")
	}
	if err = metricsProbeTx.Rollback(); err != nil {
		t.Fatal(err)
	}
	afterReport, err := store.AcademyAuthorReport(author)
	if err != nil {
		t.Fatal(err)
	}
	for _, item := range afterReport.Courses {
		if item.CourseID == course.ID && (item.ActiveAccess != 1 || item.PendingAssessments != 1) {
			t.Fatalf("rollback did not restore actionable author reporting: %+v", item)
		}
	}
	for _, capture := range afterReport.GrossCaptures {
		if capture.CourseID == course.ID &&
			(capture.CapturedCount != 1 || capture.CapturedGrossMinor != 10000 ||
				capture.ActiveCount != 1 || capture.ActiveGrossMinor != 10000) {
			t.Fatalf("rollback did not restore effective captured learning access: %+v", capture)
		}
	}
	if _, err = store.AcademySubmitAttempt(learner, enrollment.ID, assessment.ID, "duplicate before review"); !errors.Is(err, academy.ErrState) {
		t.Fatalf("pending review accepted duplicate submission: %v", err)
	}
	if _, err = store.AcademyEvaluateAttempt(learner, attempt.ID, "review/unauthorized", 95); !errors.Is(err, academy.ErrDenied) {
		t.Fatalf("learner graded their own submission: %v", err)
	}
	evaluated, err := store.AcademyEvaluateAttempt(author, attempt.ID, "academy/human-review/ci", 95)
	if err != nil || evaluated.Result != "PASSED" {
		t.Fatalf("instructor review did not persist: %+v: %v", evaluated, err)
	}

	// Provider-signed full-timeline evidence is verified against the exact
	// connector key and persisted atomically with VIDEO progress and outbox.
	publicKey, privateKey, err := ed25519.GenerateKey(rand.Reader)
	if err != nil {
		t.Fatal(err)
	}
	playbackNow := time.Now().UTC().Truncate(time.Millisecond)
	sessionID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	providerEventID := "event-" + strings.ReplaceAll(sessionID, "-", "")
	binding := connector.CDNPlaybackBinding{
		SubjectID: learner, EnrollmentID: enrollment.ID, EntitlementID: enrollment.EntitlementID,
		CourseID: course.ID, CourseVersionID: course.VersionID, LessonID: video.ID,
		MediaID: mediaItems[0].ID, ContentSHA256: videoDigest, ContentLength: mediaItems[0].FileSize,
	}
	grant := connector.CDNPlaybackGrant{
		ContractVersion: connector.CDNPlaybackContractVersion, ProviderKind: "test-cdn",
		ProviderInstanceID: providerInstanceID, SessionID: sessionID, Binding: binding,
		IssuedAt: playbackNow, ExpiresAt: playbackNow.Add(10 * time.Minute),
	}
	attestation := connector.CDNPlaybackAttestation{
		ContractVersion: connector.CDNPlaybackContractVersion, ProviderKind: "test-cdn",
		ProviderInstanceID: providerInstanceID, ProviderEventID: providerEventID,
		SessionID: sessionID, Binding: binding, DurationMillis: 60000,
		WatchedRanges: []connector.CDNPlaybackRange{{StartMillis: 0, EndMillis: 60000}},
		StartedAt:     playbackNow.Add(time.Second), CompletedAt: playbackNow.Add(2 * time.Second),
		KeyID: providerKeyID,
	}
	signingBytes, err := attestation.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	attestation.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, signingBytes))
	verifiedPlayback, err := connector.VerifyCDNPlaybackAttestation(
		grant, attestation, providerKeyID, publicKey, playbackNow.Add(3*time.Second),
	)
	if err != nil {
		t.Fatalf("synthetic provider attestation verification failed: %v", err)
	}
	playbackReceipt, err := store.AcademyRecordCDNPlaybackEvidence(grant, verifiedPlayback)
	if err != nil || playbackReceipt.ID == "" || playbackReceipt.Duplicate {
		t.Fatalf("verified CDN playback was not persisted: %+v %v", playbackReceipt, err)
	}
	replayedPlayback, err := store.AcademyRecordCDNPlaybackEvidence(grant, verifiedPlayback)
	if err != nil || replayedPlayback.ID != playbackReceipt.ID || !replayedPlayback.Duplicate {
		t.Fatalf("exact provider event replay was not idempotent: %+v %v", replayedPlayback, err)
	}
	// A different signed payload reusing the same event/session identity is a
	// collision, not a second completion or a silent overwrite.
	collision := attestation
	collision.WatchedRanges = []connector.CDNPlaybackRange{
		{StartMillis: 0, EndMillis: 30000}, {StartMillis: 30000, EndMillis: 60000},
	}
	collisionBytes, err := collision.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	collision.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, collisionBytes))
	verifiedCollision, err := connector.VerifyCDNPlaybackAttestation(
		grant, collision, providerKeyID, publicKey, playbackNow.Add(3*time.Second),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyRecordCDNPlaybackEvidence(grant, verifiedCollision); !errors.Is(err, academy.ErrConflict) {
		t.Fatalf("changed evidence reused an existing provider event: %v", err)
	}
	// A second event ID cannot create another completion for the same provider
	// session. Session identity is independently unique, not merely event-ID unique.
	sessionCollision := attestation
	sessionCollision.ProviderEventID = providerEventID + "-second"
	sessionCollisionBytes, err := sessionCollision.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	sessionCollision.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, sessionCollisionBytes))
	verifiedSessionCollision, err := connector.VerifyCDNPlaybackAttestation(
		grant, sessionCollision, providerKeyID, publicKey, playbackNow.Add(3*time.Second),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyRecordCDNPlaybackEvidence(grant, verifiedSessionCollision); !errors.Is(err, academy.ErrConflict) {
		t.Fatalf("second provider event reused an existing playback session: %v", err)
	}
	// Partial ranges remain valid audit input at the provider boundary but
	// cannot become Academy lesson completion evidence.
	partialSessionID, err := academyID()
	if err != nil {
		t.Fatal(err)
	}
	partialGrant := grant
	partialGrant.SessionID = partialSessionID
	partial := attestation
	partial.SessionID = partialSessionID
	partial.ProviderEventID = "event-partial-" + strings.ReplaceAll(partialSessionID, "-", "")
	partial.WatchedRanges = []connector.CDNPlaybackRange{
		{StartMillis: 0, EndMillis: 30000}, {StartMillis: 40000, EndMillis: 60000},
	}
	partialBytes, err := partial.SigningBytes()
	if err != nil {
		t.Fatal(err)
	}
	partial.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(privateKey, partialBytes))
	verifiedPartial, err := connector.VerifyCDNPlaybackAttestation(
		partialGrant, partial, providerKeyID, publicKey, playbackNow.Add(3*time.Second),
	)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.AcademyRecordCDNPlaybackEvidence(partialGrant, verifiedPartial); !errors.Is(err, academy.ErrInvalid) {
		t.Fatalf("partial video coverage created lesson completion: %v", err)
	}
	var videoProgressEvidence string
	if err = store.db.QueryRowContext(ctx, `SELECT evidence_ref FROM academy_progress
 WHERE enrollment_id=$1::uuid AND lesson_id=$2::uuid`, enrollment.ID, video.ID).Scan(&videoProgressEvidence); err != nil ||
		videoProgressEvidence != directEvidenceRef {
		t.Fatalf("later CDN receipt overwrote immutable direct video progress: %q %v", videoProgressEvidence, err)
	}
	if _, err = store.db.ExecContext(ctx, `UPDATE academy_media_playback_facts
 SET watched_seconds=watched_seconds-1 WHERE id=$1::uuid`, playbackReceipt.ID); err == nil {
		t.Fatal("persisted signed CDN evidence was mutable")
	}

	passedHistory, err := store.AcademyLearnerAttempts(learner, enrollment.ID)
	if err != nil || len(passedHistory) != 1 || passedHistory[0].Result != "PASSED" ||
		passedHistory[0].Score == nil || *passedHistory[0].Score != 95 || passedHistory[0].EvaluatedAt == nil {
		t.Fatalf("evaluated result not visible to owner: %+v %v", passedHistory, err)
	}
	if _, err = store.AcademySubmitAttempt(learner, enrollment.ID, assessment.ID, "duplicate after pass"); !errors.Is(err, academy.ErrState) {
		t.Fatalf("passed assessment accepted duplicate submission: %v", err)
	}
	// Drop the runtime before completing the course: progress must NOT depend
	// on any process-local cache or React Native/Web application memory.
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}

	restartedHistory, err := store.AcademyLearnerAttempts(learner, enrollment.ID)
	if err != nil || len(restartedHistory) != 1 || restartedHistory[0].Result != "PASSED" {
		t.Fatalf("restart lost learner grading evidence: %+v %v", restartedHistory, err)
	}
	lessons, err := store.AcademyLearning(learner, enrollment.ID)
	if err != nil {
		t.Fatalf("learner cannot resume after process restart: %v", err)
	}
	if len(lessons) != 3 || !lessons[0].Completed || !lessons[1].Completed || !lessons[2].Completed {
		t.Fatalf("restart lost paid progress: %+v", lessons)
	}
	certificate, err := store.AcademyComplete(learner, enrollment.ID)
	if err != nil {
		t.Fatalf("completed paid course did not issue certificate: %v", err)
	}
	if certificate.State != "ACTIVE" || certificate.EvidenceCandidateState != academy.EvidenceCandidateStatus || len(certificate.VerificationToken) < 32 {
		t.Fatalf("unsafe/invalid certificate outcome: %+v", certificate)
	}
	if err = store.Close(); err != nil {
		t.Fatal(err)
	}
	store, err = Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	certificateAgain, err := store.AcademyComplete(learner, enrollment.ID)
	if err != nil || certificateAgain.ID != certificate.ID {
		t.Fatalf("certificate is not idempotent after restart: %+v %v", certificateAgain, err)
	}
	// The certificate remains discoverable after a process restart without
	// calling the completion mutation again. Another identity sees no token.
	ownedCertificates, err := store.AcademyMyCertificates(learner)
	if err != nil || len(ownedCertificates) != 1 ||
		ownedCertificates[0].ID != certificate.ID ||
		ownedCertificates[0].State != "ACTIVE" ||
		ownedCertificates[0].LearningAccessState != "ACTIVE" ||
		ownedCertificates[0].VerificationURL != certificate.VerificationURL ||
		ownedCertificates[0].EvidenceCandidateState != academy.EvidenceCandidateStatus {
		t.Fatalf("durable learner certificate readback failed: %+v %v", ownedCertificates, err)
	}
	foreignCertificates, err := store.AcademyMyCertificates(author)
	if err != nil || len(foreignCertificates) != 0 {
		t.Fatalf("foreign identity read learner certificate: %+v %v", foreignCertificates, err)
	}
	verified, err := store.AcademyVerify(certificate.VerificationToken)
	if err != nil || verified["state"] != "ACTIVE" || verified["qualification_status"] != "NOT_GRANTED" {
		t.Fatalf("public verification does not match durable certificate: %+v %v", verified, err)
	}
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var verification string
	err = db.QueryRow(`SELECT sv.provider_evidence_ref FROM academy_enrollments e
 JOIN store_entitlements t ON t.id=e.entitlement_id
 JOIN store_transaction_verifications sv ON sv.id=t.verification_id
 WHERE e.id=$1::uuid`, enrollment.ID).Scan(&verification)
	if err != nil || verification == "" {
		t.Fatalf("purchase missing persisted provider verification evidence: %v", err)
	}
	var count int
	err = db.QueryRow("SELECT count(*) FROM academy_progress WHERE enrollment_id=$1::uuid", enrollment.ID).Scan(&count)
	if err != nil || count != 3 {
		t.Fatalf("missing durable lesson evidence, count=%d: %v", count, err)
	}
	report, err := store.AcademyAuthorReport(author)
	if err != nil {
		t.Fatalf("author report after restart: %v", err)
	}
	foundCourse := false
	for _, row := range report.Courses {
		if row.CourseID == course.ID {
			foundCourse = true
			if row.Enrollments != 1 || row.Completed != 1 || row.ActiveAccess != 1 || row.PassedAssessments != 1 {
				t.Fatalf("incorrect persisted author metrics: %+v", row)
			}
		}
	}
	if !foundCourse || report.RevenueState != academy.RevenueGrossOnly {
		t.Fatalf("author report missing course or unsafe revenue claim: %+v", report)
	}
	foundCapture := false
	for _, capture := range report.GrossCaptures {
		if capture.CourseID == course.ID {
			foundCapture = true
			if capture.Currency != "RUB" || capture.CapturedCount != 1 || capture.CapturedGrossMinor != 10000 ||
				capture.ActiveCount != 1 || capture.ActiveGrossMinor != 10000 {
				t.Fatalf("captured amount and effective access must match canonical order evidence: %+v", capture)
			}
		}
	}
	if !foundCapture {
		t.Fatal("canonical captured order was not reflected in author report")
	}
	foreignReport, err := store.AcademyAuthorReport(learner)
	if err != nil || len(foreignReport.Courses) != 0 || len(foreignReport.GrossCaptures) != 0 {
		t.Fatalf("learner accessed foreign author's report: %+v %v", foreignReport, err)
	}
	// An issued certificate belongs to a COMPLETED enrollment. The canonical
	// transition guard makes this state terminal: directly rewriting it to
	// REVOKED is not a valid test fixture and must fail even in a transaction.
	// The refund test below exercises real lesson-access revocation instead.
	terminalProbe, err := db.BeginTx(ctx, nil)
	if err != nil {
		t.Fatal(err)
	}
	if _, err = terminalProbe.ExecContext(ctx,
		"UPDATE academy_enrollments SET state='REVOKED' WHERE id=$1::uuid", enrollment.ID); err == nil {
		_ = terminalProbe.Rollback()
		t.Fatal("completed enrollment unexpectedly allowed terminal-state rewrite")
	}
	if rollbackErr := terminalProbe.Rollback(); rollbackErr != nil {
		t.Fatalf("rollback of rejected terminal transition failed: %v", rollbackErr)
	}
	// Rejected transitions must not erase or change the durable certificate.
	unchangedCertificates, err := store.AcademyMyCertificates(learner)
	if err != nil || len(unchangedCertificates) != 1 ||
		unchangedCertificates[0].ID != certificate.ID ||
		unchangedCertificates[0].State != "ACTIVE" ||
		unchangedCertificates[0].LearningAccessState != "ACTIVE" {
		t.Fatalf("rejected terminal transition corrupted certificate history: %+v %v", unchangedCertificates, err)
	}
}

// TestAcademyStoreRefundWithdrawsLearningAccess proves that an external store
// refund revokes learner CONTENT access after previously persisted course
// completion. The original certificate remains separate historical evidence.
func TestAcademyStoreRefundWithdrawsLearningAccess(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated Academy refund database not configured")
	}
	const learner = "00000000-0000-0000-0000-00000000b003"
	const product = "00000000-0000-0000-0000-00000000af03"
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	var enrollmentID, entitlementState string
	var projectedState, effectiveState string
	err = db.QueryRow(`SELECT e.id::text,t.state,p.entitlement_state,
 CASE WHEN academy_entitlement_is_active(t.id) THEN 'ACTIVE' ELSE 'REVOKED' END
 FROM academy_enrollments e
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_courses c ON c.id=v.course_id
 JOIN store_entitlements t ON t.id=e.entitlement_id
 JOIN store_subscription_projections p ON p.entitlement_id=t.id
 WHERE e.identity_id=$1::uuid AND c.product_id=$2::uuid`, learner, product).
		Scan(&enrollmentID, &entitlementState, &projectedState, &effectiveState)
	if err != nil {
		t.Fatalf("previously completed paid journey must remain durable after refund: %v", err)
	}
	if entitlementState != "ACTIVE" || projectedState != "REVOKED" || effectiveState != "REVOKED" {
		t.Fatalf("refund must override the original ACTIVE payment: base=%s projection=%s effective=%s",
			entitlementState, projectedState, effectiveState)
	}
	store, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if _, err = store.AcademyLearning(learner, enrollmentID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("revoked purchased lesson body remains accessible: %v", err)
	}
	// The exact server-only source resolver used by the HTTP video gateway
	// must reject the same refunded enrollment before a new stream or seek.
	var videoLessonID, videoMediaID string
	if err = db.QueryRow(`SELECT l.id::text,lm.media_id::text
 FROM academy_enrollments e
 JOIN academy_course_versions v ON v.id=e.version_id
 JOIN academy_modules m ON m.version_id=v.id
 JOIN academy_lessons l ON l.module_id=m.id AND l.kind='VIDEO'
 JOIN academy_lesson_media lm ON lm.lesson_id=l.id
 WHERE e.id=$1::uuid
 ORDER BY l.ordinal
 LIMIT 1`, enrollmentID).Scan(&videoLessonID, &videoMediaID); err != nil {
		t.Fatalf("paid course video assignment missing from refund fixture: %v", err)
	}
	if _, _, _, err = store.AcademyLearnerVideoSource(learner, enrollmentID, videoLessonID, videoMediaID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("refunded entitlement still resolves a learner video source: %v", err)
	}
	if _, err = store.AcademyLearnerCohorts(learner, enrollmentID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("revoked entitlement still disclosed learner cohort schedule: %v", err)
	}
	history, err := store.AcademyMyEnrollments(learner)
	if err != nil {
		t.Fatal(err)
	}
	seenRevoked := false
	for _, entry := range history {
		if entry.ID == enrollmentID {
			seenRevoked = true
			if entry.AccessState != "REVOKED" || entry.State != "COMPLETED" {
				t.Fatalf("refund did not preserve completion history and revoke access: %+v", entry)
			}
		}
	}
	if !seenRevoked {
		t.Fatal("refunded course disappeared from learner's historical enrollment list")
	}
	// Refund must not hide the earned credential or falsely mark the old
	// entitlement active. Certificate state is independent of learning access.
	refundedCertificates, err := store.AcademyMyCertificates(learner)
	if err != nil || len(refundedCertificates) != 1 ||
		refundedCertificates[0].EnrollmentID != enrollmentID ||
		refundedCertificates[0].State != "ACTIVE" ||
		refundedCertificates[0].LearningAccessState != "REVOKED" {
		t.Fatalf("refund erased or misrepresented historical credential: %+v %v", refundedCertificates, err)
	}

	// Exact readback is not a second completion or a way to restore learning.
	exact, err := store.AcademyEnrollmentCertificate(learner, enrollmentID)
	if err != nil || exact.ID != refundedCertificates[0].ID || exact.EnrollmentID != enrollmentID || exact.VersionID == "" ||
		exact.State != "ACTIVE" || exact.LearningAccessState != "REVOKED" || exact.VerificationURL != refundedCertificates[0].VerificationURL {
		t.Fatalf("refund misrepresented exact historical certificate: %+v %v", exact, err)
	}
	var courseID string
	if err = db.QueryRow(`SELECT v.course_id::text FROM academy_enrollments e
 JOIN academy_course_versions v ON v.id=e.version_id WHERE e.id=$1::uuid`, enrollmentID).Scan(&courseID); err != nil {
		t.Fatal(err)
	}
	// A canonical refund must also remove actionable author access, while
	// retaining the immutable course completion and historical gross capture.
	// Gross captured volume is not net author revenue after refund.
	const author = "00000000-0000-0000-0000-00000000b001"
	authorReport, err := store.AcademyAuthorReport(author)
	if err != nil {
		t.Fatalf("author report after canonical refund: %v", err)
	}
	if authorReport.RevenueState != academy.RevenueGrossOnly {
		t.Fatalf("refund was misrepresented as reconciled author revenue: %q", authorReport.RevenueState)
	}
	foundHistoricalCourse := false
	for _, row := range authorReport.Courses {
		if row.CourseID != courseID {
			continue
		}
		foundHistoricalCourse = true
		if row.Enrollments != 1 || row.Completed != 1 || row.ActiveAccess != 0 ||
			row.PendingAssessments != 0 || row.PassedAssessments != 1 {
			t.Fatalf("refunded enrollment inflated actionable author metrics or lost history: %+v", row)
		}
	}
	if !foundHistoricalCourse {
		t.Fatal("refunded completed course disappeared from author history")
	}
	foundHistoricalCapture := false
	for _, capture := range authorReport.GrossCaptures {
		if capture.CourseID != courseID {
			continue
		}
		foundHistoricalCapture = true
		if capture.Currency != "RUB" || capture.CapturedCount != 1 || capture.CapturedGrossMinor != 10000 ||
			capture.ActiveCount != 0 || capture.ActiveGrossMinor != 0 {
			t.Fatalf("refund rewrote historical capture or retained effective captured access: %+v", capture)
		}
	}
	if !foundHistoricalCapture {
		t.Fatal("refunded course lost original canonical capture evidence")
	}
	// A refund must immediately remove the course from the read-only
	// learner catalog projection, without erasing historical completion.
	stillPurchased, err := store.AcademyMyCourseAccess(learner)
	if err != nil {
		t.Fatal(err)
	}
	for _, id := range stillPurchased {
		if id == courseID {
			t.Fatal("refunded course still appears as verified learner access")
		}
	}
	if _, err = store.AcademyEnroll(learner, courseID); !errors.Is(err, academy.ErrEntitlement) {
		t.Fatalf("revoked purchase reopened course enrollment: %v", err)
	}
}
