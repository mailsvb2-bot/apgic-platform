package httpapi

import (
	"errors"
	"net/http"
)

const specialistOnboardingIdentityHeader = "X-Specialist-Onboarding-Identity"
const specialistOnboardingProtocolHeader = "X-Specialist-Onboarding-Protocol"

// Versioned browser adapter reuses the same canonical handler. A prior server
// cannot silently ignore the fence: it has no confirmed-owner route.
func registerSpecialistOnboardingRoute(mux *http.ServeMux, method, path string, handler http.HandlerFunc) {
	mux.HandleFunc(method+" "+path, handler)
	mux.HandleFunc(method+" "+path+"/confirmed-owner", func(w http.ResponseWriter, r *http.Request) {
		if method != "GET" && !specialistOnboardingExpected(r) {
			writeSpecialistError(w, r, http.StatusForbidden, "SPECIALIST_ONBOARDING_OWNER_CHANGED", "Сессия специалиста не подтверждена.")
			return
		}
		handler(w, r)
	})
}

func specialistOnboardingExpected(r *http.Request) bool {
	return len(r.Header.Values(specialistOnboardingIdentityHeader)) != 0
}

// Expected identity is a comparison fence, not authority. Use the existing
// signed session manager and never mint an identity for a fenced write.
func specialistOnboardingIdentity(w http.ResponseWriter, r *http.Request, sessions *clientSessionManager, configErr error) (string, bool) {
	if !specialistOnboardingExpected(r) {
		return trustedClientIdentity(w, r, sessions, configErr, "")
	}
	identity, ok := requiredClientSessionIdentity(w, r, sessions, configErr)
	if !ok {
		return "", false
	}
	values := r.Header.Values(specialistOnboardingIdentityHeader)
	if len(values) != 1 || values[0] == "" || values[0] != identity {
		writeSpecialistError(w, r, http.StatusForbidden, "SPECIALIST_ONBOARDING_OWNER_CHANGED", "Сессия специалиста изменилась.")
		return "", false
	}
	return identity, true
}

func specialistOnboardingResponse(w http.ResponseWriter, identity string) {
	w.Header().Set("Cache-Control", "private, no-store")
	w.Header().Set(specialistOnboardingProtocolHeader, "1")
	if identity != "" {
		w.Header().Set(specialistOnboardingIdentityHeader, identity)
	}
}

// Anonymous onboarding establishes the canonical signed session before the
// first profile mutation. If another account appeared meanwhile, never reuse
// it implicitly. This route does not create/change a profile or role.
func registerSpecialistOnboardingSession(mux *http.ServeMux, sessions *clientSessionManager, configErr error) {
	mux.HandleFunc("POST /v1/specialist/profile/session", func(w http.ResponseWriter, r *http.Request) {
		specialistOnboardingResponse(w, "")
		if !accountPairOrigin(r) {
			writeSpecialistError(w, r, http.StatusForbidden, "SPECIALIST_ONBOARDING_ORIGIN_DENIED", "Недопустимый источник запроса.")
			return
		}
		if sessions == nil || configErr != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "CLIENT_SESSION_UNAVAILABLE", "Сессия пользователя недоступна.")
			return
		}
		if _, err := sessions.identityFromRequest(r); !errors.Is(err, ErrClientSessionMissing) {
			writeSpecialistError(w, r, http.StatusForbidden, "SPECIALIST_ONBOARDING_OWNER_CHANGED", "Сессия изменилась. Обновите профиль.")
			return
		}
		id, cookie, err := sessions.identityForCreate(r)
		if err != nil || id == "" || cookie == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "CLIENT_SESSION_UNAVAILABLE", "Не удалось открыть сессию.")
			return
		}
		http.SetCookie(w, cookie)
		specialistOnboardingResponse(w, id)
		writeJSON(w, http.StatusOK, map[string]any{"identity_id": id, "session_ready": true})
	})
}
