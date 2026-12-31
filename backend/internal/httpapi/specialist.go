package httpapi

import (
	"encoding/json"
	"errors"
	"net/http"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

type specialistProfileRequest struct {
	DisplayName    string `json:"display_name"`
	ProfessionCode string `json:"profession_code"`
}

type specialistCapabilityRequest struct {
	TopicID string `json:"topic_id"`
}

type specialistEvidenceRequest struct {
	TopicID   string `json:"topic_id"`
	Kind      string `json:"kind"`
	Reference string `json:"reference"`
}

func registerSpecialist(
	mux *http.ServeMux,
	store specialist.Store,
	sessions *clientSessionManager,
	sessionConfigErr error,
) {
	registerSpecialistOnboardingSession(mux, sessions, sessionConfigErr)
	registerSpecialistOnboardingRoute(mux, "PUT", "/v1/specialist/profile", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_STORE_UNAVAILABLE", "Профессиональный профиль временно недоступен.")
			return
		}
		var body specialistProfileRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_PROFILE_INVALID", "Профиль не удалось прочитать.")
			return
		}
		if sessionConfigErr != nil || sessions == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "CLIENT_SESSION_UNAVAILABLE", "Сессия пользователя недоступна.")
			return
		}
		var identityID string
		var cookie *http.Cookie
		var err error
		if specialistOnboardingExpected(r) {
			var ok bool
			identityID, ok = specialistOnboardingIdentity(w, r, sessions, sessionConfigErr)
			if !ok {
				return
			}
		} else {
			// Legacy clients may still create a session as part of the old route.
			identityID, cookie, err = sessions.identityForCreate(r)
			if err != nil {
				writeSpecialistError(w, r, http.StatusUnauthorized, "CLIENT_SESSION_INVALID", "Сессия пользователя недействительна.")
				return
			}
		}
		profile, err := store.UpsertProfile(identityID, body.DisplayName, body.ProfessionCode)
		if err != nil {
			writeSpecialistFailure(w, r, err)
			return
		}
		if cookie != nil {
			http.SetCookie(w, cookie)
		}
		writeJSON(w, http.StatusOK, profile)
	})

	registerSpecialistOnboardingRoute(mux, "GET", "/v1/specialist/profile", func(w http.ResponseWriter, r *http.Request) {
		specialistOnboardingResponse(w, "")
		if store == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_STORE_UNAVAILABLE", "Профессиональный профиль временно недоступен.")
			return
		}
		identityID, ok := specialistOnboardingIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		specialistOnboardingResponse(w, identityID)
		profile, err := store.Profile(identityID)
		if err != nil {
			writeSpecialistFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, profile)
	})

	registerSpecialistOnboardingRoute(mux, "POST", "/v1/specialist/capabilities", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_STORE_UNAVAILABLE", "Профессиональный профиль временно недоступен.")
			return
		}
		var body specialistCapabilityRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_CAPABILITY_INVALID", "Направление не удалось прочитать.")
			return
		}
		identityID, ok := specialistOnboardingIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		profile, err := store.DeclareCapability(identityID, body.TopicID)
		if err != nil {
			writeSpecialistFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, profile)
	})

	registerSpecialistOnboardingRoute(mux, "POST", "/v1/specialist/evidence", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_STORE_UNAVAILABLE", "Профессиональный профиль временно недоступен.")
			return
		}
		var body specialistEvidenceRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_EVIDENCE_INVALID", "Подтверждение не удалось прочитать.")
			return
		}
		identityID, ok := specialistOnboardingIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		profile, err := store.SubmitEvidence(identityID, body.TopicID, body.Kind, body.Reference)
		if err != nil {
			writeSpecialistFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, profile)
	})

	registerSpecialistOnboardingRoute(mux, "POST", "/v1/specialist/publish", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_STORE_UNAVAILABLE", "Профессиональный профиль временно недоступен.")
			return
		}
		var body specialistCapabilityRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_PUBLISH_INVALID", "Запрос публикации не удалось прочитать.")
			return
		}
		identityID, ok := specialistOnboardingIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		result, err := store.Publish(identityID, body.TopicID)
		if err != nil {
			writeSpecialistFailure(w, r, err)
			return
		}
		status := http.StatusOK
		if !result.Allowed {
			status = http.StatusConflict
		}
		writeJSON(w, status, result)
	})

	registerSpecialistOnboardingRoute(mux, "POST", "/v1/specialist/unpublish", func(w http.ResponseWriter, r *http.Request) {
		if store == nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_STORE_UNAVAILABLE", "Профессиональный профиль временно недоступен.")
			return
		}
		var body specialistCapabilityRequest
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_PUBLISH_INVALID", "Запрос снятия с публикации не удалось прочитать.")
			return
		}
		identityID, ok := specialistOnboardingIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		result, err := store.Unpublish(identityID, body.TopicID)
		if err != nil {
			writeSpecialistFailure(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, result)
	})

	mux.HandleFunc("GET /v1/specialist/workspace", func(w http.ResponseWriter, r *http.Request) {
		owner, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Specialist-Workspace-Identity"); expected != "" && expected != owner {
			writeSpecialistError(w, r, http.StatusForbidden, "SPECIALIST_WORKSPACE_OWNER_CHANGED", "Кабинет специалиста изменился.")
			return
		}
		workspace, supported := store.(specialist.WorkspaceStore)
		if !supported {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_WORKSPACE_UNAVAILABLE", "Расписание временно недоступно.")
			return
		}
		query := r.URL.Query()
		from, errFrom := time.Parse(time.RFC3339, query.Get("from"))
		until, errUntil := time.Parse(time.RFC3339, query.Get("until"))
		if len(query) != 2 || len(query["from"]) != 1 || len(query["until"]) != 1 || errFrom != nil || errUntil != nil || !until.After(from) || until.Sub(from) > 370*24*time.Hour {
			writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_WORKSPACE_RANGE_INVALID", "Выберите период до 370 дней.")
			return
		}
		entries, err := workspace.SpecialistWorkspace(r.Context(), owner, from, until)
		if err != nil {
			writeSpecialistError(w, r, http.StatusServiceUnavailable, "SPECIALIST_WORKSPACE_UNAVAILABLE", "Не удалось прочитать расписание.")
			return
		}
		w.Header().Set("Cache-Control", "no-store")
		writeJSON(w, http.StatusOK, map[string]any{"identity_id": owner, "from": from.UTC(), "until": until.UTC(), "entries": entries})
	})
	registerSpecialistBookableOffers(mux, store, sessions, sessionConfigErr)
	registerSpecialistEvidenceDocuments(mux, store, sessions, sessionConfigErr)
}

