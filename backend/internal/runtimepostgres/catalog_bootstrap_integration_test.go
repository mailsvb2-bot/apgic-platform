package runtimepostgres

import (
	"context"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Real PostgreSQL, synthetic catalog only. Keep the existing 3s owner deadline.
func TestCatalogBootstrapCanonicalOwnersAcross168Slots(t *testing.T) {
	dsn := os.Getenv("APGIC_CONNECTOR_DELIVERY_TEST_DATABASE_URL")
	if dsn == "" {
		t.Skip("isolated integration database not configured")
	}
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	nonce, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	owners := make([]string, 4)
	slots := make([]demand.Slot, 0, 168)
	start := time.Now().UTC().Truncate(time.Second).Add(24 * time.Hour)
	for i := range owners {
		owners[i] = fmt.Sprintf("spec-bootstrap-%s-%d", nonce, i)
		for j := 0; j < 42; j++ {
			at := start.Add(time.Duration(j) * time.Hour)
			slots = append(slots, demand.Slot{ID: fmt.Sprintf("bootstrap-%s-%d-%d", nonce, i, j), SpecialistID: owners[i], StartsAt: at, EndsAt: at.Add(30 * time.Minute), Exclusive: true})
		}
	}
	// Interleave owners so a last-owner-only cache cannot distort the proof.
	ordered := make([]demand.Slot, 0, len(slots))
	for j := 0; j < 42; j++ {
		for i := 0; i < 4; i++ {
			ordered = append(ordered, slots[i*42+j])
		}
	}
	checked := func(label string, input []demand.Slot) []demand.Slot {
		t.Helper()
		began := time.Now()
		actual, e := store.BootstrapCatalog(input)
		elapsed := time.Since(began)
		t.Logf("CATALOG_BOOTSTRAP_%s slots=%d elapsed=%s", label, len(input), elapsed)
		if e != nil {
			t.Fatalf("%s: %v", label, e)
		}
		return actual
	}
	sameSlots := func(a, b []demand.Slot) bool {
		if len(a) != len(b) {
			return false
		}
		for i, x := range a {
			y := b[i]
			if x.ID != y.ID || x.SpecialistID != y.SpecialistID || x.OfferID != y.OfferID || x.Topic != y.Topic || !x.StartsAt.Equal(y.StartsAt) || !x.EndsAt.Equal(y.EndsAt) || x.Exclusive != y.Exclusive {
				return false
			}
		}
		return true
	}
	result := checked("FIRST", ordered)
	if !sameSlots(result, ordered) {
		t.Fatal("catalog order or canonical slots changed")
	}
	for _, owner := range owners {
		identity, e := catalogSpecialistIdentityUUID(owner)
		if e != nil {
			t.Fatal(e)
		}
		p, e := catalogProductForSpecialist(owner)
		if e != nil {
			t.Fatal(e)
		}
		var valid bool
		var count int
		e = store.db.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities i JOIN identity_roles r ON r.identity_id=i.id JOIN organization_memberships m ON m.identity_id=i.id JOIN organization_ownerships w ON w.identity_id=i.id AND w.organization_id=m.organization_id JOIN organizations o ON o.id=w.organization_id JOIN organization_directions d ON d.organization_id=o.id JOIN products p ON p.organization_direction_id=d.id WHERE i.id=$1::uuid AND r.role_code='SPECIALIST' AND o.id=$2::uuid AND o.status='ACTIVE' AND m.status='ACTIVE' AND w.status='ACTIVE' AND d.id=$3::uuid AND d.status='ACTIVE' AND p.id=$4::uuid AND p.status='PUBLISHED' AND p.owner_id=o.id AND p.owner_type='ORGANIZATION' AND p.commercial_owner_ref=$5 AND p.revenue_beneficiary_ref=$6 AND p.author_refs=ARRAY[$7]::text[]), (SELECT count(*) FROM booking_slots WHERE specialist_identity_id=$1::uuid AND product_id=$4::uuid AND tenant_scope='catalog/conformance')`, identity, p.organizationID, p.directionID, p.productID, p.commercialOwnerRef, p.beneficiaryRef, p.authorRef).Scan(&valid, &count)
		if e != nil || !valid || count != 42 {
			t.Fatalf("owner or slots not exact valid=%v count=%d err=%v", valid, count, e)
		}
	}
	replay := append([]demand.Slot(nil), ordered...)
	for i := range replay {
		replay[i].StartsAt = replay[i].StartsAt.Add(time.Minute)
		replay[i].EndsAt = replay[i].EndsAt.Add(time.Minute)
		replay[i].Exclusive = false
	}
	if got := checked("REPLAY", replay); !sameSlots(got, ordered) {
		t.Fatal("replay overwrote canonical slot times or order")
	}
	inactive, e := catalogProductForSpecialist(owners[0])
	if e != nil {
		t.Fatal(e)
	}
	if _, e = store.db.ExecContext(ctx, "UPDATE organization_directions SET status='ARCHIVED',archived_at=now() WHERE id=$1::uuid", inactive.directionID); e != nil {
		t.Fatal(e)
	}
	if got := checked("INACTIVE", ordered); len(got) != 126 {
		t.Fatalf("inactive owner exposed %d slots", len(got))
	} else {
		for _, row := range got {
			if row.SpecialistID == owners[0] {
				t.Fatal("archived direction exposed")
			}
		}
	}
	// New synthetic slot must roll back when a later exact slot links another owner.
	newOwner := "spec-bootstrap-rollback-" + nonce
	newSlot := demand.Slot{ID: "bootstrap-rollback-" + nonce, SpecialistID: newOwner, StartsAt: start, EndsAt: start.Add(30 * time.Minute), Exclusive: true}
	conflict := slots[42]
	conflict.SpecialistID = owners[2]
	began := time.Now()
	if _, e = store.BootstrapCatalog([]demand.Slot{newSlot, conflict}); e == nil || !strings.Contains(e.Error(), "different product") {
		t.Fatalf("wrong linked product was not rejected: %v", e)
	}
	t.Logf("CATALOG_BOOTSTRAP_CONFLICT elapsed=%s", time.Since(began))
	newSlotID, _ := catalogSlotUUID(newSlot.ID)
	newProduct, _ := catalogProductForSpecialist(newOwner)
	var count int
	if e = store.db.QueryRowContext(ctx, "SELECT (SELECT count(*) FROM booking_slots WHERE id=$1::uuid)+(SELECT count(*) FROM products WHERE id=$2::uuid)", newSlotID, newProduct.productID).Scan(&count); e != nil || count != 0 {
		t.Fatalf("partial catalog writes survived rollback count=%d err=%v", count, e)
	}
}
