package httpapi

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type noShowStore struct {
	specialist.Store
	calls []string
}

func (s *noShowStore) ReviewBookingNoShow(_ context.Context, actor, id, responsibility, document, reason, code, state, hash string, revision int64, key [32]byte, now time.Time) error {
	if state != "CONFIRMED" || hash != strings.Repeat("a", 64) || revision != 0 || responsibility != "SPECIALIST" {
		return specialist.ErrSlotConflict
	}
	s.calls = append(s.calls, "review/"+actor+"/"+id)
	return nil
}

func (s *noShowStore) ApproveBookingNoShowRefund(_ context.Context, actor, id, reason, code string, revision int64, key [32]byte, now time.Time) error {
	if revision != 1 {
		return specialist.ErrSlotConflict
	}
	s.calls = append(s.calls, "refund/"+actor+"/"+id)
	return nil
}

func TestNoShowReviewAndRefundRequireSeparateSignedDecisions(t *testing.T) {
	const actor = "00000000-0000-0000-0000-00000000a001"
	const bookingID = "00000000-0000-0000-0000-00000000b301"
	sessions, err := newClientSessionManager([]byte(strings.Repeat("s", 48)), time.Now)
	if err != nil {
		t.Fatal(err)
	}
	cookie, err := sessions.issue(actor)
	if err != nil {
		t.Fatal(err)
	}
	store := &noShowStore{}
	mux := http.NewServeMux()
	registerSpecialistModeration(mux, store, sessions, nil, time.Now, [32]byte{1})
	post := func(action, body string, signed bool, want int) {
		t.Helper()
		r := httptest.NewRequest(http.MethodPost, "/v1/admin/bookings/"+bookingID+"/no-show-"+action, strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set("X-APGIC-Moderation", "decision-v1")
		if signed {
			r.AddCookie(cookie)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != want {
			t.Fatalf("%s: got %d, want %d", action, w.Code, want)
		}
	}
	review := `{"responsibility":"SPECIALIST","document_ref":"ci/attendance","reason":"verified absence","code":"123456","expected_state":"CONFIRMED","expected_revision":0,"source_hash":"` + strings.Repeat("a", 64) + `"}`
	const refund = `{"reason":"reviewed refund","code":"234567","expected_revision":1}`
	post("review", review, false, 401)
	post("refund", refund, false, 401)
	post("review", strings.Replace(review, `"expected_revision":0,`, "", 1), true, 400)
	post("refund", strings.Replace(refund, `,"expected_revision":1`, "", 1), true, 400)
	post("refund", review, true, 400)
	post("review", review, true, 204)
	post("refund", strings.Replace(refund, `"expected_revision":1`, `"expected_revision":0`, 1), true, 409)
	post("refund", refund, true, 204)
	if len(store.calls) != 2 || store.calls[0] != "review/"+actor+"/"+bookingID || store.calls[1] != "refund/"+actor+"/"+bookingID {
		t.Fatalf("unexpected owner calls: %v", store.calls)
	}
}
