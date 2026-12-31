package httpapi

import (
	"errors"
	"net/http"
	"regexp"
	"strings"
)

const organizationWorkspaceIdentityHeader = "X-Organization-Identity"
const organizationWorkspaceBootstrap = "bootstrap"

var organizationWorkspaceUUID = regexp.MustCompile(`^[a-f0-9]{8}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{4}-[a-f0-9]{12}$`)

func organizationWorkspaceVersioned(r *http.Request) bool {
	return r.PathValue("organization-workspace-v1") == "true"
}

// Keep all actual organization, product and direction mutations in their
// existing handlers. A versioned route is required for a browser that relies
// on an exact identity fence, so an old deployment cannot ignore that fence.
func registerOrganizationWorkspaceRoute(mux *http.ServeMux, legacy string, sessions *clientSessionManager, sessionErr error, handler http.HandlerFunc) {
	mux.HandleFunc(legacy, handler)
	mux.HandleFunc(legacy+"/workspace-v1", func(w http.ResponseWriter, r *http.Request) {
		r.SetPathValue("organization-workspace-v1", "true")
		w.Header().Set("Cache-Control", "private, no-store")
		if r.Method != "GET" && (!liveMutationAllowed(r) || r.Header.Get("Sec-Fetch-Site") != "" && r.Header.Get("Origin") == "") {
			writeOrganizationRuntimeError(w, r, 403, "ORGANIZATION_SCOPE_DENIED", "Недостаточно прав.")
			return
		}
		for _, param := range []string{"organizationID", "directionID", "productID"} {
			if value := r.PathValue(param); value != "" && !organizationWorkspaceUUID.MatchString(value) {
				writeOrganizationRuntimeError(w, r, 400, "ORGANIZATION_INVALID", "Некорректный идентификатор.")
				return
			}
		}
		if sessions == nil || sessionErr != nil {
			writeOrganizationRuntimeError(w, r, 503, "ORGANIZATION_STORE_UNAVAILABLE", "Подписанная сессия недоступна.")
			return
		}
		expected, found := "", false
		for name, values := range r.Header {
			if !strings.EqualFold(name, organizationWorkspaceIdentityHeader) {
				continue
			}
			if found || len(values) != 1 {
				writeOrganizationRuntimeError(w, r, 403, "ORGANIZATION_SCOPE_DENIED", "Сессия организации изменилась.")
				return
			}
			expected, found = values[0], true
		}
		initial := legacy == "GET /v1/organizations"
		bootstrap := legacy == "POST /v1/organizations" && expected == organizationWorkspaceBootstrap
		if bootstrap {
			// A first-organization bootstrap is only admitted for a genuinely absent
			// cookie. It must not reuse some newly signed account after a switch.
			_, err := sessions.identityFromRequest(r)
			if errors.Is(err, ErrClientSessionMissing) {
				handler(w, r)
				return
			}
			writeOrganizationRuntimeError(w, r, 403, "ORGANIZATION_SCOPE_DENIED", "Сессия организации изменилась.")
			return
		}
		actor, ok := trustedClientIdentity(w, r, sessions, sessionErr, "")
		if !ok {
			return
		}
		if !organizationWorkspaceUUID.MatchString(actor) || (!initial || expected != "") && expected != actor || strings.Contains(expected, ",") {
			writeOrganizationRuntimeError(w, r, 403, "ORGANIZATION_SCOPE_DENIED", "Сессия организации изменилась.")
			return
		}
		w.Header().Set(organizationWorkspaceIdentityHeader, actor)
		handler(w, r)
	})
}
