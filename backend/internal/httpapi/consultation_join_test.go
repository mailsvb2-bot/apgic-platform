package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/communication"
)

type roomJoinStoreStub struct {
	produced  *communication.JoinPreparation
	writes    int
	failWrite bool
}

func (f *roomJoinStoreStub) PrepareCommunicationJoin(_ context.Context, bookingID, identityID, providerID, policy, key string, now time.Time) (*communication.JoinPreparation, error) {
	if bookingID != journeyBookingID || identityID != journeyIdentityID {
		return nil, nil
	}
	return f.produced, nil
}
func (f *roomJoinStoreStub) RecordCommunicationJoin(_ context.Context, b, i, k string, p communication.JoinPreparation, grant communication.IssuedRoomGrant, now time.Time) error {
	if f.failWrite {
		return errors.New("database down")
	}
	f.writes++
	return nil
}

type roomJoinIssuerStub struct {
	calls      int
	afterIssue func()
}

func (i *roomJoinIssuerStub) IssueRoomJoin(_ context.Context, request communication.CredentialRequest) (communication.IssuedRoomGrant, error) {
	i.calls++
	if i.afterIssue != nil {
		i.afterIssue()
	}
	return communication.IssuedRoomGrant{ProviderCredentialRef: "provider/ref-1", JoinURI: "https://media.example/room/one", ExpiresAt: request.ExpiresAt}, nil
}
func TestConsultationJoinRequiresTrustedPrincipalPolicyAndDurableDecision(t *testing.T) {
	key := []byte("consultation-test-join-long-signed-cookie-secret")
	manager, err := newClientSessionManager(key, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := manager.issue(journeyIdentityID)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().Add(3 * time.Minute)
	store := &roomJoinStoreStub{produced: &communication.JoinPreparation{
		Role: communication.RoleClient, EntitlementVersionID: "entitlement",
		Decision: communication.JoinDecision{Decision: communication.Allow, ReasonCode: communication.ReasonAllowed,
			ProviderInstanceID: "00000000-0000-4000-8000-000000000003",
			PolicyVersion:      "join-v1",
			CredentialRequest: &communication.CredentialRequest{
				ProviderInstanceID: "00000000-0000-4000-8000-000000000003",
				BookingID:          journeyBookingID, IdentityID: journeyIdentityID,
				Role: communication.RoleClient, Scope: "ROOM_JOIN",
				IdempotencyKey: "join-client-idempotent-0001", ExpiresAt: expiry,
			}},
	}}
	issuer := &roomJoinIssuerStub{}
	clock := time.Now
	h := New(Options{ClientSessionKey: key, Now: func() time.Time { return clock() }, ConsultationJoin: ConsultationJoinOptions{
		Store: store, Issuer: issuer,
		ProviderInstanceID: "00000000-0000-4000-8000-000000000003", PolicyVersion: "join-v1",
	}})
	request := func(signed, csrf bool) *httptest.ResponseRecorder {
		req := httptest.NewRequest(http.MethodPost, "/v1/consultations/"+journeyBookingID+"/join", nil)
		if signed {
			req.AddCookie(cookie)
		}
		if csrf {
			req.Header.Set("X-APGIC-Request", "consultation-v1")
		}
		req.Header.Set("Idempotency-Key", "join-client-idempotent-0001")
		result := httptest.NewRecorder()
		h.ServeHTTP(result, req)
		return result
	}
	if resp := request(false, true); resp.Code != http.StatusUnauthorized || issuer.calls != 0 {
		t.Fatalf("anonymous room join issued: %d", resp.Code)
	}
	if resp := request(true, false); resp.Code != http.StatusForbidden || issuer.calls != 0 {
		t.Fatalf("forged HTML form join issued: %d", resp.Code)
	}
	if resp := request(true, true); resp.Code != http.StatusOK || issuer.calls != 1 || store.writes != 1 {
		t.Fatalf("confirmed room join failed: status=%d calls=%d writes=%d body=%s",
			resp.Code, issuer.calls, store.writes, resp.Body.String())
	} else {
		var grant map[string]any
		if err := json.Unmarshal(resp.Body.Bytes(), &grant); err != nil {
			t.Fatal(err)
		}
		if grant["credential_scope"] != "ROOM_JOIN" || grant["join_uri"] != "https://media.example/room/one" {
			t.Fatalf("invalid room grant: %#v", grant)
		}
	}
	// The provider can return after the captured entitlement is revoked. No
	// credential or authorization record may be returned from the stale check.
	original := store.produced
	// A reschedule can leave the short credential TTL unchanged. The exact
	// canonical room window must still be rechecked after provider I/O.
	original.Decision.CredentialRequest.RoomContext = communication.BookingRoomContext{
		TenantScope: "tenant-a", ClientIdentityID: journeyIdentityID, SpecialistIdentityID: "other-specialist",
		StartsAt: expiry, EndsAt: expiry.Add(time.Hour), OpensAt: expiry.Add(-10 * time.Minute), ClosesAt: expiry.Add(time.Hour),
	}
	issuer.afterIssue = func() {
		changed := *original
		changedRequest := *original.Decision.CredentialRequest
		changedRequest.RoomContext.StartsAt = expiry.Add(time.Minute)
		changed.Decision.CredentialRequest = &changedRequest
		store.produced = &changed
	}
	if resp := request(true, true); resp.Code != http.StatusForbidden || store.writes != 1 || strings.Contains(resp.Body.String(), "https://media.example") {
		t.Fatalf("room grant leaked after in-flight booking room change: %d writes=%d %s", resp.Code, store.writes, resp.Body.String())
	}
	store.produced = original
	issuer.afterIssue = func() {
		store.produced = &communication.JoinPreparation{Role: communication.RoleClient,
			Decision: communication.JoinDecision{Decision: communication.Deny, ReasonCode: communication.ReasonEntitlementMissing}}
	}
	if resp := request(true, true); resp.Code != http.StatusForbidden || store.writes != 1 || strings.Contains(resp.Body.String(), "https://media.example") {
		t.Fatalf("room grant leaked after in-flight entitlement revocation: %d writes=%d %s", resp.Code, store.writes, resp.Body.String())
	}
	issuer.afterIssue = nil
	store.produced = original
	issuer.afterIssue = func() { clock = func() time.Time { return time.Now().Add(clientSessionTTL + time.Hour) } }
	if resp := request(true, true); resp.Code != http.StatusUnauthorized || store.writes != 1 || strings.Contains(resp.Body.String(), "https://media.example") {
		t.Fatalf("room grant leaked after in-flight session expiry: %d writes=%d %s", resp.Code, store.writes, resp.Body.String())
	}
	clock = time.Now
	issuer.afterIssue = nil
	store.failWrite = true
	if resp := request(true, true); resp.Code != http.StatusConflict {
		t.Fatalf("room grant leaked despite failed canonical decision: %d", resp.Code)
	} else if strings.Contains(resp.Body.String(), "https://media.example") {
		t.Fatalf("room URL leaked after failed DB persistence: %s", resp.Body.String())
	}
	store.failWrite = false
	store.produced.Decision.Decision = communication.Deny
	store.produced.Decision.ReasonCode = communication.ReasonEntitlementMissing
	store.produced.Decision.CredentialRequest = nil
	n := issuer.calls
	if resp := request(true, true); resp.Code != http.StatusForbidden || issuer.calls != n {
		t.Fatalf("missing entitlement did not block issuer: %d calls=%d", resp.Code, issuer.calls)
	}
}

type activatingRoomJoinStub struct {
	roomJoinIssuerStub
	activate func() error
}

func (i *activatingRoomJoinStub) ActivateRoomAdmission(_ context.Context, _ communication.CredentialRequest, _ communication.IssuedRoomGrant) error {
	return i.activate()
}

func TestConsultationAdmissionRequiresCommitAndCurrentAuthority(t *testing.T) {
	key := []byte("consultation-activation-test-long-signed-cookie-secret")
	manager, err := newClientSessionManager(key, time.Now)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := manager.issue(journeyIdentityID)
	if err != nil {
		t.Fatal(err)
	}
	expiry := time.Now().UTC().Add(3 * time.Minute)
	provider := "00000000-0000-4000-8000-000000000003"
	original := &communication.JoinPreparation{Role: communication.RoleSpecialist, EntitlementVersionID: "entitlement",
		Decision: communication.JoinDecision{Decision: communication.Allow, ProviderInstanceID: provider, PolicyVersion: "join-v1",
			CredentialRequest: &communication.CredentialRequest{ProviderInstanceID: provider, BookingID: journeyBookingID, IdentityID: journeyIdentityID,
				Role: communication.RoleSpecialist, Scope: "ROOM_JOIN", IdempotencyKey: "join-specialist-0001", ExpiresAt: expiry,
				RoomContext: communication.BookingRoomContext{TenantScope: "tenant-a", ClientIdentityID: "client-a", SpecialistIdentityID: journeyIdentityID,
					StartsAt: expiry, EndsAt: expiry.Add(time.Hour), OpensAt: expiry.Add(-10 * time.Minute), ClosesAt: expiry.Add(time.Hour)}}}}
	store := &roomJoinStoreStub{produced: original, failWrite: true}
	activations := 0
	issuer := &activatingRoomJoinStub{activate: func() error {
		activations++
		if store.writes == 0 {
			t.Error("activation preceded durable authorization")
		}
		store.produced = &communication.JoinPreparation{Role: communication.RoleSpecialist,
			Decision: communication.JoinDecision{Decision: communication.Deny, ReasonCode: communication.ReasonEntitlementMissing}}
		return nil
	}}
	h := New(Options{ClientSessionKey: key, ConsultationJoin: ConsultationJoinOptions{Store: store, Issuer: issuer, ProviderInstanceID: provider, PolicyVersion: "join-v1"}})
	request := func() *httptest.ResponseRecorder {
		r := httptest.NewRequest(http.MethodPost, "/v1/consultations/"+journeyBookingID+"/join", nil)
		r.AddCookie(cookie)
		r.Header.Set("X-APGIC-Request", "consultation-v1")
		r.Header.Set("Idempotency-Key", "join-specialist-0001")
		w := httptest.NewRecorder()
		h.ServeHTTP(w, r)
		return w
	}
	if w := request(); w.Code != http.StatusConflict || activations != 0 {
		t.Fatalf("uncommitted grant reached admission: %d / %d", w.Code, activations)
	}
	store.failWrite = false
	if w := request(); w.Code != http.StatusForbidden || activations != 1 || strings.Contains(w.Body.String(), "https://media.example") {
		t.Fatalf("revocation during admission leaked credential: %d / %d", w.Code, activations)
	}
	store.produced = original
	issuer.activate = func() error { activations++; return nil }
	if w := request(); w.Code != http.StatusOK || activations != 2 || !strings.Contains(w.Body.String(), "https://media.example") {
		t.Fatalf("committed current specialist cannot enter live room: %d / %d", w.Code, activations)
	}
}
