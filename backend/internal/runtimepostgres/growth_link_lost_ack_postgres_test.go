package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Each viewport gets its own actual qualified specialist and published offer.
// Nothing in this fixture uses a real provider, user, advertisement or payment.
type growthLostAckFixture struct {
	Width   int    `json:"width"`
	Owner   string `json:"owner"`
	OwnerID string `json:"owner_id"`
	OfferID string `json:"offer_id"`
}

func TestGrowthOwnedLinkLostAcknowledgementPostgres(t *testing.T) {
	dsn := os.Getenv("APGIC_GROWTH_LOST_ACK_TEST_DATABASE_URL")
	u, err := url.Parse(dsn)
	if dsn == "" || err != nil || u.Hostname() != "127.0.0.1" || !strings.Contains(u.Path, "test") {
		t.Skip("requires isolated loopback synthetic PostgreSQL")
	}
	if os.Getenv("APGIC_RUN_GROWTH_LOST_ACK_BROWSER") != "1" {
		t.Skip("requires actual signed browser harness")
	}
	store, err := Open(context.Background(), dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	db, err := sql.Open("pgx", dsn)
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	// Independent fixture-only keys; no production signing material.
	sessionKey := []byte(strings.Repeat("x", 48))
	growthKey := []byte(strings.Repeat("g", 48))
	sign := func(actor string) string {
		t.Helper()
		session, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, session, time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, sessionKey)
		mac.Write([]byte(payload))
		return (&http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}).String()
	}
	seed := func(width int) growthLostAckFixture {
		t.Helper()
		owner, err := persistentid.New()
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.UpsertProfile(owner, fmt.Sprintf("Synthetic Growth specialist %d", width), "PSYCHOLOGIST"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.DeclareCapability(owner, "anxiety"); err != nil {
			t.Fatal(err)
		}
		profile, err := store.SubmitEvidence(owner, "anxiety", "DIPLOMA", "synthetic-reviewed-growth-qualification")
		if err != nil || len(profile.Evidence) == 0 {
			t.Fatalf("growth qualification fixture: %v", err)
		}
		if err := store.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:postgres-growth-test"); err != nil {
			t.Fatal(err)
		}
		if err := store.ReviewProfile(owner, true, "reviewer:postgres-growth-test"); err != nil {
			t.Fatal(err)
		}
		if _, err := store.SavePublicDetails(context.Background(), owner, specialist.PublicDetails{Languages: []string{"ru", "en"}}); err != nil {
			t.Fatal(err)
		}
		if err := store.ReviewProfile(owner, true, "reviewer:postgres-growth-test"); err != nil {
			t.Fatal(err)
		}
		published, err := store.Publish(owner, "anxiety")
		if err != nil || !published.Allowed {
			t.Fatalf("publish current qualified specialist: %#v %v", published, err)
		}
		org, err := store.CreateOrganization(owner, fmt.Sprintf("Synthetic Growth organization %d", width))
		if err != nil {
			t.Fatal(err)
		}
		org, err = store.CreateOrganizationDirection(owner, org.ID, "Consultations", "CONSULTATION")
		if err != nil || len(org.Directions) == 0 {
			t.Fatalf("create actual direction: %#v %v", org, err)
		}
		product, err := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{
			Name: "Synthetic consultation", DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID,
			AuthorRefs: []string{"identity/" + owner}, RevenueBeneficiaryRef: "identity/" + owner,
		})
		if err != nil {
			t.Fatal(err)
		}
		if _, err := store.PublishOrganizationProduct(owner, org.ID, product.ID, time.Now().UTC()); err != nil {
			t.Fatal(err)
		}
		offer, err := store.CreateBookableOffer(owner, product.ID, "anxiety", 190000)
		if err != nil || offer.State != "ACTIVE" || offer.ID == "" {
			t.Fatalf("create current bookable offer: %#v %v", offer, err)
		}
		var qualified bool
		if err := db.QueryRow("SELECT apgic_live_offer_valid($1::uuid)", offer.ID).Scan(&qualified); err != nil || !qualified {
			t.Fatalf("not an eligible live offer: %v", err)
		}
		return growthLostAckFixture{Width: width, Owner: sign(owner), OwnerID: owner, OfferID: offer.ID}
	}
	fixtures := []growthLostAckFixture{seed(390), seed(1440)}
	api := httpapi.New(httpapi.Options{Specialists: store, Growth: store, ClientSessionKey: sessionKey, GrowthSigningKey: growthKey})
	server := httptest.NewServer(api)
	defer server.Close()
	data, err := json.Marshal(fixtures)
	if err != nil {
		t.Fatal(err)
	}
	harness, err := filepath.Abs("../../../apps/web/e2e/growth-link-lost-ack-real.mjs")
	if err != nil {
		t.Fatal(err)
	}
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, "node", harness)
	cmd.Env = append(os.Environ(), "APGIC_GROWTH_LOST_ACK_ORIGIN="+server.URL, "APGIC_GROWTH_LOST_ACK_FIXTURES="+string(data))
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("signed Growth browser: %v %s", err, out)
	}
	t.Logf("%s", out)
	for _, f := range fixtures {
		var n int
		if err := db.QueryRow("SELECT count(*) FROM growth_links WHERE issuer_identity_id=$1::uuid AND specialist_offer_id=$2::uuid", f.OwnerID, f.OfferID).Scan(&n); err != nil || n != 1 {
			t.Fatalf("width %d duplicate growth links: %d %v", f.Width, n, err)
		}
		var id, state string
		var revoked bool
		if err := db.QueryRow("SELECT id::text,state,revoked_at IS NOT NULL FROM growth_links WHERE issuer_identity_id=$1::uuid AND specialist_offer_id=$2::uuid", f.OwnerID, f.OfferID).Scan(&id, &state, &revoked); err != nil || state != "REVOKED" || !revoked {
			t.Fatalf("width %d exact revoke not durable: %s %v", f.Width, state, err)
		}
		if err := db.QueryRow("SELECT count(*) FROM growth_touches WHERE link_id=$1::uuid", id).Scan(&n); err != nil || n != 1 {
			t.Fatalf("width %d historic touch not preserved: %d %v", f.Width, n, err)
		}
		report, err := store.SpecialistGrowthReport(f.OwnerID)
		if err != nil || len(report) != 1 || report[0].LinkID != id || report[0].OfferID != f.OfferID || report[0].State != "REVOKED" || report[0].Touches != 1 || report[0].HelpIntents != 0 || report[0].ConfirmedBookings != 0 || report[0].ProviderPaidOrders != 0 {
			t.Fatalf("width %d historic provider-free funnel: %#v %v", f.Width, report, err)
		}
		t.Logf("SIGNED_PG_GROWTH_EXACT_LINK_HISTORY_OK %d", f.Width)
	}
}
