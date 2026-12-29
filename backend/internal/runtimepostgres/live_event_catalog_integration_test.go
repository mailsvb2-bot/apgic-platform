package runtimepostgres

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func TestPublicLiveEventCatalogPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_PUBLIC_CATALOG_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated empty migrated database")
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
	org, err := store.CreateOrganization(owner, "Synthetic catalog owner")
	if err != nil {
		t.Fatal(err)
	}
	provider := id()
	if _, err = store.db.ExecContext(ctx, "INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)", provider, "test/"+provider); err != nil {
		t.Fatal(err)
	}
	now := time.Now().UTC()
	start := now.Add(time.Hour).Truncate(time.Microsecond)
	makeEvent := func(i int, publish bool) string {
		event, e := store.CreateLiveEvent(ctx, owner, org.ID, id(), liveevents.DraftInput{Title: fmt.Sprintf("Catalog event %03d", i), Format: liveevents.Webinar, StartsAt: start, EndsAt: start.Add(time.Hour), Capacity: 3, Currency: "RUB"}, now)
		if e != nil {
			t.Fatal(e)
		}
		if publish {
			if _, e = store.BindLiveMedia(ctx, owner, event.ID, liveevents.MediaRoom{EventID: event.ID, OrganizationID: org.ID, ProviderInstanceID: provider, ConferenceID: "catalog-room-" + id(), IntegrationID: "catalog-int-" + id(), ProviderReadyAt: now}); e != nil {
				t.Fatal(e)
			}
			if _, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Published, now); e != nil {
				t.Fatal(e)
			}
		}
		return event.ID
	}
	ids := make([]string, 101)
	for i := range ids {
		ids[i] = makeEvent(i, true)
	}
	hidden := makeEvent(101, false)
	sort.Strings(ids)
	api := httpapi.New(httpapi.Options{LiveEventsEnabled: true, LiveEvents: store, ClientSessionKey: []byte(strings.Repeat("x", 40))})
	get := func(after string, status int) liveevents.CatalogPage {
		path := "/v1/live-events"
		if after != "" {
			path += "?after=" + after
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		if w.Code != status {
			t.Fatalf("catalog status %d want %d body %s", w.Code, status, w.Body.String())
		}
		if w.Header().Get("Cache-Control") != "no-store" {
			t.Fatal("missing no-store")
		}
		var page liveevents.CatalogPage
		if status == 200 {
			if err = json.Unmarshal(w.Body.Bytes(), &page); err != nil {
				t.Fatal(err)
			}
		}
		return page
	}
	first := get("", 200)
	if len(first.Events) != 100 || first.NextCursor != ids[99] {
		t.Fatalf("first page len=%d cursor=%q", len(first.Events), first.NextCursor)
	}
	for i, event := range first.Events {
		if event.ID != ids[i] || event.State != liveevents.Published || event.OrganizerIdentityID != "" {
			t.Fatalf("order/visibility error %d", i)
		}
	}
	last := get(first.NextCursor, 200)
	if len(last.Events) != 1 || last.Events[0].ID != ids[100] || last.NextCursor != "" {
		t.Fatalf("last page %+v", last)
	}
	get(hidden, 409)
	if _, err = store.ChangeLiveEvent(ctx, owner, first.NextCursor, liveevents.Cancelled, now); err != nil {
		t.Fatal(err)
	}
	get(first.NextCursor, 409)
	refreshed := get("", 200)
	if len(refreshed.Events) != 100 || refreshed.NextCursor != "" || refreshed.Events[99].ID != ids[100] {
		t.Fatalf("refresh len=%d", len(refreshed.Events))
	}
	// A later organizer publication restores discoverability beyond the cap.
	makeEvent(102, true)
	if page := get("", 200); len(page.Events) != 100 || page.NextCursor == "" {
		t.Fatal("new publication not visible through pagination")
	}
}
