package main

import (
	"bytes"
	"log"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHelpIntentOutcomeDiagnosticDoesNotExposeSession(t *testing.T) {
	var out bytes.Buffer
	original := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(original)

	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/help-intents/some-secret-identity/confirm" {
			t.Fatalf("unexpected route: %s", r.URL.Path)
		}
		w.Header().Set("X-Test-Forwarded", "true")
		w.WriteHeader(http.StatusUnauthorized)
		_, _ = w.Write([]byte("safe response"))
	})
	req := httptest.NewRequest(http.MethodPost,
		"/v1/help-intents/some-secret-identity/confirm", nil)
	req.Header.Set("Cookie", "__Host-apgic_session=secret-cookie-material")
	rec := httptest.NewRecorder()
	withHelpIntentOutcomeEvidence(next).ServeHTTP(rec, req)
	if rec.Code != http.StatusUnauthorized || rec.Body.String() != "safe response" ||
		rec.Header().Get("X-Test-Forwarded") != "true" {
		t.Fatalf("diagnostic changed canonical HTTP response: %#v", rec)
	}
	logged := out.String()
	if !strings.Contains(logged, "CONFIRM status=401 session_cookie_present=true") {
		t.Fatalf("missing outcome diagnostics: %s", logged)
	}
	for _, sensitive := range []string{"some-secret-identity", "secret-cookie-material", "__Host-apgic_session"} {
		if strings.Contains(logged, sensitive) {
			t.Fatalf("session or identity leaked to logs")
		}
	}
}

func TestCompatibilityOutcomeEvidenceClassifiesContractAndPreservesResponse(t *testing.T) {
	var out bytes.Buffer
	original := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(original)
	next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"UPDATE_REQUIRED"}`))
	})
	for _, query := range []string{"platform=IOS&contract_version=0.7.0-unsupported", "platform=secret-platform&contract_version=secret-version"} {
		req := httptest.NewRequest(http.MethodGet, "/v1/mobile/compatibility?"+query, nil)
		req.Header.Set("Cookie", "secret-cookie")
		rec := httptest.NewRecorder()
		withHelpIntentOutcomeEvidence(next).ServeHTTP(rec, req)
		if rec.Code != http.StatusOK || rec.Body.String() != `{"status":"UPDATE_REQUIRED"}` || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("diagnostic modified response: %#v", rec)
		}
	}
	logged := out.String()
	for _, marker := range []string{"platform=IOS contract=0.7.0-unsupported status=200", "platform=unknown contract=unknown status=200"} {
		if !strings.Contains(logged, marker) {
			t.Fatalf("missing marker %s", marker)
		}
	}
	for _, secret := range []string{"secret-platform", "secret-version", "secret-cookie"} {
		if strings.Contains(logged, secret) {
			t.Fatalf("unexpected sensitive input in log")
		}
	}
}

func TestCompatibilityDiagnosticProvesNativeContractWithoutLeakingData(t *testing.T) {
	var out bytes.Buffer
	original := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(original)
	next := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write([]byte(`{"status":"UPDATE_REQUIRED"}`))
	})
	for _, version := range []string{"0.7.0-unsupported", "secret-unexpected-coordinate"} {
		req := httptest.NewRequest(http.MethodGet,
			"/v1/mobile/compatibility?platform=IOS&contract_version="+version, nil)
		req.Header.Set("Cookie", "private-cookie")
		rec := httptest.NewRecorder()
		withHelpIntentOutcomeEvidence(next).ServeHTTP(rec, req)
		if rec.Code != 200 || rec.Body.String() != `{"status":"UPDATE_REQUIRED"}` {
			t.Fatalf("diagnostic changed response")
		}
	}
	logged := out.String()
	if !strings.Contains(logged, "platform=IOS contract=0.7.0-unsupported status=200") ||
		!strings.Contains(logged, "platform=IOS contract=unknown status=200") ||
		strings.Contains(logged, "private-cookie") || strings.Contains(logged, "secret-unexpected-coordinate") {
		t.Fatalf("unexpected compatibility diagnostic")
	}
}

func TestSignedRemoteConfigEvidenceRecordsStatusWithoutExposingPolicy(t *testing.T) {
	var out bytes.Buffer
	original := log.Writer()
	log.SetOutput(&out)
	defer log.SetOutput(original)
	for _, status := range []int{http.StatusOK, http.StatusServiceUnavailable} {
		next := http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
			w.Header().Set("Cache-Control", "no-store")
			w.WriteHeader(status)
			_, _ = w.Write([]byte("synthetic-secret-signed-policy"))
		})
		req := httptest.NewRequest(http.MethodGet, "/v1/mobile/remote-config?private=query-value", nil)
		req.Header.Set("Cookie", "secret-cookie")
		rec := httptest.NewRecorder()
		withHelpIntentOutcomeEvidence(next).ServeHTTP(rec, req)
		if rec.Code != status || rec.Body.String() != "synthetic-secret-signed-policy" || rec.Header().Get("Cache-Control") != "no-store" {
			t.Fatalf("diagnostic modified canonical policy response: %#v", rec)
		}
	}
	logged := out.String()
	for _, marker := range []string{"APGIC native signed remote config HTTP status=200", "APGIC native signed remote config HTTP status=503"} {
		if !strings.Contains(logged, marker) {
			t.Fatalf("missing marker %s", marker)
		}
	}
	for _, forbidden := range []string{"synthetic-secret-signed-policy", "query-value", "secret-cookie"} {
		if strings.Contains(logged, forbidden) {
			t.Fatalf("private request/response leaked")
		}
	}
}
