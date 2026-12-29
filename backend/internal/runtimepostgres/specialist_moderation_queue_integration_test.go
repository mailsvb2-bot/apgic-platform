package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base32"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

func TestSpecialistModerationQueueContinuationPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_MODERATION_QUEUE_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated empty migrated database")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	actor := createDeletionOwner(t, store)
	if _, err = store.UpsertProfile(actor, "Synthetic moderator own profile", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	key := [32]byte{1, 2, 3}
	secretEncoded, err := store.ProvisionSpecialistModerator(ctx, actor, "ci", "queue-only", key)
	if err != nil {
		t.Fatal(err)
	}
	secret, err := base32.StdEncoding.WithPadding(base32.NoPadding).DecodeString(secretEncoded)
	if err != nil {
		t.Fatal(err)
	}
	ids := map[string]bool{}
	for i := 0; i < 51; i++ {
		id := createDeletionOwner(t, store)
		p, e := store.UpsertProfile(id, fmt.Sprintf("Queue specialist %02d", i), "PSYCHOLOGIST")
		if e != nil {
			t.Fatal(e)
		}
		ids[p.ID] = true
	}
	sessionKey := []byte(strings.Repeat("x", 40))
	cookie := func(identity string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", identity, createDeletionOwner(t, store), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, sessionKey)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	api := httpapi.New(httpapi.Options{Specialists: store, ClientSessionKey: sessionKey, ModerationMFAKey: key})
	call := func(who, cursor string, want int) specialist.ModerationPage {
		path := "/v1/admin/specialists/pending"
		if cursor != "" {
			path += "?after=" + url.QueryEscape(cursor)
		}
		req := httptest.NewRequest(http.MethodGet, path, nil)
		if who != "" {
			req.AddCookie(cookie(who))
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, req)
		if w.Code != want {
			t.Fatalf("queue status=%d want=%d body=%s", w.Code, want, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
		var page specialist.ModerationPage
		if want == 200 {
			if w.Header().Get("X-APGIC-Admin-Identity") != who {
				t.Fatal("missing exact moderator identity")
			}
			if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		if want != 200 && strings.Contains(w.Body.String(), "Queue specialist") {
			t.Fatal("private queue leaked")
		}
		return page
	}
	first := call(actor, "", 200)
	if len(first.Profiles) != 50 || first.NextCursor == "" {
		t.Fatalf("first page len=%d cursor=%q", len(first.Profiles), first.NextCursor)
	}
	for _, p := range first.Profiles {
		if !ids[p.ID] || p.IdentityID == actor {
			t.Fatal("foreign or own profile in queue")
		}
		delete(ids, p.ID)
	}
	last := call(actor, first.NextCursor, 200)
	if len(last.Profiles) != 1 || !ids[last.Profiles[0].ID] || last.NextCursor != "" {
		t.Fatal("missing 51st profile")
	}
	call(createDeletionOwner(t, store), first.NextCursor, 403)
	call(actor, "invalid", 400)
	// A canonical moderator decision removes the exact timestamp-bound anchor.
	anchor := first.Profiles[49]
	now := time.Now().UTC()
	if err = store.ModerateSpecialist(ctx, actor, anchor.IdentityID, "profile", false, financeMFACode(secret, now.Unix()/30), key, now); err != nil {
		t.Fatal(err)
	}
	call(actor, first.NextCursor, 409)
	refreshed := call(actor, "", 200)
	if len(refreshed.Profiles) != 50 || refreshed.NextCursor != "" {
		t.Fatal("refresh did not expose remaining queue")
	}
	if err = store.RevokeSpecialistModerator(ctx, actor); err != nil {
		t.Fatal(err)
	}
	call(actor, first.NextCursor, 403)
}
