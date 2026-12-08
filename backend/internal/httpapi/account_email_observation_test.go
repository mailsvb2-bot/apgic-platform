package httpapi

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type observationStore struct {
	accountEmailStore
	send         bool
	observations []struct {
		purpose  string
		accepted bool
	}
}

func (s *observationStore) AccountEmailBudget(context.Context, string, int) (bool, error) {
	return true, nil
}

func (s *observationStore) AccountEmailStart(context.Context, string, string, string, string, string) (bool, error) {
	return s.send, nil
}

func (s *observationStore) AccountEmailResend(context.Context, string, string, string) (string, error) {
	if !s.send {
		return "", errors.New("no pending registration")
	}
	return "test@example.test", nil
}

func (s *observationStore) RecordAccountEmailDelivery(ctx context.Context, purpose string, accepted bool) error {
	if ctx.Err() != nil {
		return ctx.Err()
	}
	s.observations = append(s.observations, struct {
		purpose  string
		accepted bool
	}{purpose, accepted})
	return nil
}

func TestAccountEmailObservesActualDeliveryAttempts(t *testing.T) {
	store := &observationStore{send: true}
	manager, err := newClientSessionManager([]byte(strings.Repeat("S", 32)), nil)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	failDelivery := false
	calls := 0
	registerAccountEmail(mux, store, func(ctx context.Context, email, link string) error {
		calls++
		if failDelivery {
			return errors.New("simulated provider failure")
		}
		return nil
	}, manager, [32]byte{})
	post := func(path, body string, cancelled bool) int {
		t.Helper()
		req := httptest.NewRequest(http.MethodPost, "https://apgic.ru/v1/account/email/"+path, strings.NewReader(body))
		req.Header.Set("Origin", "https://apgic.ru")
		req.Header.Set("Content-Type", "application/json")
		req.AddCookie(&http.Cookie{Name: "__Host-apgic_register", Value: strings.Repeat("a", 43)})
		if cancelled {
			ctx, cancel := context.WithCancel(req.Context())
			cancel()
			req = req.WithContext(ctx)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		return w.Code
	}
	if code := post("register", `{"email":"test@example.test"}`, false); code != 202 {
		t.Fatal(code)
	}
	failDelivery = true
	if code := post("resend", `{}`, true); code != 202 {
		t.Fatal(code)
	}
	failDelivery = false
	if code := post("reset", `{"email":"test@example.test"}`, false); code != 202 {
		t.Fatal(code)
	}
	store.send = false
	if code := post("reset", `{"email":"unknown@example.test"}`, false); code != 202 {
		t.Fatal(code)
	}
	if code := post("resend", `{}`, false); code != 429 {
		t.Fatal(code)
	}
	if calls != 3 || len(store.observations) != 3 {
		t.Fatalf("attempt count: %d observations: %v", calls, store.observations)
	}
	for i, purpose := range []string{"REGISTER", "RESEND", "RESET"} {
		if got := store.observations[i]; got.purpose != purpose || got.accepted != (i != 1) {
			t.Fatalf("observation %d: %+v", i, got)
		}
	}
}
