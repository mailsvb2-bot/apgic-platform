package httpapi

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Explicit null means no saved policy was observed. Omission, unknown keys
// or a malformed policy are never interpreted as an unconditional mutation.
func expectedSchedulePolicy(raw json.RawMessage) (*specialist.SchedulePolicy, bool) {
	if len(raw) == 0 {
		return nil, false
	}
	if bytes.Equal(bytes.TrimSpace(raw), []byte("null")) {
		return nil, true
	}
	var fields map[string]json.RawMessage
	if json.Unmarshal(raw, &fields) != nil || len(fields) != 11 {
		return nil, false
	}
	for _, key := range []string{"timezone", "working_days", "start_minute", "end_minute", "break_start", "break_end", "max_meetings", "duty_start", "duty_end", "priority_start", "priority_end"} {
		value, ok := fields[key]
		if !ok || bytes.Equal(bytes.TrimSpace(value), []byte("null")) {
			return nil, false
		}
	}
	var p specialist.SchedulePolicy
	decoder := json.NewDecoder(bytes.NewReader(raw))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&p) != nil || decoder.Decode(new(any)) != io.EOF || !p.Valid() {
		return nil, false
	}
	return &p, true
}

func registerConditionalSpecialistSchedule(mux *http.ServeMux, store specialist.Store, sessions *clientSessionManager, sessionConfigErr error) {
	schedule, ok := store.(specialist.ConditionalScheduleStore)
	if !ok {
		return
	}
	identity := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		w.Header().Set("Cache-Control", "no-store")
		owner, valid := specialistScheduleIdentity(w, r, sessions, sessionConfigErr)
		if !valid {
			return "", false
		}
		if r.Header.Get("X-Specialist-Schedule-Identity") != owner {
			writeSpecialistError(w, r, http.StatusForbidden, "SPECIALIST_SCHEDULE_IDENTITY_MISMATCH", "Сессия специалиста изменилась.")
			return "", false
		}
		return owner, true
	}
	read := func(w http.ResponseWriter, r *http.Request, body any) bool {
		decoder := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8192))
		decoder.DisallowUnknownFields()
		if decoder.Decode(body) != nil || decoder.Decode(new(any)) != io.EOF {
			writeBookableSupplyFailure(w, r, specialist.ErrSlotInvalid)
			return false
		}
		return true
	}
	// Dedicated routes fail closed during rolling updates. An older node
	// cannot silently ignore the expectation and execute a legacy mutation.
	mux.HandleFunc("PUT /v1/specialist/schedule-policy/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		owner, valid := identity(w, r)
		if !valid {
			return
		}
		var body struct {
			Expected json.RawMessage            `json:"expected_policy"`
			Policy   *specialist.SchedulePolicy `json:"policy"`
		}
		if !read(w, r, &body) {
			return
		}
		expected, ok := expectedSchedulePolicy(body.Expected)
		if !ok || body.Policy == nil || !body.Policy.Valid() {
			writeBookableSupplyFailure(w, r, specialist.ErrSlotInvalid)
			return
		}
		if err := schedule.SaveSchedulePolicyExpected(r.Context(), owner, expected, *body.Policy); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
	mux.HandleFunc("POST /v1/specialist/offers/{id}/slots/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		owner, valid := identity(w, r)
		if !valid {
			return
		}
		var body struct {
			Expected json.RawMessage `json:"expected_policy"`
			StartsAt time.Time       `json:"starts_at"`
			EndsAt   time.Time       `json:"ends_at"`
		}
		if !read(w, r, &body) {
			return
		}
		expected, ok := expectedSchedulePolicy(body.Expected)
		if !ok || body.StartsAt.IsZero() || body.EndsAt.IsZero() {
			writeBookableSupplyFailure(w, r, specialist.ErrSlotInvalid)
			return
		}
		slot, err := schedule.AddBookableSlotExpected(owner, r.PathValue("id"), expected, body.StartsAt, body.EndsAt)
		if err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, slot)
	})
	mux.HandleFunc("POST /v1/specialist/slots/{id}/change-unused", func(w http.ResponseWriter, r *http.Request) {
		owner, valid := identity(w, r)
		if !valid {
			return
		}
		var body struct {
			Action         string                              `json:"action"`
			ExpectedSlot   *specialist.ScheduleSlotIncarnation `json:"expected_slot"`
			ExpectedPolicy json.RawMessage                     `json:"expected_policy"`
			StartsAt       *time.Time                          `json:"starts_at"`
			EndsAt         *time.Time                          `json:"ends_at"`
		}
		if !read(w, r, &body) {
			return
		}
		expected, ok := expectedSchedulePolicy(body.ExpectedPolicy)
		if !ok || body.ExpectedSlot == nil ||
			(body.Action != "REMOVE" && body.Action != "REPLACE") ||
			(body.Action == "REMOVE" && (body.StartsAt != nil || body.EndsAt != nil)) ||
			(body.Action == "REPLACE" && (body.StartsAt == nil || body.EndsAt == nil)) {
			writeBookableSupplyFailure(w, r, specialist.ErrSlotInvalid)
			return
		}
		if err := schedule.ChangeUnusedSlotExpected(r.Context(), owner, r.PathValue("id"), *body.ExpectedSlot, expected, body.StartsAt, body.EndsAt); err != nil {
			writeBookableSupplyFailure(w, r, err)
			return
		}
		w.WriteHeader(http.StatusNoContent)
	})
}
