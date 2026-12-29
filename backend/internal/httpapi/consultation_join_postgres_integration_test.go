package httpapi

import (
	"context"
	"database/sql"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/runtimepostgres"
)

type durableConsultationIssuer struct {
	grants   map[string]communication.IssuedRoomGrant
	calls    int
	after    func()
	extraTTL time.Duration
}

func (i *durableConsultationIssuer) IssueRoomJoin(_ context.Context, req communication.CredentialRequest) (communication.IssuedRoomGrant, error) {
	i.calls++
	if grant, ok := i.grants[req.IdempotencyKey]; ok {
		return grant, nil
	}
	grant := communication.IssuedRoomGrant{ProviderCredentialRef: "synthetic/" + req.IdempotencyKey, JoinURI: "https://media.example/synthetic-room", ExpiresAt: req.ExpiresAt.Add(i.extraTTL)}
	i.grants[req.IdempotencyKey] = grant
	if i.after != nil {
		i.after()
	}
	return grant, nil
}

// Real signed HTTP session and PostgreSQL owner. Only the external media issuer
// is simulated. The fixture uses an isolated database and no real payment.
func TestConsultationJoinRechecksPostgresEntitlementAfterProviderDelay(t *testing.T) {
	dsn := os.Getenv("APGIC_CONSULTATION_JOIN_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated consultation access database not configured")
	}
	ctx := context.Background()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	store, err := runtimepostgres.Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	exec := func(query string, args ...any) {
		t.Helper()
		if _, e := db.ExecContext(ctx, query, args...); e != nil {
			t.Fatal(e)
		}
	}
	client, specialist, slot, hold, booking, entitlement, provider := id(), id(), id(), id(), id(), id(), id()
	policy := "ci-room-" + id()
	stamp := time.Now().UTC().Truncate(time.Microsecond)
	exec(`INSERT INTO identities(id) VALUES($1),($2)`, client, specialist)
	exec(`INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive) VALUES($1,$2,'tenant/r3-join-test',$3,$4,true)`, slot, specialist, stamp.Add(10*time.Minute), stamp.Add(40*time.Minute))
	exec(`SELECT * FROM apgic_acquire_slot_hold($1,$2,$3,$4,$5)`, hold, slot, client, stamp.Add(5*time.Minute), stamp)
	exec(`SELECT * FROM apgic_create_booking_from_hold($1,$2,$3)`, booking, hold, stamp.Add(time.Millisecond))
	exec(`UPDATE bookings SET state='CONFIRMED',updated_at=$2 WHERE id=$1`, booking, stamp.Add(2*time.Millisecond))
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'COMMUNICATION_PROVIDER','CI_ROOM_JOIN','ACTIVE',$2)`, provider, "secret://isolated-ci-room/"+provider)
	exec(`INSERT INTO communication_access_policy_versions(version,join_early_seconds,join_late_seconds,max_credential_ttl_seconds,created_at) VALUES($1,900,60,300,$2)`, policy, stamp)
	exec(`INSERT INTO booking_access_entitlement_versions(id,booking_id,identity_id,role,state,basis_ref,policy_version,effective_from,expires_at,created_at) VALUES($1,$2,$3,'CLIENT','ACTIVE','ci-entitlement',$4,$5,$6,$5)`, entitlement, booking, client, policy, stamp, stamp.Add(time.Hour))
	for _, actor := range []string{client, specialist} {
		if _, e := store.ConfirmConsultationReady(ctx, booking, actor, time.Now().UTC()); e != nil {
			t.Fatal(e)
		}
	}
	secret := []byte("local-consultation-signed-session-test-00001")
	manager, e := newClientSessionManager(secret, time.Now)
	if e != nil {
		t.Fatal(e)
	}
	cookie, e := manager.issue(client)
	if e != nil {
		t.Fatal(e)
	}
	issuer := &durableConsultationIssuer{grants: map[string]communication.IssuedRoomGrant{}}
	requestWith := func(key, providerID, policyVersion string) *httptest.ResponseRecorder {
		api := New(Options{ClientSessionKey: secret, ConsultationJoin: ConsultationJoinOptions{Store: store, Issuer: issuer, ProviderInstanceID: providerID, PolicyVersion: policyVersion}})
		r := httptest.NewRequest(http.MethodPost, "/v1/consultations/"+booking+"/join", nil)
		r.AddCookie(cookie)
		r.Header.Set("X-APGIC-Request", "consultation-v1")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	request := func(key string) *httptest.ResponseRecorder { return requestWith(key, provider, policy) }
	alternate := id()
	exec(`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1,'COMMUNICATION_PROVIDER','CI_ROOM_JOIN_ALT','ACTIVE',$2)`, alternate, "secret://isolated-ci-room/"+alternate)
	alternatePolicy := "ci-room-" + id()
	exec(`INSERT INTO communication_access_policy_versions(version,join_early_seconds,join_late_seconds,max_credential_ttl_seconds,created_at) VALUES($1,900,60,300,$2)`, alternatePolicy, stamp)
	alternateKey := "alternate-in-flight-" + id()
	// A second independent provider could finish an initial preparation
	// before the first committed room grant establishes provider affinity.
	alternateGrant, e := store.PrepareCommunicationJoin(ctx, booking, client, alternate, policy, alternateKey, time.Now().UTC())
	if e != nil || alternateGrant == nil || alternateGrant.Decision.Decision != communication.Allow {
		t.Fatalf("initial alternate preparation: %+v %v", alternateGrant, e)
	}
	authorizedKey := "authorized-" + id()
	for _, binding := range [][2]string{{booking, id()}, {id(), client}} {
		if candidate, e := store.PrepareCommunicationJoin(ctx, binding[0], binding[1], provider, policy, authorizedKey, time.Now().UTC()); candidate != nil || e != nil {
			t.Fatalf("foreign or missing booking divulged room authorization: %+v %v", candidate, e)
		}
	}
	if probe, e := store.PrepareCommunicationJoin(ctx, booking, client, provider, policy, authorizedKey, time.Now().UTC()); e != nil || probe == nil || probe.Decision.Decision != communication.Allow {
		t.Fatalf("canonical PostgreSQL room preparation: %+v %v", probe, e)
	} else {
		expected := communication.BookingRoomContext{
			TenantScope: "tenant/r3-join-test", ClientIdentityID: client, SpecialistIdentityID: specialist,
			StartsAt: stamp.Add(10 * time.Minute), EndsAt: stamp.Add(40 * time.Minute),
			OpensAt: stamp.Add(-5 * time.Minute), ClosesAt: stamp.Add(41 * time.Minute),
		}
		prepared := probe.Decision.CredentialRequest.RoomContext
		providerRequest, err := probe.ProviderRequest()
		if err != nil || !prepared.Equal(expected) || !providerRequest.RoomContext.Equal(expected) ||
			!prepared.ValidFor(client, communication.RoleClient) {
			t.Fatalf("room context not bound to canonical PostgreSQL booking: %v", err)
		}
	}
	for n := 0; n < 2; n++ {
		w := request(authorizedKey)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "https://media.example/synthetic-room") {
			t.Fatalf("valid participant grant (replay=%d) failed status=%d body=%s", n, w.Code, w.Body.String())
		}
	}
	// The first committed room grant binds the private consultation, including
	// before the provider sends its initial lifecycle event. New requests and a
	// stale first preparation must not create a second room.
	beforeCalls := issuer.calls
	if response := requestWith(alternateKey, alternate, policy); response.Code != http.StatusForbidden ||
		!strings.Contains(response.Body.String(), "COMM_JOIN_PROVIDER_ROUTE_MISMATCH") || issuer.calls != beforeCalls {
		t.Fatalf("second room provider was contacted: %d %s", response.Code, response.Body.String())
	}
	if e := store.RecordCommunicationJoin(ctx, booking, client, alternateKey, *alternateGrant,
		communication.IssuedRoomGrant{ProviderCredentialRef: "synthetic/alternate", JoinURI: "https://media.example/synthetic-room", ExpiresAt: alternateGrant.Decision.CredentialRequest.ExpiresAt},
		time.Now().UTC()); !errors.Is(e, communication.ErrRoomGrantConflict) {
		t.Fatalf("stale alternate grant committed: %v", e)
	}
	if response := requestWith(authorizedKey, provider, alternatePolicy); response.Code != http.StatusForbidden ||
		!strings.Contains(response.Body.String(), "COMM_JOIN_AUTHORITY_CHANGED") || issuer.calls != beforeCalls {
		t.Fatalf("different policy reused public join key: %d %s", response.Code, response.Body.String())
	}
	// A provider cannot extend the original authorized TTL merely because the
	// subsequent authority check takes place later.
	issuer.extraTTL = time.Millisecond
	issuer.after = func() { time.Sleep(5 * time.Millisecond) }
	overlongKey := "overlong-" + id()
	if response := request(overlongKey); response.Code != http.StatusForbidden || strings.Contains(response.Body.String(), "https://media.example") {
		t.Fatalf("overlong issuer grant escaped original TTL: %d %s", response.Code, response.Body.String())
	}
	issuer.extraTTL = 0
	revocation := id()
	issuer.after = func() {
		exec(`INSERT INTO booking_access_entitlement_versions(id,booking_id,identity_id,role,state,basis_ref,policy_version,supersedes_id,effective_from,expires_at,created_at) VALUES($1,$2,$3,'CLIENT','REVOKED','ci-revocation',$4,$5,clock_timestamp(),$6,clock_timestamp())`, revocation, booking, client, policy, entitlement, stamp.Add(time.Hour))
	}
	revokedKey := "revoked-" + id()
	w := request(revokedKey)
	if w.Code != http.StatusForbidden || strings.Contains(w.Body.String(), "https://media.example") || !strings.Contains(w.Body.String(), "COMM_JOIN_AUTHORITY_CHANGED") {
		t.Fatalf("revocation during issuer was not enforced status=%d body=%s", w.Code, w.Body.String())
	}
	// A cached provider grant from the revoked request exists, but no
	// APGIC authorization was committed. Reinstatement must issue a fresh
	// provider credential; an earlier committed public key cannot change
	// its original entitlement authority.
	issuer.after = nil
	countBefore := len(issuer.grants)
	reinstated := id()
	exec(`INSERT INTO booking_access_entitlement_versions(id,booking_id,identity_id,role,state,basis_ref,policy_version,supersedes_id,effective_from,expires_at,created_at)
        VALUES($1,$2,$3,'CLIENT','ACTIVE','ci-reinstatement',$4,$5,clock_timestamp(),$6,clock_timestamp())`,
		reinstated, booking, client, policy, revocation, stamp.Add(time.Hour))
	if response := request(authorizedKey); response.Code != http.StatusForbidden || len(issuer.grants) != countBefore ||
		strings.Contains(response.Body.String(), "https://media.example") {
		t.Fatalf("committed old authorization replayed after reinstatement: %d %s", response.Code, response.Body.String())
	}
	if response := request(revokedKey); response.Code != http.StatusOK || len(issuer.grants) != countBefore+1 {
		t.Fatalf("fresh authority did not obtain separate grant: %d %s", response.Code, response.Body.String())
	}
	var authorized, revoked int
	if e := db.QueryRowContext(ctx, `SELECT count(*) FILTER(WHERE idempotency_key=$2),count(*) FILTER(WHERE idempotency_key IN ($3,$4)) FROM communication_join_authorizations WHERE booking_id=$1`, booking, authorizedKey, revokedKey, overlongKey).Scan(&authorized, &revoked); e != nil || authorized != 1 || revoked != 1 {
		t.Fatalf("durable issued/revoked grants=%d/%d err=%v", authorized, revoked, e)
	}
	var committedEntitlement string
	if e := db.QueryRowContext(ctx, `SELECT entitlement_version_id::text FROM communication_join_authorizations WHERE booking_id=$1 AND idempotency_key=$2`,
		booking, revokedKey).Scan(&committedEntitlement); e != nil || committedEntitlement != reinstated {
		t.Fatalf("reinstatement not bound to exact durable version: %s %v", committedEntitlement, e)
	}
	// A legacy mixed-provider grant history without a session has no safe
	// owner to choose silently. Preserve the existing rows, but fail closed
	// until the canonical lifecycle establishes the actual provider route.
	exec(`INSERT INTO communication_join_authorizations(id,booking_id,identity_id,role,provider_instance_id,policy_version,entitlement_version_id,decision,reason_code,
	    credential_scope,provider_credential_ref,credential_expires_at,idempotency_key,decided_at)
	    VALUES($1,$2,$3,'CLIENT',$4,$5,$6,'ALLOW','COMM_JOIN_ALLOWED','ROOM_JOIN',$7,$8,$9,$10)`,
		id(), booking, client, alternate, policy, reinstated, "synthetic/legacy-mixed", time.Now().Add(time.Minute), "legacy-mixed-"+id(), time.Now().UTC())
	beforeCalls = issuer.calls
	if response := request("ambiguous-" + id()); response.Code != http.StatusForbidden ||
		!strings.Contains(response.Body.String(), "COMM_JOIN_PROVIDER_ROUTE_MISMATCH") || issuer.calls != beforeCalls {
		t.Fatalf("ambiguous historical room chosen automatically: %d %s", response.Code, response.Body.String())
	}
	// Lifecycle and recovery are still canonical, not manufactured by an
	// HTTP room response. These synthetic facts exercise the existing SQL
	// lifecycle owner and its real guards on the isolated database.
	sessionID := id()
	factAt := time.Now().UTC().Truncate(time.Microsecond)
	exec(`INSERT INTO consultation_sessions(id,booking_id,client_identity_id,specialist_identity_id,provider_instance_id,state,created_at,updated_at)
	    VALUES($1,$2,$3,$4,$5,'SCHEDULED',$6,$6)`, sessionID, booking, client, specialist, provider, factAt)
	fact := func(kind, role string, identity any) string {
		factAt = factAt.Add(time.Microsecond)
		factID := id()
		exec(`INSERT INTO consultation_lifecycle_facts(id,session_id,fact_type,role,identity_id,provider_instance_id,provider_reference,evidence_ref,idempotency_key,occurred_at)
	        VALUES($1,$2,$3,$4,$5,$6,$7,$7,$7,$8)`, factID, sessionID, kind, role, identity, provider, "synthetic/"+factID, factAt)
		return factID
	}
	fact("JOINED", "CLIENT", client)
	fact("JOINED", "SPECIALIST", specialist)
	fact("STARTED", "SYSTEM", nil)
	recoverySource := fact("RECOVERY_STARTED", "SYSTEM", nil)
	// Preserve the existing recovery owner: an alternate provider becomes
	// reachable only on a persisted fallback decision from this session.
	fallbackKey := "fallback-" + id()
	if response := requestWith(fallbackKey, alternate, policy); response.Code != http.StatusForbidden || !strings.Contains(response.Body.String(), "COMM_JOIN_PROVIDER_ROUTE_MISMATCH") {
		t.Fatalf("unapproved fallback accepted: %d %s", response.Code, response.Body.String())
	}
	exec(`INSERT INTO consultation_recovery_decisions(id,session_id,source_fact_id,policy_version,action,target_provider_instance_id,reason_code,decided_at)
	    VALUES($1,$2,$3,$4,'FALLBACK_PROVIDER',$5,'CI_FALLBACK',$6)`, id(), sessionID, recoverySource, policy, alternate, factAt)
	if response := requestWith(fallbackKey, alternate, policy); response.Code != http.StatusOK {
		t.Fatalf("durable fallback denied: %d %s", response.Code, response.Body.String())
	}
	// A terminal fact racing a provider response must deny exposure, and
	// later requests must be blocked before issuing any new external grant.
	issuer.after = func() { fact("TECHNICAL_FAILURE", "SYSTEM", nil) }
	terminalKey := "terminal-" + id()
	if response := request(terminalKey); response.Code != http.StatusForbidden ||
		!strings.Contains(response.Body.String(), "COMM_JOIN_AUTHORITY_CHANGED") || strings.Contains(response.Body.String(), "https://media.example") {
		t.Fatalf("terminal transition did not stop in-flight grant: %d %s", response.Code, response.Body.String())
	}
	issuer.after = nil
	beforeCalls = issuer.calls
	if response := request("after-terminal-" + id()); response.Code != http.StatusForbidden ||
		!strings.Contains(response.Body.String(), "COMM_BOOKING_NOT_JOINABLE") || issuer.calls != beforeCalls {
		t.Fatalf("known terminal session contacted issuer: %d %s", response.Code, response.Body.String())
	}
	if ready, e := store.ConfirmConsultationReady(ctx, booking, client, time.Now().UTC()); ready != nil || !errors.Is(e, runtimepostgres.ErrConsultationNotReady) {
		t.Fatalf("terminal confirmed booking accepted stale readiness: %+v %v", ready, e)
	}
	var terminalGrants int
	if e := db.QueryRowContext(ctx, `SELECT count(*) FROM communication_join_authorizations WHERE booking_id=$1 AND idempotency_key=$2`, booking, terminalKey).Scan(&terminalGrants); e != nil || terminalGrants != 0 {
		t.Fatalf("terminal credential recorded: %d %v", terminalGrants, e)
	}

}
