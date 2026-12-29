package httpapi

import (
	"net/http"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

// New clients use explicit versioned aliases. An old node cannot ignore an
// expected-owner fence and execute a legacy mutation under a switched session.
// Both routes call the same existing handler and canonical SQL owner.
func registerLiveOrganizerRoute(mux *http.ServeMux, legacy, conditional string, handler http.HandlerFunc) {
	mux.HandleFunc(legacy, handler)
	mux.HandleFunc(conditional, func(w http.ResponseWriter, r *http.Request) { r.SetPathValue("live-owner-v1", "true"); handler(w, r) })
}
func liveOrganizerVersioned(r *http.Request) bool { return r.PathValue("live-owner-v1") == "true" }

func liveOrganizerScope(w http.ResponseWriter, r *http.Request, store LiveEventStore, actor string, initial bool) bool {
	if !liveOrganizerVersioned(r) {
		return true
	}
	identity, org := r.Header.Get("X-Live-Identity"), r.Header.Get("X-Live-Organization")
	if (identity != "" && identity != actor) || (!initial && identity == "") || !liveRegistrationUUID.MatchString(org) {
		liveError(w, r, liveevents.ErrForbidden)
		return false
	}
	if expected := r.PathValue("organizationID"); expected != "" {
		if org != expected {
			liveError(w, r, liveevents.ErrForbidden)
			return false
		}
		return true
	}
	if store == nil {
		liveError(w, r, liveevents.ErrUnavailable)
		return false
	}
	event, err := store.LiveEvent(r.Context(), r.PathValue("eventID"), actor)
	if err != nil {
		liveError(w, r, err)
		return false
	}
	if event.OrganizationID != org {
		liveError(w, r, liveevents.ErrForbidden)
		return false
	}
	return true
}
