package httpapi

import (
	"context"
	"crypto/rand"
	"encoding/base64"
	"errors"
	"log"
	"net"
	"net/http"
	"net/mail"
	"strings"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/identity"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

type accountEmailStore interface {
	AccountEmailBudget(context.Context, string, int) (bool, error)
	AccountEmailStart(context.Context, string, string, string, string, string) (bool, error)
	AccountEmailComplete(context.Context, string, string, string) (string, error)
	AccountEmailRegistrationHash(context.Context, string) (string, error)
	AccountEmailResend(context.Context, string, string, string) (string, error)
	AccountEmailBindRegistration(context.Context, string, string) error
	AccountEmailLookup(context.Context, string) (string, string, error)
	AccountEmailSession(context.Context, string, string, string, string, string, time.Time, [32]byte, time.Time) error
	AccountEmailLegacyBlocked(context.Context, string) (bool, error)
	AccountEmailLogout(context.Context, string, string) error
	AccountEmailStatus(context.Context, string) (string, bool, error)
}

type AccountEmailSender func(context.Context, string, string) error

func normalizeAccountEmail(raw string) string {
	email := strings.ToLower(strings.TrimSpace(raw))
	parsed, err := mail.ParseAddress(email)
	if err != nil || parsed.Address != email || len(email) > 254 || strings.ContainsAny(email, "\r\n") {
		return ""
	}
	for _, c := range email {
		if c > 127 {
			return ""
		}
	}
	return email
}

func registerAccountEmail(mux *http.ServeMux, store accountEmailStore, sender AccountEmailSender, sessions *clientSessionManager, key [32]byte) {
	if store == nil || sessions == nil {
		return
	}
	// Bounded memory for concurrent Argon2id work.
	slots := make(chan struct{}, 2)
	fail := func(w http.ResponseWriter, r *http.Request, status int) {
		writeDemandError(w, r, status, "ACCOUNT_EMAIL_REQUEST", "Не удалось выполнить операцию. Проверьте данные или повторите позже.", false, nil)
	}
	type request struct {
		Email      string `json:"email"`
		Password   string `json:"password"`
		Token      string `json:"token"`
		Code       string `json:"code"`
		Verify     bool   `json:"verify"`
		LoginProof string `json:"login_proof"`
	}
	prepare := func(w http.ResponseWriter, r *http.Request, body *request) bool {
		w.Header().Set("Cache-Control", "no-store")
		if !accountPairOrigin(r) {
			fail(w, r, 403)
			return false
		}
		r.Body = http.MaxBytesReader(w, r.Body, 4096)
		if !accountPairBody(r, body) {
			fail(w, r, 400)
			return false
		}
		host, _, err := net.SplitHostPort(r.RemoteAddr)
		if err != nil {
			host = r.RemoteAddr
		}
		if ip := net.ParseIP(host); ip != nil && ip.IsLoopback() && net.ParseIP(r.Header.Get("X-Real-IP")) != nil {
			host = r.Header.Get("X-Real-IP")
		}
		allowed, err := store.AccountEmailBudget(r.Context(), accountPairDigest("email-ip:"+host), 30)
		if err != nil || !allowed {
			fail(w, r, 429)
			return false
		}
		if body.Email != "" {
			body.Email = normalizeAccountEmail(body.Email)
			if body.Email == "" {
				fail(w, r, 400)
				return false
			}
			allowed, err = store.AccountEmailBudget(r.Context(), accountPairDigest("email-target:"+body.Email), 8)
			if err != nil || !allowed {
				fail(w, r, 429)
				return false
			}
		}
		return true
	}
	acquire := func(w http.ResponseWriter, r *http.Request) bool {
		select {
		case slots <- struct{}{}:
			return true
		default:
			fail(w, r, 429)
			return false
		}
	}
	current := func(w http.ResponseWriter, r *http.Request) (string, bool) {
		actor, err := sessions.identityFromRequest(r)
		if errors.Is(err, ErrClientSessionUnavailable) {
			fail(w, r, 503)
			return "", false
		}
		return actor, true
	}
	deliver := func(ctx context.Context, purpose, email, link string) {
		err := sender(ctx, email, link)
		if err != nil {
			log.Print("account email delivery failed")
		}
		if observer, ok := store.(interface {
			RecordAccountEmailDelivery(context.Context, string, bool) error
		}); ok {
			// A disconnected browser must not discard the observation of a
			// completed provider attempt. No recipient or provider error is stored.
			observationCtx, cancel := context.WithTimeout(context.WithoutCancel(ctx), 2*time.Second)
			defer cancel()
			if observer.RecordAccountEmailDelivery(observationCtx, purpose, err == nil) != nil {
				log.Print("account email delivery observation failed")
			}
		}
	}
	clear := func(w http.ResponseWriter) {
		http.SetCookie(w, &http.Cookie{Name: clientSessionCookieName, Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
	}
	start := func(purpose string) http.HandlerFunc {
		return func(w http.ResponseWriter, r *http.Request) {
			var body request
			if !prepare(w, r, &body) {
				return
			}
			if sender == nil || body.Email == "" {
				fail(w, r, 503)
				return
			}
			hash := ""
			actor, ok := current(w, r)
			if !ok {
				return
			}
			if purpose == "REGISTER" && body.Password != "" {
				if !acquire(w, r) {
					return
				}
				var err error
				hash, err = identity.HashAccountPassword(body.Password)
				<-slots
				if err != nil {
					fail(w, r, 400)
					return
				}
			}
			raw := make([]byte, 32)
			if _, err := rand.Read(raw); err != nil {
				fail(w, r, 503)
				return
			}
			token := base64.RawURLEncoding.EncodeToString(raw)
			digest := accountPairDigest(token)
			fragment := strings.ToLower(purpose)
			browserDigest := ""
			if hash != "" {
				proof := make([]byte, 32)
				if _, err := rand.Read(proof); err != nil {
					fail(w, r, 503)
					return
				}
				browser := base64.RawURLEncoding.EncodeToString(proof)
				digest = accountPairDigest(token + ":" + browser)
				browserDigest = accountPairDigest("registration-browser:" + browser)
				fragment = "verify"
				http.SetCookie(w, &http.Cookie{Name: "__Host-apgic_register", Value: browser, Path: "/", MaxAge: 1200, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			}
			send, err := store.AccountEmailStart(r.Context(), body.Email, actor, digest, hash, purpose)
			if err != nil {
				fail(w, r, 503)
				return
			}
			if send && browserDigest != "" {
				if err := store.AccountEmailBindRegistration(r.Context(), digest, browserDigest); err != nil {
					fail(w, r, 503)
					return
				}
			}
			if send {
				// Fragment keeps the secret out of HTTP request and access logs.
				link := "https://apgic.ru/account#" + fragment + "=" + token
				// Do not expose recipient existence through provider errors.
				deliver(r.Context(), purpose, body.Email, link)
			}
			writeJSON(w, 202, map[string]bool{"accepted": true})
		}
	}
	mux.HandleFunc("GET /v1/account/email/status", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		actor, ok := current(w, r)
		if !ok {
			return
		}
		email, privileged := "", false
		if actor != "" {
			var err error
			email, privileged, err = store.AccountEmailStatus(r.Context(), actor)
			if err != nil {
				fail(w, r, 503)
				return
			}
		}
		pending := false
		if browser, err := r.Cookie("__Host-apgic_register"); err == nil && len(browser.Value) == 43 {
			if owner, ok := store.(interface {
				AccountEmailPending(context.Context, string, string) (bool, error)
			}); ok {
				pending, err = owner.AccountEmailPending(r.Context(), accountPairDigest("registration-browser:"+browser.Value), actor)
				if err != nil {
					fail(w, r, 503)
					return
				}
			}
		}
		writeJSON(w, 200, map[string]any{"registration_pending": pending, "registration_available": sender != nil, "authenticated": actor != "" && email != "", "legacy_session": actor != "" && email == "", "email": email, "privileged": privileged})
	})
	mux.HandleFunc("POST /v1/account/email/register", start("REGISTER"))
	mux.HandleFunc("POST /v1/account/email/reset", start("RESET"))
	mux.HandleFunc("POST /v1/account/email/resend", func(w http.ResponseWriter, r *http.Request) {
		var body request
		if !prepare(w, r, &body) {
			return
		}
		browser, err := r.Cookie("__Host-apgic_register")
		if sender == nil || err != nil || len(browser.Value) != 43 {
			fail(w, r, 400)
			return
		}
		var raw [32]byte
		if _, err := rand.Read(raw[:]); err != nil {
			fail(w, r, 503)
			return
		}
		token := base64.RawURLEncoding.EncodeToString(raw[:])
		actor, ok := current(w, r)
		if !ok {
			return
		}
		email, err := store.AccountEmailResend(r.Context(), accountPairDigest("registration-browser:"+browser.Value), accountPairDigest(token+":"+browser.Value), actor)
		if err != nil {
			fail(w, r, 429)
			return
		}
		if email != "" {
			http.SetCookie(w, &http.Cookie{Name: "__Host-apgic_register", Value: browser.Value, Path: "/", MaxAge: 1200, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			deliver(r.Context(), "RESEND", email, "https://apgic.ru/account#verify="+token)
		}
		writeJSON(w, 202, map[string]bool{"accepted": true})
	})
	mux.HandleFunc("POST /v1/account/email/complete", func(w http.ResponseWriter, r *http.Request) {
		var body request
		if !prepare(w, r, &body) {
			return
		}
		if len(body.Token) != 43 {
			fail(w, r, 400)
			return
		}
		hash := ""
		if body.Password != "" {
			if !acquire(w, r) {
				return
			}
			var err error
			hash, err = identity.HashAccountPassword(body.Password)
			<-slots
			if err != nil {
				fail(w, r, 400)
				return
			}
		}
		actor, ok := current(w, r)
		if !ok {
			return
		}
		digest := accountPairDigest(body.Token)
		if body.Verify {
			browser, err := r.Cookie("__Host-apgic_register")
			if err != nil || len(browser.Value) != 43 || body.Password != "" {
				fail(w, r, 400)
				return
			}
			digest = accountPairDigest(body.Token + ":" + browser.Value)
		}
		registrationHash := ""
		if body.Verify {
			var err error
			registrationHash, err = store.AccountEmailRegistrationHash(r.Context(), digest)
			if err != nil || registrationHash == "" {
				fail(w, r, 400)
				return
			}
		}
		completed, err := store.AccountEmailComplete(r.Context(), digest, actor, hash)
		if err != nil {
			fail(w, r, 400)
			return
		}
		if completed == actor {
			clear(w)
		}
		if body.Verify {
			http.SetCookie(w, &http.Cookie{Name: "__Host-apgic_register", Path: "/", MaxAge: -1, Secure: true, HttpOnly: true, SameSite: http.SameSiteLaxMode})
			email, privileged, err := store.AccountEmailStatus(r.Context(), completed)
			if err == nil && !privileged && email != "" {
				if registrationHash != "" {
					cookie, cookieErr := sessions.issuePaired(completed)
					id, idErr := persistentid.New()
					if cookieErr == nil && idErr == nil && store.AccountEmailSession(r.Context(), completed, registrationHash, "", id, accountPairDigest(cookie.Value), cookie.Expires, key, time.Now().UTC()) == nil {
						http.SetCookie(w, cookie)
						writeJSON(w, 200, map[string]bool{"completed": true, "authenticated": true})
						return
					}
				}
			}
		}
		writeJSON(w, 200, map[string]bool{"completed": true, "authenticated": false})
	})
	mux.HandleFunc("POST /v1/account/email/login", func(w http.ResponseWriter, r *http.Request) {
		var body request
		if !prepare(w, r, &body) {
			return
		}
		if body.Email == "" || !acquire(w, r) {
			if body.Email == "" {
				fail(w, r, 400)
			}
			return
		}
		actor, hash, err := store.AccountEmailLookup(r.Context(), body.Email)
		if hash == "" {
			hash = "$argon2id$v=19$m=65536,t=3,p=1$AAAAAAAAAAAAAAAAAAAAAA$AAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAAA"
		}
		valid := false
		if body.LoginProof != "" {
			valid = body.Password == "" && len(body.Code) == 6 && sessions.verifyEmailLoginProof(body.LoginProof, actor, hash, time.Now().UTC())
		} else {
			valid = identity.VerifyAccountPassword(body.Password, hash)
		}
		<-slots
		if err != nil || !valid || actor == "" {
			fail(w, r, 403)
			return
		}
		existing, ok := current(w, r)
		if !ok {
			return
		}
		if existing != "" && existing != actor {
			fail(w, r, 409)
			return
		}
		_, privileged, err := store.AccountEmailStatus(r.Context(), actor)
		if err != nil {
			fail(w, r, 503)
			return
		}
		if privileged && body.Code == "" && body.LoginProof == "" {
			proof, err := sessions.issueEmailLoginProof(actor, hash, time.Now().UTC())
			if err != nil {
				fail(w, r, 503)
				return
			}
			writeJSON(w, 200, map[string]any{"authenticated": false, "mfa_required": true, "login_proof": proof})
			return
		}
		if body.LoginProof != "" && !privileged {
			fail(w, r, 403)
			return
		}
		cookie, err := sessions.issuePaired(actor)
		if err != nil {
			fail(w, r, 503)
			return
		}
		id, err := persistentid.New()
		if err != nil {
			fail(w, r, 503)
			return
		}
		if err = store.AccountEmailSession(r.Context(), actor, hash, body.Code, id, accountPairDigest(cookie.Value), cookie.Expires, key, time.Now().UTC()); err != nil {
			fail(w, r, 403)
			return
		}
		http.SetCookie(w, cookie)
		writeJSON(w, 200, map[string]bool{"authenticated": true})
	})
	mux.HandleFunc("POST /v1/account/email/logout", func(w http.ResponseWriter, r *http.Request) {
		var body request
		if !prepare(w, r, &body) {
			return
		}
		actor, ok := current(w, r)
		if !ok {
			return
		}
		cookie, err := r.Cookie(clientSessionCookieName)
		if actor != "" && err == nil && strings.HasPrefix(cookie.Value, pairedSessionVersion+".") {
			if err = store.AccountEmailLogout(r.Context(), actor, accountPairDigest(cookie.Value)); err != nil {
				fail(w, r, 503)
				return
			}
		} else if actor != "" {
			// A legacy session may be the only key to existing data.
			fail(w, r, 409)
			return
		}
		clear(w)
		writeJSON(w, 200, map[string]bool{"signed_out": true})
	})
}
