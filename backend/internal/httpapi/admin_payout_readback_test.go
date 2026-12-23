package httpapi

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type payoutReadbackStore struct {
	specialist.Store
	calls  []string
	result json.RawMessage
	err    error
}

func (s *payoutReadbackStore) PlatformAdminPayoutReadback(_ context.Context, actor, id string) (json.RawMessage, error) {
	s.calls = append(s.calls, actor+"/"+id)
	return s.result, s.err
}

func TestAdminExactPayoutReadbackUsesTrustedIdentityAndNoCache(t *testing.T) {
	const actor = "00000000-0000-0000-0000-00000000a001"
	const id = "00000000-0000-0000-0000-00000000b301"
	sessions, err := newClientSessionManager([]byte(strings.Repeat("s", 48)), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := sessions.issue(actor)
	if err != nil {
		t.Fatal(err)
	}
	store := &payoutReadbackStore{}
	mux := http.NewServeMux()
	registerSpecialistModeration(mux, store, sessions, nil, time.Now, [32]byte{1})
	get := func(path string, signed bool, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodGet, "/v1/admin/finance/payouts/"+path, nil)
		if signed {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want || w.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("got %d %q wanted %d: %s", w.Code, w.Header().Get("Cache-Control"), want, w.Body.String())
		}
	}
	get(id, false, 401)
	get("bad", true, 400)
	store.err = specialist.ErrOfferNotAuthorized
	get(id, true, 403)
	store.err = nil
	get(id, true, 404)
	store.result = json.RawMessage(`{"instruction_id":"` + id + `"}`)
	get(id, true, 200)
	if len(store.calls) != 3 {
		t.Fatalf("unexpected owner calls: %v", store.calls)
	}
	for _, call := range store.calls {
		if call != actor+"/"+id {
			t.Fatal(call)
		}
	}
}
