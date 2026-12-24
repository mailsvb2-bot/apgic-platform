package httpapi

import (
	"context"
	"database/sql"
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
	after    func()
	extraTTL time.Duration
}

func (i *durableConsultationIssuer) IssueRoomJoin(_ context.Context, req communication.CredentialRequest) (communication.IssuedRoomGrant, error) {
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
	api := New(Options{ClientSessionKey: secret, ConsultationJoin: ConsultationJoinOptions{Store: store, Issuer: issuer, ProviderInstanceID: provider, PolicyVersion: policy}})
	request := func(key string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/consultations/"+booking+"/join", nil)
		r.AddCookie(cookie)
		r.Header.Set("X-APGIC-Request", "consultation-v1")
		r.Header.Set("Idempotency-Key", key)
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	authorizedKey := "authorized-" + id()
	for _, binding := range [][2]string{{booking, id()}, {id(), client}} {
		if candidate, e := store.PrepareCommunicationJoin(ctx, binding[0], binding[1], provider, policy, authorizedKey, time.Now().UTC()); candidate != nil || e != nil {
			t.Fatalf("foreign or missing booking divulged room authorization: %+v %v", candidate, e)
		}
	}
	if probe, e := store.PrepareCommunicationJoin(ctx, booking, client, provider, policy, authorizedKey, time.Now().UTC()); e != nil || probe == nil || probe.Decision.Decision != communication.Allow {
		t.Fatalf("canonical PostgreSQL room preparation: %+v %v", probe, e)
	}
	for n := 0; n < 2; n++ {
		w := request(authorizedKey)
		if w.Code != http.StatusOK || !strings.Contains(w.Body.String(), "https://media.example/synthetic-room") {
			t.Fatalf("valid participant grant (replay=%d) failed status=%d body=%s", n, w.Code, w.Body.String())
		}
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
}
