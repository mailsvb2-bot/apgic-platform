package runtimepostgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/identity"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

func TestVerifiedEmailLifecyclePostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_ORGANIZATION_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("migrated PostgreSQL required")
	}
	ctx := context.Background()
	db, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	newID := func() string {
		t.Helper()
		id, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	actor := newID()
	if _, err = db.db.ExecContext(ctx, "INSERT INTO identities(id) VALUES($1::uuid)", actor); err != nil {
		t.Fatal(err)
	}
	email := actor + "@example.test"
	token := strings.Repeat("a", 28) + actor
	hash, err := identity.HashAccountPassword("initial-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if sent, e := db.AccountEmailStart(ctx, email, actor, token, "", "REGISTER"); e != nil || !sent {
		t.Fatalf("register: %v %v", sent, e)
	}
	if _, e := db.AccountEmailComplete(ctx, token, newID(), hash); !errors.Is(e, identity.ErrEmailCredential) {
		t.Fatalf("foreign identity accepted: %v", e)
	}
	if got, e := db.AccountEmailComplete(ctx, token, actor, hash); e != nil || got != actor {
		t.Fatalf("identity changed: %s %v", got, e)
	}
	if _, e := db.AccountEmailComplete(ctx, token, actor, hash); !errors.Is(e, identity.ErrEmailCredential) {
		t.Fatalf("replayed link: %v", e)
	}
	if got, e := db.VerifiedAccountIdentity(ctx, email); e != nil || got != actor {
		t.Fatalf("verified lookup: %s %v", got, e)
	}
	if blocked, e := db.AccountEmailLegacyBlocked(ctx, actor); e != nil || !blocked {
		t.Fatalf("legacy session not blocked: %v %v", blocked, e)
	}
	digest := strings.Repeat("b", 28) + actor
	if err = db.AccountEmailSession(ctx, actor, hash, "", newID(), digest, time.Now().Add(time.Hour), [32]byte{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if active, e := db.AccountPairedSessionActive(actor, digest); e != nil || !active {
		t.Fatalf("session missing: %v %v", active, e)
	}
	reset := strings.Repeat("c", 28) + actor
	if sent, e := db.AccountEmailStart(ctx, email, "", reset, "", "RESET"); e != nil || !sent {
		t.Fatalf("reset: %v %v", sent, e)
	}
	newHash, err := identity.HashAccountPassword("replacement-password-123")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = db.AccountEmailComplete(ctx, reset, "", newHash); err != nil {
		t.Fatal(err)
	}
	if active, e := db.AccountPairedSessionActive(actor, digest); e != nil || active {
		t.Fatalf("old session survived: %v %v", active, e)
	}
	if err = db.AccountEmailSession(ctx, actor, hash, "", newID(), digest, time.Now().Add(time.Hour), [32]byte{}, time.Now()); !errors.Is(err, identity.ErrEmailCredential) {
		t.Fatalf("old password accepted: %v", err)
	}
	fresh := strings.Repeat("d", 28) + actor
	if err = db.AccountEmailSession(ctx, actor, newHash, "", newID(), fresh, time.Now().Add(time.Hour), [32]byte{}, time.Now()); err != nil {
		t.Fatal(err)
	}
	if err = db.SetPlatformAdminGrant(ctx, actor, "test-operator", "test-email-authority", false); err != nil {
		t.Fatal(err)
	}
	if active, e := db.AccountPairedSessionActive(actor, fresh); e != nil || active {
		t.Fatalf("pre-grant session survived: %v %v", active, e)
	}
	if err = db.AccountEmailSession(ctx, actor, newHash, "", newID(), strings.Repeat("e", 28)+actor, time.Now().Add(time.Hour), [32]byte{}, time.Now()); !errors.Is(err, identity.ErrEmailCredential) {
		t.Fatalf("privileged login without MFA: %v", err)
	}
}
