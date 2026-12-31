package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
)

// Normal signed free draft creation; there is no provider or financial action.
func TestLiveOrganizerDraftReceiptPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_LIVE_ORGANIZER_LIFECYCLE_TEST_DATABASE_URL")
	if dsn == "" || os.Getenv("APGIC_RUN_LIVE_ORGANIZER_LIFECYCLE_BROWSER") != "1" {
		t.Skip("requires isolated migrated database and browser")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := academyID()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	owner := id()
	org, e := store.CreateOrganization(owner, "Synthetic receipt organizer")
	if e != nil {
		t.Fatal(e)
	}
	key := []byte(strings.Repeat("x", 40))
	payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", owner, id(), time.Now().Add(time.Hour).Unix())))
	mac := hmac.New(sha256.New, key)
	mac.Write([]byte(payload))
	cookie := "__Host-apgic_session=" + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, Organizations: store, ClientPersonal: store, ClientSessionKey: key})
	server := httptest.NewServer(api)
	defer server.Close()
	fixture, _ := json.Marshal(map[string]string{"owner": cookie, "org": org.ID})
	harness, e := filepath.Abs("../../../apps/web/e2e/live-organizer-draft-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_ORGANIZER_DRAFT_ORIGIN="+server.URL, "APGIC_ORGANIZER_DRAFT_FIXTURE="+string(fixture))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("real draft receipt journey %v %s", e, output)
	}
	t.Logf("%s", output)
	for _, width := range []string{"390", "1440"} {
		var eventID string
		var count int
		title := "Synthetic draft receipt " + width
		if e = store.db.QueryRowContext(ctx, "SELECT count(*),min(id::text) FROM live_events WHERE organization_id=$1::uuid AND title=$2 AND state='DRAFT' AND capacity=17 AND price_minor=0", org.ID, title).Scan(&count, &eventID); e != nil || count != 1 {
			t.Fatalf("expected one exact draft %s: %d %v", width, count, e)
		}
		if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM live_event_mutations WHERE actor_id=$1::uuid AND event_id=$2::uuid AND action='CREATE'", owner, eventID).Scan(&count); e != nil || count != 1 {
			t.Fatalf("expected one canonical create mutation %s: %d %v", width, count, e)
		}
		if e = store.db.QueryRowContext(ctx, "SELECT count(*) FROM outbox_events WHERE aggregate_ref=$1 AND event_type='live_event.created'", "live_event/"+eventID).Scan(&count); e != nil || count != 1 {
			t.Fatalf("expected one created event %s: %d %v", width, count, e)
		}
	}
}
