package httpapi

import (
	"bytes"
	"context"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persona"
	"net/http/httptest"
	"testing"
)

type paidPersonaTestStore struct{ personaStoreFake }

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
	rec := httptest.NewRecorder()
	handler.ServeHTTP(rec, req)
	if rec.Code != 409 || !store.failed || provider.closed != 1 || store.session.State == persona.StateActive || bytes.Contains(rec.Body.Bytes(), []byte("avatar.example")) {
		t.Fatalf("uncontrolled provider transport accepted: %d %s", rec.Code, rec.Body.String())
	}
}
