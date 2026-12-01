package httpapi

import (
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func registerSpecialistSchedule(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionConfigErr error) {
	schedule, ok := store.(specialist.ScheduleStore)
	if !ok {
		return
	}
	mux.HandleFunc("PATCH /v1/specialist/slots/{id}", func(w http.ResponseWriter, r *http.Request) {
		owner, valid := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !valid {
			return
		}
		var body struct {
			StartsAt time.Time `json:"starts_at"`
			EndsAt   time.Time `json:"ends_at"`
		}
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 4096))
		decoder.DisallowUnknownFields()
		if decoder.Decode(&body) != nil || decoder.Decode(new(any)) != io.EOF || body.StartsAt.IsZero() || body.EndsAt.IsZero() {
			writeBookableSupplyFailure(w, r, specialist.ErrSlotInvalid)
			return
		}
		if err := schedule.ChangeUnusedSlot(r.Context(), owner, r.PathValue("id"), &body.StartsAt, &body.EndsAt); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("DELETE /v1/specialist/slots/{id}", func(w http.ResponseWriter, r *http.Request) {
		owner, valid := trustedClientIdentity(w, r, sessions, sessionConfigErr, "")
		if !valid {
			return
		}
		if err := schedule.ChangeUnusedSlot(r.Context(), owner, r.PathValue("id"), nil, nil); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusNoContent)
	})
}