func writeSpecialistFailure(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, specialist.ErrProfileNotFound):
		writeSpecialistError(w, r, http.StatusNotFound, "SPECIALIST_PROFILE_NOT_FOUND", "Профессиональный профиль ещё не создан.")
	case errors.Is(err, specialist.ErrCapabilityNotFound):
		writeSpecialistError(w, r, http.StatusNotFound, "SPECIALIST_CAPABILITY_NOT_FOUND", "Сначала добавьте направление работы.")
	case errors.Is(err, specialist.ErrProfileInvalid):
		writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_PROFILE_INVALID", "Заполните имя и профессию.")
	case errors.Is(err, specialist.ErrCapabilityInvalid):
		writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_CAPABILITY_INVALID", "Это направление пока не поддерживается.")
	case errors.Is(err, specialist.ErrEvidenceInvalid):
		writeSpecialistError(w, r, http.StatusBadRequest, "SPECIALIST_EVIDENCE_INVALID", "Укажите тип и ссылку или номер подтверждения.")
	default:
		writeSpecialistError(w, r, http.StatusInternalServerError, "SPECIALIST_INTERNAL_ERROR", "Профессиональный профиль не удалось обновить.")
	}
}

func writeSpecialistError(w http.ResponseWriter, r *http.Request, status int, code, message string) {
	writeDemandError(w, r, status, code, message, status >= http.StatusInternalServerError, nil)
}
