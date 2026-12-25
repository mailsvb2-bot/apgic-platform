package runtimepostgres

import (
	"context"
	"errors"
	"os"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/liveevents"
)

func TestLiveCommercialDraftProductIsolationPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_LIVE_COMMERCIAL_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("requires isolated migrated database")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.LiveEventsReady(ctx); err != nil {
		t.Fatal(err)
	}
	id := func() string {
		v, e := academyID()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	owner, foreign, buyer := id(), id(), id()
	org, e := store.CreateOrganization(owner, "Commercial live test")
	if e != nil {
		t.Fatal(e)
	}
	org, e = store.CreateOrganizationDirection(owner, org.ID, "Webinars", "WEBINAR")
	if e != nil {
		t.Fatal(e)
	}
	other, e := store.CreateOrganization(foreign, "Other organization")
	if e != nil {
		t.Fatal(e)
	}
	other, e = store.CreateOrganizationDirection(foreign, other.ID, "Groups", "GROUP")
	if e != nil {
		t.Fatal(e)
	}
	makeProduct := func(owner, org, direction string, publish bool) string {
		p, e := store.CreateOrganizationProduct(owner, org, commerce.OrganizationProductDraft{Name: "Isolated event product", DirectionID: direction, CommercialOwnerRef: "organization/" + org, AuthorRefs: []string{"identity/" + owner}, RevenueBeneficiaryRef: "identity/" + owner})
		if e != nil {
			t.Fatal(e)
		}
		if publish {
			if _, e = store.PublishOrganizationProduct(owner, org, p.ID, time.Now().UTC()); e != nil {
				t.Fatal(e)
			}
		}
		return p.ID
	}
	good := makeProduct(owner, org.ID, org.Directions[0].ID, true)
	draft := makeProduct(owner, org.ID, org.Directions[0].ID, false)
	wrong := makeProduct(foreign, other.ID, other.Directions[0].ID, true)
	now := time.Now().UTC().Truncate(time.Microsecond)
	in := liveevents.DraftInput{Title: "Paid webinar", Format: liveevents.Webinar, StartsAt: now.Add(time.Hour), EndsAt: now.Add(2 * time.Hour), Capacity: 2, PriceMinor: 12345, ProductID: good, Currency: "RUB"}
	for _, bad := range []string{draft, wrong} {
		candidate := in
		candidate.ProductID = bad
		if _, e = store.CreateLiveEvent(ctx, owner, org.ID, id(), candidate, now); !errors.Is(e, liveevents.ErrForbidden) {
			t.Fatalf("invalid product admitted: %v", e)
		}
	}
	if _, e = store.CreateLiveEvent(ctx, foreign, org.ID, id(), in, now); !errors.Is(e, liveevents.ErrForbidden) {
		t.Fatalf("foreign owner admitted: %v", e)
	}
	sameKey := id()
	event, e := store.CreateLiveEvent(ctx, owner, org.ID, sameKey, in, now)
	if e != nil || event.ProductID != good || event.PriceMinor != 12345 || event.State != liveevents.Draft || event.CommercialStatus != "PAYMENT_NOT_CONFIGURED" {
		t.Fatalf("draft %+v %v", event, e)
	}
	again, e := store.CreateLiveEvent(ctx, owner, org.ID, sameKey, in, now)
	if e != nil || again.ID != event.ID {
		t.Fatalf("replay %+v %v", again, e)
	}
	changed := in
	changed.PriceMinor++
	if _, e = store.CreateLiveEvent(ctx, owner, org.ID, sameKey, changed, now); !errors.Is(e, liveevents.ErrConflict) {
		t.Fatalf("changed quote replay %v", e)
	}
	if _, e = store.CreateLiveEvent(ctx, owner, org.ID, id(), in, now); !errors.Is(e, liveevents.ErrConflict) {
		t.Fatalf("duplicate product %v", e)
	}
	if _, e = store.LiveEvent(ctx, event.ID, foreign); !errors.Is(e, liveevents.ErrNotFound) {
		t.Fatalf("foreign draft exposed %v", e)
	}
	if _, e = store.LiveEvent(ctx, event.ID, ""); !errors.Is(e, liveevents.ErrNotFound) {
		t.Fatalf("public draft exposed %v", e)
	}
	if list, e := store.ListLiveEvents(ctx); e != nil {
		t.Fatal(e)
	} else {
		for _, item := range list {
			if item.ID == event.ID {
				t.Fatal("paid draft public")
			}
		}
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Published, now); !errors.Is(e, liveevents.ErrPaymentRequired) {
		t.Fatalf("published paid draft: %v", e)
	}
	if _, e = store.LiveMediaSetupEvent(ctx, owner, event.ID); !errors.Is(e, liveevents.ErrPaymentRequired) {
		t.Fatalf("remote preparation on paid draft: %v", e)
	}
	if _, e = store.RegisterLiveEvent(ctx, buyer, event.ID, now); !errors.Is(e, liveevents.ErrNotFound) {
		t.Fatalf("paid draft free registration: %v", e)
	}
	if _, e = store.db.ExecContext(ctx, "INSERT INTO identities(id) VALUES($1::uuid) ON CONFLICT DO NOTHING", buyer); e != nil {
		t.Fatal(e)
	}
	if _, e = store.db.ExecContext(ctx, "INSERT INTO live_event_registrations(id,event_id,identity_id) VALUES($1::uuid,$2::uuid,$3::uuid)", id(), event.ID, buyer); e == nil || !strings.Contains(e.Error(), "paid checkout required") {
		t.Fatalf("raw SQL registration bypass %v", e)
	}
	if _, e = store.db.ExecContext(ctx, "UPDATE live_events SET product_id=$1::uuid WHERE id=$2::uuid", wrong, event.ID); e == nil || !strings.Contains(e.Error(), "product is immutable") {
		t.Fatalf("raw SQL product change %v", e)
	}
	if _, e = store.db.ExecContext(ctx, "UPDATE live_events SET state='PUBLISHED' WHERE id=$1::uuid", event.ID); e == nil || !strings.Contains(e.Error(), "paid checkout not configured") {
		t.Fatalf("raw SQL publication %v", e)
	}
	var orders, registrations int
	if e = store.db.QueryRowContext(ctx, `SELECT (SELECT count(*) FROM orders WHERE product_id=$1::uuid),(SELECT count(*) FROM live_event_registrations WHERE event_id=$2::uuid)`, good, event.ID).Scan(&orders, &registrations); e != nil || orders != 0 || registrations != 0 {
		t.Fatalf("unexpected charge or seat %d/%d %v", orders, registrations, e)
	}
	restarted, e := Open(ctx, dsn)
	if e != nil {
		t.Fatal(e)
	}
	defer restarted.Close()
	saved, e := restarted.LiveEvent(ctx, event.ID, owner)
	if e != nil || saved.ProductID != good || saved.PriceMinor != event.PriceMinor {
		t.Fatalf("restart %+v %v", saved, e)
	}
	// No in-flight order: cancelling a private draft releases the product
	// binding for reuse, retaining the immutable historical quote.
	if _, e = store.ChangeLiveEvent(ctx, owner, event.ID, liveevents.Cancelled, now); e != nil {
		t.Fatal(e)
	}
	in.Format = liveevents.Group
	var wg sync.WaitGroup
	results := make(chan error, 2)
	for i := 0; i < 2; i++ {
		key := id()
		wg.Add(1)
		go func() { defer wg.Done(); _, e := store.CreateLiveEvent(ctx, owner, org.ID, key, in, now); results <- e }()
	}
	wg.Wait()
	close(results)
	accepted, rejected := 0, 0
	for e := range results {
		if e == nil {
			accepted++
		} else if errors.Is(e, liveevents.ErrConflict) {
			rejected++
		} else {
			t.Fatal(e)
		}
	}
	if accepted != 1 || rejected != 1 {
		t.Fatalf("concurrent product binding %d/%d", accepted, rejected)
	}
	// Existing free route remains fully operational and never acquires
	// commercial truth.
	in.PriceMinor = 0
	in.ProductID = ""
	free, e := store.CreateLiveEvent(ctx, owner, org.ID, id(), in, now)
	if e != nil || free.CommercialStatus != "FREE_REGISTRATION" {
		t.Fatalf("free draft %+v %v", free, e)
	}
	provider := id()
	if _, e = store.db.ExecContext(ctx, `INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref) VALUES($1::uuid,'COMMUNICATION_PROVIDER','CI_SFU','ACTIVE',$2)`, provider, "ci/"+provider); e != nil {
		t.Fatal(e)
	}
	if _, e = store.BindLiveMedia(ctx, owner, free.ID, liveevents.MediaRoom{EventID: free.ID, OrganizationID: org.ID, ProviderInstanceID: provider, ConferenceID: "test-free-" + id(), IntegrationID: "test-" + id(), ProviderReadyAt: now}); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, free.ID, liveevents.Published, now); e != nil {
		t.Fatal(e)
	}
	if r, e := store.RegisterLiveEvent(ctx, buyer, free.ID, now); e != nil || r.State != "REGISTERED" {
		t.Fatalf("free registration %+v %v", r, e)
	}
	if _, e = store.CancelLiveRegistration(ctx, buyer, free.ID, now.Add(time.Second)); e != nil {
		t.Fatal(e)
	}
	if _, e = store.ChangeLiveEvent(ctx, owner, free.ID, liveevents.Cancelled, now.Add(time.Second)); e != nil {
		t.Fatal(e)
	}
}
