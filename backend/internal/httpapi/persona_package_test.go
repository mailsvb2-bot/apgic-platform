package httpapi

import (
	"bytes"
	"context"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persona"
	"net/http/httptest"
	"testing"
	"time"
)

type paidPersonaTestStore struct{ personaStoreFake }

func (s *paidPersonaTestStore) ReadPersonaAdmission(_ context.Context, _, policy, owner string) (persona.Admission, error) {
	return persona.Admission{PackageRequired: true, IdentityID: owner, PolicyVersion: policy, AvailableUnits: 2}, nil
}
func (s *paidPersonaTestStore) BeginAvatar(ctx context.Context, id, provider, key, policy string, start persona.Start) (persona.Session, error) {
	session, err := s.personaStoreFake.BeginAvatar(ctx, id, provider, key, policy, start)
	session.PackageBound = true
	s.session.PackageBound = true
	return session, err
}

type paidPersonaTestProvider struct {
	personaProviderFake
	closed int
}

func (p *paidPersonaTestProvider) Close(context.Context, string) error { p.closed++; return nil }
func TestPaidPersonaRejectsDirectProviderLaunchWithoutConsuming(t *testing.T) {
	store := &paidPersonaTestStore{}
	provider := &paidPersonaTestProvider{}
	handler := New(Options{ClientSessionKey: bytes.Repeat([]byte("k"), 32), PersonaStore: store, PersonaProvider: provider, PersonaEnabled: true, PersonaProviderInstanceID: "provider", PersonaPolicyVersion: "package"})
	req := httptest.NewRequest("POST", "/v1/avatar-sessions", bytes.NewBufferString(`{"persona_id":"00000000-0000-0000-0000-000000000201","session_purpose":"LISTEN","mode":"TEXT","language":"ru","style":"CALM","privacy_mode":"PRIVATE_EPHEMERAL"}`))
	req.Header.Set("Idempotency-Key", "package-session-test")
	manager, err := newClientSessionManager(bytes.Repeat([]byte("k"), 32), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	owner := "00000000-0000-0000-0000-000000000311"
	cookie, err := manager.issue(owner)
	if err != nil {
		t.Fatal(err)
	}
	req.AddCookie(cookie)
	req.Header.Set("X-Persona-Package-Identity", owner)
	req.Header.Set("X-Persona-Package-Policy", "package")
	req.Header.Set("X-Persona-Package-Consent", "consume-one")
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 409 || !store.failed || provider.closed != 1 || store.session.State == persona.StateActive || bytes.Contains(rec.Body.Bytes(), []byte("avatar.example")) {
		t.Fatalf("uncontrolled provider transport accepted: %d %s", rec.Code, rec.Body.String())
	}
}
