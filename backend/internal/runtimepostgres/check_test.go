package runtimepostgres

import (
	"context"
	"os"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/audit"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/ledger"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

func TestRequiresDatabaseOnlyForRuntimeEnvironments(t *testing.T) {
	for _, value := range []string{"STAGING", "staging", "PRODUCTION", " production "} {
		if !RequiresDatabase(value) {
			t.Fatalf("%q must require database", value)
		}
	}
	for _, value := range []string{"", "CI", "DEV", "LOCAL"} {
		if RequiresDatabase(value) {
			t.Fatalf("%q must not require database", value)
		}
	}
}

func TestRequiredCanonicalTablesAndIndexesAreStable(t *testing.T) {
	wantTables := map[string]bool{
		"identities": true, "identity_roles": true, "client_installations": true, "notification_intents": true, "notification_deliveries": true, "notification_push_dispatches": true, "notification_email_dispatches": true, "client_mutation_records": true, "help_intents": true, "client_personal_preferences": true, "client_personal_check_ins": true,
		"growth_links": true, "growth_touches": true, "growth_intent_attribution": true, "growth_hold_attribution": true,
		"outbox_events": true, "audit_records": true, "consent_records": true, "ledger_entries": true,
		"booking_slots": true, "booking_holds": true, "bookings": true,
		"consultation_sessions": true, "consultation_lifecycle_facts": true,
		"consultation_participant_readiness": true, "consultation_client_outcomes": true,
		"specialist_profiles": true, "specialist_capabilities": true,
		"specialist_evidence": true, "qualification_evaluations": true,
		"specialist_publications": true, "organization_ownerships": true,
		"finance_commission_rules": true, "finance_provider_execution_profiles": true,
		"finance_commission_snapshots": true, "finance_settlement_holds": true,
		"finance_settlement_retry_schedule":  true,
		"bank_refund_notification_recovery":  true,
		"bank_refund_readback_schedule":      true,
		"bank_capture_notification_recovery": true,
		"bank_capture_readback_schedule":     true,
		"bank_reference_recovery":            true,
		"bank_deal_bindings":                 true,
		"finance_settlement_instructions":    true, "finance_provider_evidence": true,
		"finance_payout_decisions": true, "finance_reconciliation_runs": true,
		"finance_reconciliation_results": true, "finance_reconciliation_discrepancies": true,
		"finance_dispute_effects": true, "finance_operator_grants": true,
		"finance_operator_grant_revocations": true, "finance_discrepancy_resolutions": true, "finance_provider_stream_cursors": true,
		"academy_media_playback_facts": true, "academy_video_provider_certifications": true,
	}
	if len(requiredTables) != len(wantTables) {
		t.Fatalf("required tables = %v", requiredTables)
	}
	for _, table := range requiredTables {
		if !wantTables[table] {
			t.Fatalf("unexpected required table %q", table)
		}
	}
	wantIndexes := map[string]bool{
		"ledger_entries_economic_event_ref_unique":      true,
		"client_installations_active_push_endpoint_idx": true,
	}
	if len(requiredIndexes) != len(wantIndexes) {
		t.Fatalf("required indexes = %v", requiredIndexes)
	}
	for _, index := range requiredIndexes {
		if !wantIndexes[index] {
			t.Fatalf("unexpected required index %q", index)
		}
	}
	wantColumns := map[requiredColumn]bool{
		{table: "client_mutation_records", column: "correlation_id"}: true,
		{table: "client_mutation_records", column: "failure_code"}:   true,
	}
	if len(requiredColumns) != len(wantColumns) {
		t.Fatalf("required columns = %v", requiredColumns)
	}
	for _, column := range requiredColumns {
		if !wantColumns[column] {
			t.Fatalf("unexpected required column %#v", column)
		}
	}
	wantProcedures := map[string]bool{
		"public.apgic_claim_client_mutation(uuid,uuid,text,text,text,text,timestamptz)": true,
	}
	if len(requiredProcedures) != len(wantProcedures) {
		t.Fatalf("required procedures = %v", requiredProcedures)
	}
	for _, procedure := range requiredProcedures {
		if !wantProcedures[procedure] {
			t.Fatalf("unexpected required procedure %q", procedure)
		}
	}
}

func TestLedgerStorePersistsAndReplays(t *testing.T) {
	databaseURL := os.Getenv("APGIC_LEDGER_STORE_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("integration database not configured")
	}
	store, err := Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	id, err := ledger.NewPersistentID()
	if err != nil {
		t.Fatal(err)
	}
	entry := ledger.Entry{
		ID:                  id,
		DebitAccountRef:     "external-provider/integration/settlement",
		CreditAccountRef:    "identity/integration-specialist",
		AmountMinor:         4321,
		Currency:            "rub",
		ProviderEvidenceRef: "integration/provider-event-1",
		EconomicEventRef:    "integration/order-1",
		CorrelationID:       "integration/correlation-1",
		OccurredAt:          time.Now().UTC().Truncate(time.Microsecond),
	}
	persisted, err := store.AppendLedgerEntry(entry)
	if err != nil {
		t.Fatal(err)
	}
	if persisted.ID != id {
		t.Fatalf("insert returned persisted id %q want %q", persisted.ID, id)
	}
	entries, err := store.LedgerEntries()
	if err != nil {
		t.Fatal(err)
	}
	var found *ledger.Entry
	for i := range entries {
		if entries[i].ID == id {
			found = &entries[i]
			break
		}
	}
	if found == nil {
		t.Fatalf("persisted ledger entry %s not replayed", id)
	}
	if found.AmountMinor != 4321 || found.Currency != "RUB" ||
		found.ProviderEvidenceRef != entry.ProviderEvidenceRef ||
		found.EconomicEventRef != entry.EconomicEventRef {
		t.Fatalf("persisted ledger entry mismatch: %#v", found)
	}
	reconciliation, err := ledger.Reconcile(entries)
	if err != nil {
		t.Fatal(err)
	}
	if reconciliation.EntryCount != len(entries) {
		t.Fatalf("reconciliation entry count=%d rows=%d", reconciliation.EntryCount, len(entries))
	}

	retryID, err := ledger.NewPersistentID()
	if err != nil {
		t.Fatal(err)
	}
	retry := entry
	retry.ID = retryID
	retry.OccurredAt = entry.OccurredAt.Add(time.Second)
	persistedRetry, err := store.AppendLedgerEntry(retry)
	if err != nil {
		t.Fatalf("idempotent retry must succeed: %v", err)
	}
	if persistedRetry.ID != id {
		t.Fatalf("idempotent retry returned non-persisted id %q want %q", persistedRetry.ID, id)
	}
	entries, err = store.LedgerEntries()
	if err != nil {
		t.Fatal(err)
	}
	eventCount := 0
	for _, candidate := range entries {
		if candidate.EconomicEventRef == entry.EconomicEventRef {
			eventCount++
		}
	}
	if eventCount != 1 {
		t.Fatalf("idempotent retry created %d rows for %s", eventCount, entry.EconomicEventRef)
	}

	collision := retry
	collision.AmountMinor++
	if _, err := store.AppendLedgerEntry(collision); err == nil {
		t.Fatal("same economic event with different financial effect must fail")
	}

	if _, err := store.db.Exec("DROP INDEX ledger_entries_economic_event_ref_unique"); err != nil {
		t.Fatal(err)
	}
	indexRestored := false
	defer func() {
		if !indexRestored {
			_, _ = store.db.Exec(`CREATE UNIQUE INDEX IF NOT EXISTS ledger_entries_economic_event_ref_unique
				ON ledger_entries (economic_event_ref)
				WHERE economic_event_ref IS NOT NULL`)
		}
	}()
	if err := store.Ready(context.Background()); err == nil {
		t.Fatal("readiness must fail when ledger idempotency index is missing")
	}
	if _, err := store.db.Exec(`CREATE UNIQUE INDEX ledger_entries_economic_event_ref_unique
		ON ledger_entries (economic_event_ref)
		WHERE economic_event_ref IS NOT NULL`); err != nil {
		t.Fatal(err)
	}
	indexRestored = true
	if err := store.Ready(context.Background()); err != nil {
		t.Fatalf("readiness must recover after idempotency index restore: %v", err)
	}
}

func TestAuditAppenderPersistsAuthorizationEvidence(t *testing.T) {
	databaseURL := os.Getenv("APGIC_AUDIT_STORE_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("audit integration database not configured")
	}
	store, err := Open(context.Background(), databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()

	id, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC().Truncate(time.Microsecond)
	record, err := audit.New(audit.Record{
		ID:            id,
		ActorID:       "integration-principal",
		Action:        "authorization.decision",
		Scope:         "org-a",
		ResourceRef:   "tenant/org-b/resource/private-resource",
		NewState:      []byte(`{"decision":"DENY","reason_code":"AUTH_CROSS_TENANT_DENY"}`),
		Reason:        "AUTH_CROSS_TENANT_DENY",
		PolicyVersion: "authz-policy-v1",
		OccurredAt:    now,
		CorrelationID: "integration-authz-correlation",
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Append(record); err != nil {
		t.Fatal(err)
	}

	var actorID, action, scope, resourceRef, reason, policyVersion, correlationID string
	var newState string
	var occurredAt time.Time
	if err := store.db.QueryRow(
		`SELECT actor_id, action, scope, resource_ref, new_state::text, reason,
		        policy_version, correlation_id, occurred_at
		 FROM audit_records
		 WHERE id = $1::uuid`,
		id,
	).Scan(
		&actorID, &action, &scope, &resourceRef, &newState, &reason,
		&policyVersion, &correlationID, &occurredAt,
	); err != nil {
		t.Fatal(err)
	}
	if actorID != record.ActorID || action != record.Action || scope != record.Scope ||
		resourceRef != record.ResourceRef || reason != record.Reason ||
		policyVersion != record.PolicyVersion || correlationID != record.CorrelationID ||
		newState == "" || !occurredAt.Equal(record.OccurredAt) {
		t.Fatalf("persisted audit evidence mismatch: actor=%q action=%q scope=%q resource=%q state=%q reason=%q policy=%q correlation=%q occurred_at=%s",
			actorID, action, scope, resourceRef, newState, reason, policyVersion, correlationID, occurredAt)
	}
	// Canonical authorization evidence is append-only; assert the database guard without cleanup.
	if _, err := store.db.Exec("DELETE FROM audit_records WHERE id = $1::uuid", id); err == nil {
		t.Fatal("canonical audit evidence hard delete must be rejected")
	}
}
