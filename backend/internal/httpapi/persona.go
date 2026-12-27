package httpapi

import (
	"context"
	"encoding/json"
	"errors"
	"net/http"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persona"
)

type PersonaStore interface {
	ListPersonas(context.Context, string, string) ([]persona.CatalogItem, error)
	ReadPersonaAdmission(context.Context, string, string, string) (persona.Admission, error)
	BeginAvatar(context.Context, string, string, string, string, persona.Start) (persona.Session, error)
	ActivateAvatar(context.Context, string, string, string, string) error
	FailAvatar(context.Context, string, string) error
	EndAvatar(context.Context, string, string) error
	HandoffAvatar(context.Context, string, string) error
	EscalateAvatar(context.Context, string, string) error
	ReadAvatar(context.Context, string, string) (persona.Session, error)
	ReadActiveAvatar(context.Context, string, string, string) (persona.Session, error)
	AuthorizeAvatarTurn(context.Context, string, string) error
}
type personaAPIConfig struct {
	Enabled            bool
	ProviderInstanceID string
	PolicyVersion      string
}

func registerPersona(mux *http.ServeMux, store PersonaStore, provider connector.PersonaRuntime, cfg personaAPIConfig,
	sessions *clientSessionManager, sessionConfigErr error) {
	enabled := func() bool {
		return cfg.Enabled && store != nil && provider != nil &&
			strings.TrimSpace(cfg.ProviderInstanceID) != "" && strings.TrimSpace(cfg.PolicyVersion) != ""
	}
	mux.HandleFunc("GET /v1/personas", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !enabled() {
			writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason_code": "PERSONA_NOT_CONFIGURED", "personas": []persona.CatalogItem{}})
			return
		}
		if probe, ok := provider.(interface{ Ready(context.Context) bool }); ok && !probe.Ready(r.Context()) {
			writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason_code": persona.ReasonProviderUnavailable, "personas": []persona.CatalogItem{}})
			return
		}
		items, err := store.ListPersonas(r.Context(), cfg.ProviderInstanceID, cfg.PolicyVersion)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		if verifier, ok := provider.(interface {
			Catalog(context.Context) ([]connector.PersonaCapability, error)
		}); ok {
			capabilities, err := verifier.Catalog(r.Context())
			if err != nil {
				writeJSON(w, http.StatusOK, map[string]any{"available": false, "reason_code": persona.ReasonProviderUnavailable, "personas": []persona.CatalogItem{}})
				return
			}
			approved := make(map[string]connector.PersonaCapability, len(capabilities))
			for _, c := range capabilities {
				approved[c.ID] = c
			}
			filtered := make([]persona.CatalogItem, 0, len(items))
			for _, item := range items {
				c, ok := approved[item.ID]
				if !ok || c.Language != item.Language || c.VoiceProfile != item.VoiceProfile || c.VisualProfile != item.VisualProfile {
					continue
				}
				item.SupportsVideo = false // no simulated video transport from this sidecar
				item.SupportsText = item.SupportsText && c.SupportsText
				item.SupportsVoice = item.SupportsVoice && c.SupportsVoice
				if item.SupportsText || item.SupportsVoice {
					filtered = append(filtered, item)
				}
			}
			items = filtered
		}
		owner := ""
		if sessions != nil && sessionConfigErr == nil {
			owner, _ = sessions.identityFromRequest(r)
		}
		admission, err := store.ReadPersonaAdmission(r.Context(), cfg.ProviderInstanceID, cfg.PolicyVersion, owner)
		if errors.Is(err, persona.ErrUnavailable) {
			writeJSON(w, 200, map[string]any{"available": false, "personas": []persona.CatalogItem{}})
			return
		}
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		if admission.PackageRequired {
			filtered := make([]persona.CatalogItem, 0, len(items))
			for _, item := range items {
				if item.SupportsText {
					item.SupportsVideo = false
					item.SupportsVoice = false
					filtered = append(filtered, item)
				}
			}
			items = filtered
		}
		writeJSON(w, http.StatusOK, map[string]any{"admission": admission, "available": len(items) > 0, "disclosure": "AI_AVATAR_NOT_HUMAN_SPECIALIST",
			"privacy_mode": persona.PrivateEphemeral, "personas": items})
	})
	mux.HandleFunc("POST /v1/avatar-sessions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !enabled() {
			writePersonaError(w, r, persona.ErrUnavailable)
			return
		}
		if sessions == nil || sessionConfigErr != nil {
			writeDemandError(w, r, 503, "CLIENT_SESSION_UNAVAILABLE", "Клиентская сессия не настроена.", false, nil)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		var body persona.Start
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&body); err != nil || body.Validate() != nil {
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		idem := strings.TrimSpace(r.Header.Get("Idempotency-Key"))
		if len(idem) < 8 || len(idem) > 128 {
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		identity, cookie, err := sessions.identityForCreate(r)
		if err != nil {
			writeDemandError(w, r, 401, "CLIENT_SESSION_INVALID", "Сессия клиента недействительна.", false, nil)
			return
		}
		admission, err := store.ReadPersonaAdmission(r.Context(), cfg.ProviderInstanceID, cfg.PolicyVersion, identity)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		expectedOwner := r.Header.Get("X-Persona-Package-Identity")
		if admission.PackageRequired {
			if cookie != nil || identity != expectedOwner || r.Header.Get("X-Persona-Package-Policy") != admission.PolicyVersion ||
				r.Header.Get("X-Persona-Package-Consent") != "consume-one" || body.Mode != "TEXT" {
				writeDemandError(w, r, 403, "PERSONA_PACKAGE_CONTEXT_CHANGED", "Подтвердите текущий аккаунт и использование одной ИИ-сессии.", false, nil)
				return
			}
		} else if expectedOwner != "" || r.Header.Get("X-Persona-Package-Policy") != "" || r.Header.Get("X-Persona-Package-Consent") != "" {
			writeDemandError(w, r, 403, "PERSONA_PACKAGE_CONTEXT_CHANGED", "Условия ИИ-сессии изменились. Обновите каталог.", false, nil)
			return
		}
		session, err := store.BeginAvatar(r.Context(), identity, cfg.ProviderInstanceID, idem, cfg.PolicyVersion, body)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		if session.ReplayedStart {
			switch session.State {
			case persona.StatePending:
				writeDemandError(w, r, 409, "PERSONA_START_PENDING", "Начальный запрос ещё выполняется. Повторите подтверждение той же сессии.", true, nil)
				return
			case persona.StateActive:
				if !session.PackageBound || session.Mode != "TEXT" || store.AuthorizeAvatarTurn(r.Context(), session.ID, identity) != nil {
					writeDemandError(w, r, 409, "PERSONA_START_CLOSED", "Предыдущая сессия больше недоступна.", false, nil)
					return
				}
				verifier, ok := provider.(interface {
					Active(context.Context, string) (bool, error)
				})
				if !ok {
					writePersonaError(w, r, persona.ErrUnavailable)
					return
				}
				alive, err := verifier.Active(r.Context(), session.ProviderSessionRef)
				if err != nil {
					writePersonaError(w, r, persona.ErrUnavailable)
					return
				}
				if !alive {
					if err = store.EndAvatar(r.Context(), session.ID, identity); err != nil {
						writePersonaError(w, r, err)
						return
					}
					writeDemandError(w, r, 409, "PERSONA_START_CLOSED", "Предыдущая сессия завершена.", false, nil)
					return
				}
				if err = store.AuthorizeAvatarTurn(r.Context(), session.ID, identity); err != nil {
					writePersonaError(w, r, err)
					return
				}
				writeJSON(w, http.StatusOK, map[string]any{"session": session, "replayed": true, "transport": map[string]any{"launch_url": "", "expires_at": "", "mode": "TEXT"}})
				return
			default:
				writeDemandError(w, r, 409, "PERSONA_START_CLOSED", "Предыдущая сессия завершена.", false, nil)
				return
			}
		}
		if cookie != nil {
			http.SetCookie(w, cookie)
		}
		result, err := provider.Open(r.Context(), connector.PersonaOpen{
			APGICSessionID: session.ID, PersonaID: session.PersonaID, Purpose: session.Purpose,
			PrivacyMode: session.PrivacyMode, Mode: session.Mode, Style: session.Style, Language: session.Language,
			VoiceProfile: session.VoiceProfile, VisualProfile: session.VisualProfile, PolicyVersion: cfg.PolicyVersion,
		})
		if err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			_ = store.FailAvatar(cleanup, session.ID, identity)
			writeDemandError(w, r, 503, persona.ReasonProviderUnavailable,
				"Сейчас аватар недоступен. Можно перейти к живому специалисту или попробовать позже.", true, nil)
			return
		}
		if session.PackageBound && (result.Mode != "TEXT" || result.LaunchURL != "") {
			// Paid units cover only the APGIC-controlled text exchange.
			// Never disclose a direct provider lease bypassing revalidation.
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			_ = provider.Close(cleanup, result.SessionRef)
			_ = store.FailAvatar(cleanup, session.ID, identity)
			writePersonaError(w, r, persona.ErrPackageUnavailable)
			return
		}

		if err := store.ActivateAvatar(r.Context(), session.ID, identity, result.SessionRef, result.Mode); err != nil {
			cleanup, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			// Do not close an accepted conversation merely because its commit ACK was lost.
			durable, readErr := store.ReadAvatar(cleanup, session.ID, identity)
			if readErr == nil && durable.State == persona.StatePending {
				_ = provider.Close(cleanup, result.SessionRef)
				_ = store.FailAvatar(cleanup, session.ID, identity)
			}
			writePersonaError(w, r, err)
			return
		}
		session, err = store.ReadAvatar(r.Context(), session.ID, identity)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		writeJSON(w, http.StatusCreated, map[string]any{"session": session,
			"transport":  map[string]any{"launch_url": result.LaunchURL, "expires_at": result.ExpiresAt, "mode": result.Mode},
			"disclosure": "Это AI-аватар, а не живой специалист. Он не диагностирует и не заменяет профессиональную помощь."})
	})
	// Session-scoped actual model exchange, not a link or synthetic text.
	// Transcripts are deliberately neither logged nor persisted by APGIC.
	mux.HandleFunc("POST /v1/avatar-sessions/{id}/turns", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !enabled() {
			writePersonaError(w, r, persona.ErrUnavailable)
			return
		}
		owner, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		id := r.PathValue("id")
		if !persona.ValidID(id) {
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 2300)
		var input struct {
			Message string `json:"message"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&input); err != nil || strings.TrimSpace(input.Message) == "" || len(input.Message) > 2000 {
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		session, err := store.ReadAvatar(r.Context(), id, owner)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		if session.State != persona.StateActive || session.SafetyState != "NORMAL" || session.HandoffRequestedAt != nil || session.ProviderSessionRef == "" {
			writePersonaError(w, r, persona.ErrConflict)
			return
		}
		// SQL authorization checks current session, publication, model policy and kill switch.
		if err := store.AuthorizeAvatarTurn(r.Context(), id, owner); err != nil {
			writePersonaError(w, r, err)
			return
		}
		reply, err := provider.Turn(r.Context(), session.ProviderSessionRef, input.Message)
		if err != nil || strings.TrimSpace(reply) == "" {
			writeDemandError(w, r, 503, persona.ReasonProviderUnavailable, "ИИ-собеседник не ответил. Сообщение не было подменено готовым текстом.", true, nil)
			return
		}
		// A concurrent END/HANDOFF must invalidate any answer still in flight.
		if err := store.AuthorizeAvatarTurn(r.Context(), id, owner); err != nil {
			writePersonaError(w, r, persona.ErrConflict)
			return
		}
		writeJSON(w, http.StatusOK, map[string]string{"reply": reply, "source": "MODEL_GENERATED"})
	})
	// A reload must neither retain sensitive conversation in browser storage,
	// nor strand the client behind an ACTIVE database session. Every restoration
	// checks the actual provider lease; an API restart alone cannot invent one.
	mux.HandleFunc("GET /v1/avatar-sessions/current", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if !enabled() {
			writeJSON(w, http.StatusOK, map[string]any{"session": nil, "reason_code": "PERSONA_NOT_CONFIGURED"})
			return
		}
		owner, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if expected := r.Header.Get("X-Persona-Package-Identity"); expected != "" && expected != owner {
			writeDemandError(w, r, 403, "PERSONA_PACKAGE_CONTEXT_CHANGED", "Аккаунт изменился.", false, nil)
			return
		}
		current, err := store.ReadActiveAvatar(r.Context(), owner, cfg.ProviderInstanceID, cfg.PolicyVersion)
		if errors.Is(err, persona.ErrNotFound) {
			writeJSON(w, 200, map[string]any{"session": nil})
			return
		}
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		if current.ProviderSessionRef == "" {
			writePersonaError(w, r, persona.ErrConflict)
			return
		}
		if err := store.AuthorizeAvatarTurn(r.Context(), current.ID, owner); err != nil {
			// Revoked catalog, model kill switch or withdrawn rights instantly
			// stop further use even if the remote provider is still reachable.
			if err := store.EndAvatar(r.Context(), current.ID, owner); err != nil {
				writePersonaError(w, r, err)
				return
			}
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			if provider.Close(cleanupCtx, current.ProviderSessionRef) != nil {
				writeJSON(w, 200, map[string]any{"session": nil, "reason_code": "PERSONA_PROVIDER_CLOSE_UNCERTAIN"})
			} else {
				writeJSON(w, 200, map[string]any{"session": nil, "reason_code": "PERSONA_POLICY_REVOKED"})
			}
			return
		}
		verifier, canVerify := provider.(interface {
			Active(context.Context, string) (bool, error)
		})
		if !canVerify {
			writeDemandError(w, r, 503, persona.ReasonProviderUnavailable, "Возобновление у провайдера пока не поддерживается.", true, nil)
			return
		}
		alive, err := verifier.Active(r.Context(), current.ProviderSessionRef)
		if err != nil {
			writeDemandError(w, r, 503, persona.ReasonProviderUnavailable, "Пока не удалось подтвердить состояние разговора.", true, nil)
			return
		}
		if !alive {
			if err := store.EndAvatar(r.Context(), current.ID, owner); err != nil {
				writePersonaError(w, r, err)
				return
			}
			writeJSON(w, 200, map[string]any{"session": nil, "reason_code": "PERSONA_PROVIDER_SESSION_LOST"})
			return
		}
		if current.Mode != "TEXT" && current.Mode != "VOICE" {
			writeDemandError(w, r, 503, persona.ReasonProviderUnavailable, "Видеосессия требует нового защищённого транспорта.", false, nil)
			return
		}
		writeJSON(w, 200, map[string]any{"session": current, "transport": map[string]any{
			"launch_url": "", "mode": current.Mode}})
	})
	mux.HandleFunc("GET /v1/avatar-sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if store == nil {
			writePersonaError(w, r, persona.ErrUnavailable)
			return
		}
		owner, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		if !persona.ValidID(r.PathValue("id")) {
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		session, err := store.ReadAvatar(r.Context(), r.PathValue("id"), owner)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		writeJSON(w, http.StatusOK, session)
	})
	mux.HandleFunc("POST /v1/avatar-sessions/{id}/actions", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		if store == nil {
			writePersonaError(w, r, persona.ErrUnavailable)
			return
		}
		owner, ok := requiredClientSessionIdentity(w, r, sessions, sessionConfigErr)
		if !ok {
			return
		}
		r.Body = http.MaxBytesReader(w, r.Body, 1024)
		var request struct {
			Action string `json:"action"`
		}
		decoder := json.NewDecoder(r.Body)
		decoder.DisallowUnknownFields()
		if err := decoder.Decode(&request); err != nil {
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		id := r.PathValue("id")
		if !persona.ValidID(id) {
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		current, err := store.ReadAvatar(r.Context(), id, owner)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		switch request.Action {
		case "HUMAN_HANDOFF":
			err = store.HandoffAvatar(r.Context(), id, owner)
		case "SAFETY_ESCALATE":
			err = store.EscalateAvatar(r.Context(), id, owner)
		case "END":
			if current.State == persona.StateActive {
				err = store.EndAvatar(r.Context(), id, owner)
			} else if current.State != persona.StateEnded {
				err = persona.ErrConflict
			}
		default:
			writePersonaError(w, r, persona.ErrInvalidRequest)
			return
		}
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		// Human handoff and safety escalation revoke conversation authority;
		// they cannot silently keep paid/private provider media active.
		if request.Action != "END" && current.State == persona.StateActive {
			if err := store.EndAvatar(r.Context(), id, owner); err != nil {
				writePersonaError(w, r, err)
				return
			}
		}
		updated, err := store.ReadAvatar(r.Context(), id, owner)
		if err != nil {
			writePersonaError(w, r, err)
			return
		}
		response := map[string]any{"session": updated}
		if request.Action == "HUMAN_HANDOFF" {
			response["handoff"] = persona.SafeHandoffProjection(updated)
			response["next_url"] = "/#start"
			response["notice"] = "Ничего из разговора не передано специалисту. Сформулируйте запрос самостоятельно."
		}
		if request.Action == "SAFETY_ESCALATE" {
			response["notice"] = "При непосредственной опасности обратитесь в местные экстренные службы или к человеку рядом. Доступ к помощи не требует оплаты."
		}
		if provider != nil && current.ProviderSessionRef != "" {
			// APGIC ends business access regardless of provider outage; never
			// silently claim the remote media runtime has stopped if delivery failed.
			cleanupCtx, cancel := context.WithTimeout(context.WithoutCancel(r.Context()), 5*time.Second)
			defer cancel()
			if e := provider.Close(cleanupCtx, current.ProviderSessionRef); e != nil {
				response["provider_close"] = "DELIVERY_UNCERTAIN"
			} else {
				response["provider_close"] = "CONFIRMED"
			}
		}
		writeJSON(w, http.StatusOK, response)
	})
}
func writePersonaError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, persona.ErrInvalidRequest):
		writeDemandError(w, r, 400, "PERSONA_REQUEST_INVALID", "Некорректные параметры аватара.", false, nil)
	case errors.Is(err, persona.ErrNotFound):
		writeDemandError(w, r, 404, "PERSONA_NOT_FOUND", "Аватар или сессия не найдены.", false, nil)
	case errors.Is(err, persona.ErrIdempotency):
		writeDemandError(w, r, 409, "PERSONA_IDEMPOTENCY_CONFLICT", "Ключ уже связан с другим запросом. Проверьте прежнюю сессию перед началом нового разговора.", false, nil)
	case errors.Is(err, persona.ErrStartInProgress):
		writeDemandError(w, r, 409, "PERSONA_OTHER_START_PENDING", "Другой запуск ещё не завершён. Восстановите текущий разговор; новую сессию пока не расходуем.", true, nil)
	case errors.Is(err, persona.ErrPackageUnavailable):
		writeDemandError(w, r, 409, "PERSONA_PACKAGE_UNAVAILABLE", "Нет подтверждённого доступного пакета ИИ-сессий. Подбор живого специалиста остаётся доступен.", false, nil)

	case errors.Is(err, persona.ErrBudgetExceeded):
		writeDemandError(w, r, 429, "PERSONA_BUDGET_EXHAUSTED", "Лимит запусков ИИ-персонажа исчерпан. Вы можете обратиться к живому специалисту.", false, nil)
	case errors.Is(err, persona.ErrConcurrencyExceeded):
		writeDemandError(w, r, 409, "PERSONA_CONCURRENT_LIMIT", "Завершите предыдущий разговор перед запуском нового.", false, nil)
	case errors.Is(err, persona.ErrConflict):
		writeDemandError(w, r, 409, "PERSONA_STATE_CONFLICT", "Действие недоступно в текущем состоянии.", false, nil)
	default:
		writeDemandError(w, r, 503, "PERSONA_NOT_CONFIGURED", "Функция аватара пока недоступна. Доступен обычный подбор специалиста.", true, nil)
	}
}
