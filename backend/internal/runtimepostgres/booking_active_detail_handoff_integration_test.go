package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Normal signed reservation -> separate payment availability -> exact booking
// owner detail -> ordinary unpaid withdrawal. No bank/provider invocation.
func TestActiveBookingDetailHandoffPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_EXACT_SLOT_HOLD_TEST_DATABASE_URL")
	parsed, err := url.Parse(dsn)
	if dsn == "" || err != nil || parsed.Hostname() != "127.0.0.1" || !strings.Contains(parsed.Path, "test") || os.Getenv("APGIC_RUN_EXACT_SLOT_HOLD_BROWSER") != "1" {
		t.Skip("requires isolated local test database and browser")
	}
	t.Setenv("APGIC_TBANK_CONSULTATION_CHECKOUT_ENABLED", "false")
	t.Setenv("APGIC_ACADEMY_TBANK_WEBHOOK_ENABLED", "false")
	ctx := context.Background()
	store, err := Open(ctx, dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	id := func() string {
		v, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return v
	}
	seller := createDeletionOwner(t, store)
	if _, err = store.UpsertProfile(seller, "Ordinary booking handoff", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.DeclareCapability(seller, "anxiety"); err != nil {
		t.Fatal(err)
	}
	profile, err := store.SubmitEvidence(seller, "anxiety", "DIPLOMA", "synthetic-test-review:"+id())
	if err != nil {
		t.Fatal(err)
	}
	if err = store.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:ci"); err != nil {
		t.Fatal(err)
	}
	if err = store.ReviewProfile(seller, true, "reviewer:ci"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SavePublicDetails(ctx, seller, specialist.PublicDetails{Languages: []string{"ru"}}); err != nil {
		t.Fatal(err)
	}
	if err = store.ReviewProfile(seller, true, "reviewer:ci"); err != nil {
		t.Fatal(err)
	}
	if pub, e := store.Publish(seller, "anxiety"); e != nil || !pub.Allowed {
		t.Fatalf("publish %v %v", pub, e)
	}
	org, err := store.CreateOrganization(seller, "Synthetic booking handoff")
	if err != nil {
		t.Fatal(err)
	}
	org, err = store.CreateOrganizationDirection(seller, org.ID, "Consultations", "CONSULTATION")
	if err != nil {
		t.Fatal(err)
	}
	product, err := store.CreateOrganizationProduct(seller, org.ID, commerce.OrganizationProductDraft{Name: "Consultation", DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID, AuthorRefs: []string{"identity/" + seller}, RevenueBeneficiaryRef: "identity/" + seller})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.PublishOrganizationProduct(seller, org.ID, product.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	offer, err := store.CreateBookableOffer(seller, product.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte(strings.Repeat("q", 48))
	fixture := map[string]map[string]string{}
	for i, width := range []string{"390", "1440"} {
		owner := createDeletionOwner(t, store)
		intent, e := service.CreateIntentForIdentity(owner, "Мне тревожно")
		if e != nil {
			t.Fatal(e)
		}
		if _, e = service.ConfirmIntent(intent.ID, []string{"anxiety"}, nil, nil); e != nil {
			t.Fatal(e)
		}
		start := time.Now().UTC().Truncate(time.Minute).Add(time.Duration(48+i*2) * time.Hour)
		slot, e := store.AddBookableSlot(seller, offer.ID, start, start.Add(30*time.Minute))
		if e != nil {
			t.Fatal(e)
		}
		hold, e := service.AcquireExactLiveHold(ctx, owner, demand.ExactHoldSelection{HelpIntentID: intent.ID, SlotID: slot.ID, OfferID: offer.ID})
		if e != nil {
			t.Fatal(e)
		}
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", owner, id(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		fixture[width] = map[string]string{"owner": "__Host-apgic_session=" + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil)), "identity": owner, "hold": hold.ID, "booking": hold.BookingID}
	}
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, ClientSessionKey: key})
	server := httptest.NewServer(api)
	defer server.Close()
	encoded, _ := json.Marshal(fixture)
	harness, e := filepath.Abs("../../../apps/web/e2e/booking-active-detail-handoff-real.mjs")
	if e != nil {
		t.Fatal(e)
	}
	runCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(runCtx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_BOOKING_ACTIVE_HANDOFF_ORIGIN="+server.URL, "APGIC_BOOKING_ACTIVE_HANDOFF_FIXTURE="+string(encoded))
	output, e := cmd.CombinedOutput()
	if e != nil {
		t.Fatalf("active booking handoff %v %s", e, output)
	}
	t.Logf("%s", output)
	for _, row := range fixture {
		var state string
		var holds, orders int
		if e = store.db.QueryRow("SELECT state FROM booking_holds WHERE id=$1::uuid", row["hold"]).Scan(&state); e != nil || state != "RELEASED" {
			t.Fatalf("hold state %s %v", state, e)
		}
		if e = store.db.QueryRow("SELECT count(*) FROM booking_holds WHERE client_identity_id=$1::uuid", row["identity"]).Scan(&holds); e != nil || holds != 1 {
			t.Fatalf("hold count %d %v", holds, e)
		}
		if e = store.db.QueryRow("SELECT count(*) FROM orders o JOIN bookings b ON b.id=o.booking_id WHERE b.client_identity_id=$1::uuid", row["identity"]).Scan(&orders); e != nil || orders != 0 {
			t.Fatalf("order count %d %v", orders, e)
		}
	}
}
