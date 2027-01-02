package runtimepostgres

import (
	"context"
	"crypto/ed25519"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/booking"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/connector"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Run only against an isolated, migrated PostgreSQL integration database.
// An external provider is simulated cryptographically; no funds move.
func TestSignedConsultationPersistsAcrossAPIStoreRestart(t *testing.T) {
	databaseURL := os.Getenv("APGIC_CONNECTOR_DELIVERY_TEST_DATABASE_URL")
	if databaseURL == "" {
		t.Skip("isolated connector integration database is not configured")
	}
	ctx := context.Background()
	store, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	service, err := demand.NewConformanceServiceWithStores(nil, store, store)
	if err != nil {
		t.Fatal(err)
	}
	// The browser obtains a real signed session cookie from the first API handler.
	sessionKey := []byte("isolated-integration-client-session-key-123")
	firstAPI := httpapi.New(httpapi.Options{Demand: service, ClientSessionKey: sessionKey})
	entry := httptest.NewRecorder()
	firstAPI.ServeHTTP(entry, httptest.NewRequest(http.MethodPost, "/v1/help-intents",
		strings.NewReader(`{"free_text":"бессонница"}`)))
	if entry.Code != http.StatusCreated {
		t.Fatalf("entry status=%d body=%s", entry.Code, entry.Body.String())
	}
	var intent demand.Intent
	if err := json.Unmarshal(entry.Body.Bytes(), &intent); err != nil {
		t.Fatal(err)
	}
	var sessionCookie *http.Cookie
	for _, cookie := range entry.Result().Cookies() {
		if cookie.Name == "__Host-apgic_session" {
			sessionCookie = cookie
		}
	}
	if sessionCookie == nil {
		t.Fatal("trusted browser session was not issued")
	}
	if _, err = service.ConfirmIntent(intent.ID, []string{"sleep"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	slots, err := service.Slots("spec-lebedeva")
	if err != nil || len(slots) == 0 {
		t.Fatalf("slots=%d error=%v", len(slots), err)
	}
	hold, err := service.AcquireHold(intent.ID, slots[0].ID, intent.ClientIdentityID)
	if err != nil {
		t.Fatal(err)
	}
	// Unlike an artificial direct UPDATE of bookings, the payment boundary is
	// exercised end-to-end: signed PSP webhook -> canonical payment evidence ->
	// persistent economic ledger -> PostgreSQL CONFIRMED booking.
	checkout, err := service.CreateCheckout(hold.ID, intent.ClientIdentityID, "SBP")
	if err != nil {
		t.Fatal(err)
	}
	if checkout.APGICAcceptsFunds || checkout.ExecutionOwner != "EXTERNAL_PROVIDER" {
		t.Fatalf("payment custody is not external: %#v", checkout)
	}
	// Payment connector keys are provider-scoped: only the provider named
	// in the immutable checkout may sign its economic CAPTURED event.
	paymentConnectorID := checkout.ProviderID
	paymentPublic, paymentPrivate, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	paymentKeys := connectorWebhookKeyMap{paymentConnectorID + "/payment-key": paymentPublic}
	paymentAPI := httpapi.New(httpapi.Options{
		Demand: service, ProviderWebhookKeys: paymentKeys, ClientSessionKey: sessionKey,
	})
	paymentEventID := "payment-capture-" + hold.BookingID
	paymentPayload, err := json.Marshal(map[string]any{
		"provider_id":       checkout.ProviderID,
		"provider_event_id": paymentEventID,
		"order_id":          checkout.OrderID,
		"amount_minor":      checkout.AmountMinor,
		"currency":          checkout.Currency,
		"outcome":           "CAPTURED",
	})
	if err != nil {
		t.Fatal(err)
	}
	paymentEnvelope := connector.WebhookEnvelope{
		ConnectorInstanceID: paymentConnectorID,
		ExternalEventID:     paymentEventID,
		StreamID:            "payment/" + checkout.OrderID,
		Sequence:            1,
		KeyID:               "payment-key",
		OccurredAt:          time.Now().UTC(),
		Payload:             paymentPayload,
	}
	paymentRaw := connectorWebhookSigningPayload{
		ConnectorInstanceID: paymentEnvelope.ConnectorInstanceID,
		ExternalEventID:     paymentEnvelope.ExternalEventID,
		StreamID:            paymentEnvelope.StreamID,
		Sequence:            paymentEnvelope.Sequence,
		KeyID:               paymentEnvelope.KeyID,
		OccurredAt:          paymentEnvelope.OccurredAt,
		Payload:             paymentEnvelope.Payload,
	}
	paymentBytes, err := json.Marshal(paymentRaw)
	if err != nil {
		t.Fatal(err)
	}
	postPayment := func(event connector.WebhookEnvelope) (int, string) {
		body, marshalErr := json.Marshal(event)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		response := httptest.NewRecorder()
		paymentAPI.ServeHTTP(response,
			httptest.NewRequest(http.MethodPost, "/v1/provider-webhooks", strings.NewReader(string(body))))
		return response.Code, response.Body.String()
	}
	forgedPayment := paymentEnvelope
	forgedPayment.Signature = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
	if status, body := postPayment(forgedPayment); status != http.StatusUnauthorized {
		t.Fatalf("forged payment accepted: HTTP %d body=%s", status, body)
	}
	paymentEnvelope.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(paymentPrivate, paymentBytes))
	if status, body := postPayment(paymentEnvelope); status != http.StatusCreated {
		t.Fatalf("signed payment capture rejected: HTTP %d body=%s", status, body)
	}
	if status, body := postPayment(paymentEnvelope); status != http.StatusOK {
		t.Fatalf("replayed payment was not idempotent: HTTP %d body=%s", status, body)
	}
	confirmed, err := service.HoldStatus(hold.ID, intent.ClientIdentityID)
	if err != nil || confirmed.BookingState != booking.StateConfirmed {
		t.Fatalf("signed payment did not confirm booking: hold=%#v err=%v", confirmed, err)
	}
	var canonicalState string
	if err := store.db.QueryRowContext(ctx,
		"SELECT state FROM bookings WHERE id=$1::uuid", hold.BookingID).Scan(&canonicalState); err != nil {
		t.Fatal(err)
	}
	if canonicalState != string(booking.StateConfirmed) {
		t.Fatalf("PostgreSQL booking state=%s, expected CONFIRMED", canonicalState)
	}
	// The conformance PSP can prove an end-to-end signed webhook in CI,
	// but it is NEVER a live source of entitlement for a real media room.
	// Only the specialist/live owner with an exact matching immutable
	// economic ledger capture may issue that privilege.
	var conformanceGrants int
	if err := store.db.QueryRowContext(ctx, `
		SELECT count(*) FROM booking_access_entitlement_versions
		WHERE booking_id=$1::uuid AND policy_version='signed-psp-capture-r3-v1'
	`, hold.BookingID).Scan(&conformanceGrants); err != nil {
		t.Fatal(err)
	}
	if conformanceGrants != 0 {
		t.Fatalf("conformance PSP minted %d production room entitlements", conformanceGrants)
	}
	var finishForeground func()
	if os.Getenv("APGIC_RUN_BOOKING_FOREGROUND_BROWSER") == "1" {
		foregroundAPI := httpapi.New(httpapi.Options{Demand: service, ConsultationProvider: store, ConsultationJourney: store, ClientPersonal: store, ClientSessionKey: sessionKey})
		finishForeground = startConfirmedBookingForegroundProbe(t, foregroundAPI, hold.BookingID, sessionCookie.Name+"="+sessionCookie.Value)
	}
	connectorID, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx,
		`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref)
          VALUES($1::uuid,'COMMUNICATION_PROVIDER','consultation-integration','ACTIVE',$2)`,
		connectorID, "secretref://consultation/"+connectorID); err != nil {
		t.Fatal(err)
	}
	public, private, err := ed25519.GenerateKey(nil)
	if err != nil {
		t.Fatal(err)
	}
	keys := connectorWebhookKeyMap{connectorID + "/test-key": public}
	providerAPI := httpapi.New(httpapi.Options{ConsultationProvider: store, ProviderWebhookKeys: keys, ClientSessionKey: sessionKey})
	postSigned := func(event connector.WebhookEnvelope) (int, connector.DeliveryDecision) {
		body, marshalErr := json.Marshal(event)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		response := httptest.NewRecorder()
		providerAPI.ServeHTTP(response, httptest.NewRequest(http.MethodPost, "/v1/consultation-provider-webhooks", strings.NewReader(string(body))))
		var parsed struct {
			DeliveryDecision string `json:"delivery_decision"`
		}
		if response.Code == http.StatusOK {
			if err := json.Unmarshal(response.Body.Bytes(), &parsed); err != nil {
				t.Fatal(err)
			}
		}
		return response.Code, connector.DeliveryDecision(parsed.DeliveryDecision)
	}
	now := time.Now().UTC().Truncate(time.Microsecond).Add(time.Minute)
	signed := func(seq uint64, factType, role string) connector.WebhookEnvelope {
		payload, e := json.Marshal(ConsultationProviderEvent{
			BookingID: hold.BookingID, FactType: factType, Role: role,
			EvidenceRef:       "provider-evidence/" + factType + "/" + role,
			ProviderReference: "provider-room/" + hold.BookingID,
		})
		if e != nil {
			t.Fatal(e)
		}
		raw := connectorWebhookSigningPayload{
			ConnectorInstanceID: connectorID,
			ExternalEventID:     "consultation-event-" + hold.BookingID + "-" + factType + "-" + role + "-" + strconv.FormatUint(seq, 10),
			StreamID:            "consultation/" + hold.BookingID,
			Sequence:            seq, KeyID: "test-key", OccurredAt: now.Add(time.Duration(seq) * time.Second), Payload: payload,
		}
		message, e := json.Marshal(raw)
		if e != nil {
			t.Fatal(e)
		}
		return connector.WebhookEnvelope{
			ConnectorInstanceID: raw.ConnectorInstanceID, ExternalEventID: raw.ExternalEventID,
			StreamID: raw.StreamID, Sequence: raw.Sequence, KeyID: raw.KeyID, OccurredAt: raw.OccurredAt,
			Payload: raw.Payload, Signature: base64.StdEncoding.EncodeToString(ed25519.Sign(private, message)),
		}
	}
	signAs := func(event connector.WebhookEnvelope, provider string, sequence uint64, key ed25519.PrivateKey) connector.WebhookEnvelope {
		event.ConnectorInstanceID = provider
		event.Sequence = sequence
		raw := connectorWebhookSigningPayload{
			ConnectorInstanceID: event.ConnectorInstanceID,
			ExternalEventID:     event.ExternalEventID,
			StreamID:            event.StreamID,
			Sequence:            event.Sequence,
			KeyID:               event.KeyID,
			OccurredAt:          event.OccurredAt,
			Payload:             event.Payload,
		}
		message, marshalErr := json.Marshal(raw)
		if marshalErr != nil {
			t.Fatal(marshalErr)
		}
		event.Signature = base64.StdEncoding.EncodeToString(ed25519.Sign(key, message))
		return event
	}

	// A privileged/stale booking flag cannot substitute for a signed PSP
	// capture. Prove this using a second PostgreSQL booking whose state was
	// set CONFIRMED without any captured payment ledger entry. The webhook
	// itself has a VALID provider signature; only economic authorization
	// should reject it and roll back the connector business effect.
	unpaidIntent, err := service.CreateIntent("бессонница")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.ConfirmIntent(unpaidIntent.ID, []string{"sleep"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	unpaidSlots, err := service.Slots("spec-lebedeva")
	if err != nil || len(unpaidSlots) < 1 {
		t.Fatalf("need second distinct slot to prove unpaid access: %d %v", len(unpaidSlots), err)
	}
	unpaidHold, err := service.AcquireHold(unpaidIntent.ID, unpaidSlots[0].ID, unpaidIntent.ClientIdentityID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := service.CreateCheckout(unpaidHold.ID, unpaidIntent.ClientIdentityID, "SBP"); err != nil {
		t.Fatal(err)
	}
	if _, err := store.db.ExecContext(ctx,
		`UPDATE bookings SET state='CONFIRMED', updated_at=now()
		  WHERE id=$1::uuid AND state='PENDING_PAYMENT'`, unpaidHold.BookingID); err != nil {
		t.Fatalf("forge booking without capture: %v", err)
	}
	forgedEntitlement := signed(1, "JOINED", "CLIENT")
	forgedPayload, err := json.Marshal(ConsultationProviderEvent{
		BookingID:         unpaidHold.BookingID,
		FactType:          "JOINED",
		Role:              "CLIENT",
		ProviderReference: "unpaid-attempt/" + unpaidHold.BookingID,
		EvidenceRef:       "signed-but-unpaid/" + unpaidHold.BookingID,
	})
	if err != nil {
		t.Fatal(err)
	}
	forgedEntitlement.Payload = forgedPayload
	forgedEntitlement.StreamID = "consultation/" + unpaidHold.BookingID
	forgedEntitlement.ExternalEventID = "unpaid-" + unpaidHold.BookingID
	forgedEntitlement = signAs(forgedEntitlement, connectorID, 1, private)
	if status, _ := postSigned(forgedEntitlement); status != http.StatusConflict {
		t.Fatalf("valid signed communication webhook opened UNPAID confirmed booking: HTTP %d", status)
	}
	// Replaying a refused event cannot claim success or mint a receipt.
	if status, _ := postSigned(forgedEntitlement); status != http.StatusConflict {
		t.Fatalf("replayed unpaid signed event was accepted: HTTP %d", status)
	}
	// Even a manually forged CONFIRMED booking plus correctly signed
	// communication event cannot mint payment-backed entitlement versions.
	var forgedMediaGrants int
	if err := store.db.QueryRowContext(ctx, `
		SELECT count(*) FROM booking_access_entitlement_versions
		WHERE booking_id=$1::uuid AND policy_version='signed-psp-capture-r3-v1'
	`, unpaidHold.BookingID).Scan(&forgedMediaGrants); err != nil {
		t.Fatal(err)
	}
	if forgedMediaGrants != 0 {
		t.Fatalf("unpaid forged booking minted %d provider-backed media entitlements", forgedMediaGrants)
	}
	unpaidOrder, err := service.ReadOrderForBooking(unpaidHold.BookingID, unpaidIntent.ClientIdentityID)
	if err != nil || unpaidOrder == nil || unpaidOrder.BookingState != booking.StateConfirmed ||
		unpaidOrder.PaymentState != "PENDING_PROVIDER" || unpaidOrder.RefundState != "" {
		t.Fatalf("unpaid CONFIRMED booking obscured missing external capture: %#v err=%v", unpaidOrder, err)
	}
	// A ledger-shaped row with the wrong routed account, amount, credit, or
	// unrelated provider evidence must never authorize the conformance path.
	// Each deliberate malformed row is confined to its own rolled-back
	// transaction. Real capture above and the unpaid order remain independent.
	var unpaidOrderID, providerKind, recipient, currency string
	var amount int64
	if err = store.db.QueryRowContext(ctx, `SELECT o.id::text,ci.provider_kind,o.payment_recipient_ref,o.amount_minor,o.currency
	  FROM orders o JOIN payment_attempts pa ON pa.order_id=o.id
	  JOIN payment_routing_decisions r ON r.id=pa.routing_decision_id JOIN payment_provider_config_versions cfg ON cfg.id=r.provider_config_id
	  JOIN connector_instances ci ON ci.id=cfg.provider_instance_id WHERE o.booking_id=$1`, unpaidHold.BookingID).Scan(&unpaidOrderID, &providerKind, &recipient, &amount, &currency); err != nil {
		t.Fatal(err)
	}
	for _, tc := range []struct {
		name, debit, credit, evidence string
		amount                        int64
	}{
		{"prefix-spoof", "external-provider/attacker/settlement", recipient, providerKind + "/forged", amount},
		{"wrong-amount", "external-provider/" + providerKind + "/settlement", recipient, providerKind + "/forged", amount + 1},
		{"wrong-recipient", "external-provider/" + providerKind + "/settlement", "identity/foreign", providerKind + "/forged", amount},
		{"wrong-evidence", "external-provider/" + providerKind + "/settlement", recipient, "foreign/forged", amount},
		{"raw-uncommitted-capture", "external-provider/" + providerKind + "/settlement", recipient, providerKind + "/bare-ledger", amount},
	} {
		tx, e := store.db.BeginTx(ctx, nil)
		if e != nil {
			t.Fatal(e)
		}
		_, e = tx.ExecContext(ctx, `INSERT INTO ledger_entries(id,debit_account_ref,credit_account_ref,amount_minor,currency,provider_evidence_ref,economic_event_ref,correlation_id) VALUES(gen_random_uuid(),$1,$2,$3,$4,$5,$6,'isolated-negative')`, tc.debit, tc.credit, tc.amount, currency, tc.evidence, unpaidOrderID)
		if e != nil {
			tx.Rollback()
			t.Fatalf("%s fixture %v", tc.name, e)
		}
		e = requireCapturedConsultationEntitlement(ctx, tx, unpaidHold.BookingID)
		tx.Rollback()
		if !errors.Is(e, ErrConsultationProviderPayload) {
			t.Fatalf("%s forged ledger admitted or unexpected error: %v", tc.name, e)
		}
	}
	var forgedSessions int
	if err := store.db.QueryRowContext(ctx,
		"SELECT count(*) FROM consultation_sessions WHERE booking_id=$1::uuid",
		unpaidHold.BookingID).Scan(&forgedSessions); err != nil {
		t.Fatal(err)
	}
	if forgedSessions != 0 {
		t.Fatalf("unpaid booking generated %d durable consultation sessions", forgedSessions)
	}
	if read, err := store.ReadConsultationResult(ctx, unpaidHold.BookingID, unpaidIntent.ClientIdentityID); err != nil || read != nil {
		t.Fatalf("unpaid booking yielded consultation result: %#v err=%v", read, err)
	}

	var fallbackID string
	var fallbackPrivate ed25519.PrivateKey
	for _, original := range []connector.WebhookEnvelope{
		signed(1, "JOINED", "CLIENT"), signed(2, "JOINED", "SPECIALIST"),
		signed(3, "STARTED", "SYSTEM"),
		signed(4, "JOINED", "CLIENT"), // delayed rejoin cannot rewind an active call
		signed(5, "LEFT", "CLIENT"),
		signed(6, "RECOVERY_STARTED", "SYSTEM"),
		signed(7, "RECOVERY_SUCCEEDED", "SYSTEM"),
		signed(8, "ENDED", "SYSTEM"),
	} {
		stage := original.Sequence
		event := original
		if stage >= 7 {
			// A distinct connector owns its own monotonically sequenced stream.
			if fallbackID == "" || len(fallbackPrivate) == 0 {
				t.Fatal("fallback provider was not authorized before its first event")
			}
			event = signAs(original, fallbackID, stage-6, fallbackPrivate)
		}
		if stage == 1 {
			forged := event
			forged.Signature = base64.StdEncoding.EncodeToString(make([]byte, ed25519.SignatureSize))
			if status, _ := postSigned(forged); status != http.StatusUnauthorized {
				t.Fatalf("forged provider signature accepted: HTTP %d", status)
			}
		}
		status, decision := postSigned(event)
		if status != http.StatusOK || decision != connector.DeliveryApply {
			t.Fatalf("event %d (provider=%s) HTTP=%d decision=%s", stage, event.ConnectorInstanceID, status, decision)
		}
		if stage == 4 || stage == 6 || stage == 7 {
			intermediate, readErr := store.ReadConsultationResult(ctx, hold.BookingID, intent.ClientIdentityID)
			want := "IN_PROGRESS"
			if stage == 6 {
				want = "RECOVERING"
			}
			if readErr != nil || intermediate == nil || intermediate.State != want {
				t.Fatalf("provider event %d: state=%#v err=%v (want %s)", stage, intermediate, readErr, want)
			}
		}
		if stage == 6 {
			// Reviewer's P1: a signed fallback event must fail before, and
			// succeed only after, an immutable canonical recovery decision.
			fallbackID, err = persistentid.New()
			if err != nil {
				t.Fatal(err)
			}
			fallbackPublic, privateKey, keyErr := ed25519.GenerateKey(nil)
			if keyErr != nil {
				t.Fatal(keyErr)
			}
			fallbackPrivate = privateKey
			keys[fallbackID+"/test-key"] = fallbackPublic
			if _, err := store.db.ExecContext(ctx,
				`INSERT INTO connector_instances(id,capability_class,provider_kind,status,config_ref)
				 VALUES($1::uuid,'COMMUNICATION_PROVIDER','consultation-fallback','ACTIVE',$2)`,
				fallbackID, "secretref://consultation/fallback/"+fallbackID); err != nil {
				t.Fatal(err)
			}
			notYetAuthorized := signAs(signed(7, "RECOVERY_SUCCEEDED", "SYSTEM"), fallbackID, 1, fallbackPrivate)
			if rejectedStatus, _ := postSigned(notYetAuthorized); rejectedStatus != http.StatusConflict {
				t.Fatalf("fallback without trusted recovery decision accepted: HTTP %d", rejectedStatus)
			}
			var sessionID, sourceFactID string
			if err := store.db.QueryRowContext(ctx,
				`SELECT session_id::text, id::text FROM consultation_lifecycle_facts
				 WHERE idempotency_key=$1`, event.ExternalEventID).Scan(&sessionID, &sourceFactID); err != nil {
				t.Fatal(err)
			}
			decisionID, idErr := persistentid.New()
			if idErr != nil {
				t.Fatal(idErr)
			}
			if _, err := store.db.ExecContext(ctx,
				`INSERT INTO consultation_recovery_decisions
				 (id,session_id,source_fact_id,policy_version,action,target_provider_instance_id,
				  followup_path_ref,reason_code,decided_at)
				 VALUES($1::uuid,$2::uuid,$3::uuid,'r3-signed-integration-v1','FALLBACK_PROVIDER',
				        $4::uuid,NULL,'COMM_RECOVERY_FALLBACK',$5)`,
				decisionID, sessionID, sourceFactID, fallbackID, event.OccurredAt.Add(time.Millisecond)); err != nil {
				t.Fatal(err)
			}
		}
		if stage == 8 {
			status, decision = postSigned(event)
			if status != http.StatusOK || decision != connector.DeliveryDuplicate {
				t.Fatalf("completion replay HTTP=%d decision=%s", status, decision)
			}
		}
	}
	// Terminal state must reject delayed signed facts from either provider.
	if status, _ := postSigned(signAs(signed(9, "JOINED", "CLIENT"), connectorID, 7, private)); status != http.StatusConflict {
		t.Fatalf("late rejoin resurrected completed consultation: HTTP %d", status)
	}
	if status, _ := postSigned(signAs(signed(9, "TECHNICAL_FAILURE", "SYSTEM"), fallbackID, 3, fallbackPrivate)); status != http.StatusConflict {
		t.Fatalf("late technical failure changed terminal consultation: HTTP %d", status)
	}
	if finishForeground != nil {
		finishForeground()
	}
	// The next Checker is a separate connection, equivalent to restarting API
	// without any in-process consultation sessions.
	restarted, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer restarted.Close()
	timeline, timelineErr := restarted.ReadConsultationTimeline(ctx, hold.BookingID, intent.ClientIdentityID)
	if timelineErr != nil || timeline == nil || timeline.BookingState != "COMPLETED" ||
		timeline.ConsultationState != "COMPLETED" || len(timeline.Facts) < 8 {
		t.Fatalf("restart lost immutable consultation history: timeline=%+v error=%v", timeline, timelineErr)
	}
	result, err := restarted.ReadConsultationResult(ctx, hold.BookingID, intent.ClientIdentityID)
	if err != nil || result == nil || result.State != "COMPLETED" || result.ProviderInstanceID != fallbackID || result.CompletionEvidenceRef != "provider-evidence/ENDED/SYSTEM" {
		t.Fatalf("restart result=%#v err=%v", result, err)
	}
	stranger, err := persistentid.New()
	if err != nil {
		t.Fatal(err)
	}
	unauthorized, err := restarted.ReadConsultationResult(ctx, hold.BookingID, stranger)
	if err != nil || unauthorized != nil {
		t.Fatalf("other client result=%#v err=%v", unauthorized, err)
	}
	var count int
	if err = restarted.db.QueryRowContext(ctx,
		"SELECT count(*) FROM consultation_lifecycle_facts f JOIN consultation_sessions s ON s.id=f.session_id WHERE s.booking_id=$1::uuid AND f.fact_type='ENDED'", hold.BookingID).Scan(&count); err != nil {
		t.Fatal(err)
	}
	if count != 1 {
		t.Fatalf("duplicated completion facts: %d", count)
	}

	// Reconstruct HTTP API against a separate PostgreSQL connection. Nothing
	// about the consultation outcome comes from the original API process memory.
	restartedDemand, err := demand.NewConformanceServiceWithStores(nil, restarted, restarted)
	if err != nil {
		t.Fatalf("reopened canonical journey after API restart: %v", err)
	}
	secondAPI := httpapi.New(httpapi.Options{Demand: restartedDemand, ConsultationProvider: restarted, ConsultationJourney: restarted, ClientPersonal: restarted, ClientSessionKey: sessionKey})
	// The authenticated owner must recover the exact captured financial truth
	// after creating a *new* API instance, rather than trusting a booking flag.
	persistedOrder, err := restartedDemand.ReadOrderForBooking(hold.BookingID, intent.ClientIdentityID)
	if err != nil || persistedOrder == nil || persistedOrder.BookingID != hold.BookingID ||
		persistedOrder.OrderID != checkout.OrderID || persistedOrder.PaymentState != "CAPTURED" ||
		persistedOrder.BookingState != booking.StateCompleted || persistedOrder.RefundState != "" {
		t.Fatalf("restarted signed provider ENDED must preserve CAPTURED payment with COMPLETED booking: %#v err=%v", persistedOrder, err)
	}
	if outsider, err := restartedDemand.ReadOrderForBooking(hold.BookingID, "foreign-client"); !errors.Is(err, demand.ErrOrderNotFound) || outsider != nil {
		t.Fatalf("foreign account recovered signed payment chain: %#v err=%v", outsider, err)
	}
	// Full paid user journey remains available by direct booking ID after
	// PostgreSQL connection/API restart; no browser sessionStorage token needed.
	bookingRead := httptest.NewRequest(http.MethodGet, "/v1/bookings/"+hold.BookingID, nil)
	bookingRead.AddCookie(sessionCookie)
	bookingResponse := httptest.NewRecorder()
	secondAPI.ServeHTTP(bookingResponse, bookingRead)
	if bookingResponse.Code != http.StatusOK || bookingResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("restarted API cannot read canonical booking: HTTP=%d body=%s", bookingResponse.Code, bookingResponse.Body.String())
	}
	var persistedBooking demand.BookingStatus
	if err := json.Unmarshal(bookingResponse.Body.Bytes(), &persistedBooking); err != nil {
		t.Fatal(err)
	}
	if persistedBooking.BookingID != hold.BookingID || persistedBooking.State != booking.StateCompleted ||
		persistedBooking.StartsAt == nil || persistedBooking.EndsAt == nil {
		t.Fatalf("restarted booking projection lost confirmed economic journey: %#v", persistedBooking)
	}
	foreignBooking := httptest.NewRecorder()
	secondAPI.ServeHTTP(foreignBooking, httptest.NewRequest(http.MethodGet, "/v1/bookings/"+hold.BookingID, nil))
	if foreignBooking.Code != http.StatusUnauthorized {
		t.Fatalf("anonymous restarted booking leaked: HTTP %d", foreignBooking.Code)
	}
	request := httptest.NewRequest(http.MethodGet, "/v1/consultations/"+hold.BookingID+"/result", nil)
	request.AddCookie(sessionCookie)
	readback := httptest.NewRecorder()
	secondAPI.ServeHTTP(readback, request)
	if readback.Code != http.StatusOK {
		t.Fatalf("new HTTP API cannot read persisted result: HTTP=%d body=%s", readback.Code, readback.Body.String())
	}
	var apiResult connector.ConsultationResult
	if err := json.Unmarshal(readback.Body.Bytes(), &apiResult); err != nil {
		t.Fatal(err)
	}
	// Full timeline is also available from an entirely new HTTP API process
	// with the same signed owner session after PostgreSQL reconnection.
	timelineRequest := httptest.NewRequest(http.MethodGet, "/v1/consultations/"+hold.BookingID+"/timeline", nil)
	timelineRequest.AddCookie(sessionCookie)
	timelineResponse := httptest.NewRecorder()
	secondAPI.ServeHTTP(timelineResponse, timelineRequest)
	if timelineResponse.Code != http.StatusOK || timelineResponse.Header().Get("Cache-Control") != "no-store" {
		t.Fatalf("post-restart owner consultation history unreadable: HTTP=%d %s", timelineResponse.Code, timelineResponse.Body.String())
	}
	var actualTimeline connector.ConsultationTimeline
	if err = json.Unmarshal(timelineResponse.Body.Bytes(), &actualTimeline); err != nil ||
		actualTimeline.BookingID != hold.BookingID || len(actualTimeline.Facts) < 8 ||
		len(actualTimeline.Recovery) != 1 || actualTimeline.Recovery[0].Action != "FALLBACK_PROVIDER" ||
		actualTimeline.RequiresFollowup {
		t.Fatalf("signed provider timeline projection mismatch: %+v %v", actualTimeline, err)
	}
	for _, expected := range []string{intent.ClientIdentityID, stranger} {
		r := httptest.NewRequest(http.MethodGet, "/v1/consultations/"+hold.BookingID+"/timeline", nil)
		r.AddCookie(sessionCookie)
		r.Header.Set("X-Consultation-Participant-Identity", expected)
		w := httptest.NewRecorder()
		secondAPI.ServeHTTP(w, r)
		if expected == intent.ClientIdentityID && w.Code != http.StatusOK ||
			expected == stranger && w.Code != http.StatusForbidden {
			t.Fatalf("client timeline expected participant: HTTP %d", w.Code)
		}
	}
	if os.Getenv("APGIC_RUN_CONSULTATION_TIMELINE_BROWSER") == "1" {
		other := httptest.NewRecorder()
		secondAPI.ServeHTTP(other, httptest.NewRequest(http.MethodPost, "/v1/help-intents", strings.NewReader(`{"free_text":"synthetic timeline foreign client"}`)))
		var foreignCookie *http.Cookie
		for _, cookie := range other.Result().Cookies() {
			if cookie.Name == "__Host-apgic_session" {
				foreignCookie = cookie
			}
		}
		if other.Code != http.StatusCreated || foreignCookie == nil {
			t.Fatalf("foreign fixture entry %d", other.Code)
		}
		server := httptest.NewServer(secondAPI)
		defer server.Close()
		fixture, _ := json.Marshal(map[string]string{"owner": intent.ClientIdentityID, "ownerCookie": sessionCookie.Name + "=" + sessionCookie.Value, "foreignCookie": foreignCookie.Name + "=" + foreignCookie.Value, "booking": hold.BookingID})
		harness, e := filepath.Abs("../../../apps/web/e2e/consultation-timeline-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		chain, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(chain, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_TIMELINE_ORIGIN="+server.URL, "APGIC_TIMELINE_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual timeline journey: %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	if os.Getenv("APGIC_RUN_CONSULTATION_RESULT_BROWSER") == "1" {
		var specialistID string
		if e := restarted.db.QueryRowContext(ctx, "SELECT bs.specialist_identity_id::text FROM bookings b JOIN booking_slots bs ON bs.id=b.slot_id WHERE b.id=$1::uuid", hold.BookingID).Scan(&specialistID); e != nil {
			t.Fatal(e)
		}
		nonce, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		// Sign only the isolated, existing conformance specialist fixture with the
		// test key already used by the local signed client API.
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(specialistID+"|"+nonce+"|"+strconv.FormatInt(time.Now().Add(time.Hour).Unix(), 10)))
		mac := hmac.New(sha256.New, sessionKey)
		mac.Write([]byte(payload))
		specialistCookie := "__Host-apgic_session=" + payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))
		server := httptest.NewServer(secondAPI)
		defer server.Close()
		fixture, _ := json.Marshal(map[string]string{"owner": intent.ClientIdentityID, "ownerCookie": sessionCookie.Name + "=" + sessionCookie.Value, "specialist": specialistID, "specialistCookie": specialistCookie, "booking": hold.BookingID})
		harness, e := filepath.Abs("../../../apps/web/e2e/consultation-result-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		chain, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(chain, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_RESULT_ORIGIN="+server.URL, "APGIC_RESULT_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual result continuation: %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	if os.Getenv("APGIC_RUN_CONSULTATION_OUTCOME_BROWSER") == "1" {
		server := httptest.NewServer(secondAPI)
		defer server.Close()
		fixture, _ := json.Marshal(map[string]string{"owner": intent.ClientIdentityID, "ownerCookie": sessionCookie.Name + "=" + sessionCookie.Value, "booking": hold.BookingID})
		harness, e := filepath.Abs("../../../apps/web/e2e/consultation-outcome-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		chain, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(chain, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_OUTCOME_ORIGIN="+server.URL, "APGIC_OUTCOME_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("actual outcome journey: %v %s", e, output)
		}
		t.Logf("%s", output)
		var count int
		if e := restarted.db.QueryRowContext(ctx, "SELECT count(*) FROM consultation_client_outcomes WHERE booking_id=$1::uuid", hold.BookingID).Scan(&count); e != nil || count != 3 {
			t.Fatalf("private outcome write count=%d %v", count, e)
		}
	}
	if apiResult.State != "COMPLETED" || apiResult.ProviderInstanceID != fallbackID || apiResult.CompletionEvidenceRef != "provider-evidence/ENDED/SYSTEM" {
		t.Fatalf("wrong HTTP restart result: %#v", apiResult)
	}
	// A genuine provider-completed consultation permits one immutable owner
	// self-report. Lost responses are recoverable from exact GET, even after
	// another API instance, without another consultation/payment transition.
	checkinPath := "/v1/client/personal/check-ins/confirmed-owner"
	readPath := "/v1/client/personal/check-ins/" + hold.BookingID + "/confirmed-owner"
	checkinBody := `{"booking_id":"` + hold.BookingID + `","progress_code":"UNSURE","match_satisfaction":4}`
	report := func(method, path, payload, expected string) *httptest.ResponseRecorder {
		r := httptest.NewRequest(method, path, strings.NewReader(payload))
		r.AddCookie(sessionCookie)
		if expected != "" {
			r.Header.Set("X-Client-Personal-Identity", expected)
		}
		w := httptest.NewRecorder()
		secondAPI.ServeHTTP(w, r)
		return w
	}
	if w := report("POST", checkinPath, checkinBody, stranger); w.Code != 403 {
		t.Fatalf("foreign expected check-in %d", w.Code)
	}
	firstCheckInStatus := http.StatusCreated
	if os.Getenv("APGIC_RUN_PERSONAL_CONFIRMATION_BROWSER") == "1" {
		// Exercise actual signed pagination with the completed appointment off-page.
		// These fixtures are canonical, unfunded reservations and cancellations.
		var specialistID string
		var originalStart time.Time
		if e := restarted.db.QueryRowContext(ctx, "SELECT bs.specialist_identity_id::text,b.starts_at FROM bookings b JOIN booking_slots bs ON bs.id=b.slot_id WHERE b.id=$1::uuid", hold.BookingID).Scan(&specialistID, &originalStart); e != nil {
			t.Fatal(e)
		}
		id := func() string {
			v, e := persistentid.New()
			if e != nil {
				t.Fatal(e)
			}
			return v
		}
		now := time.Now().UTC()
		if originalStart.Before(now) {
			originalStart = now
		}
		for i := 0; i < 22; i++ {
			slot, reservation, historical := id(), id(), id()
			at := originalStart.Add(24*time.Hour + time.Duration(i)*time.Hour)
			if _, e := restarted.db.ExecContext(ctx, "INSERT INTO booking_slots(id,specialist_identity_id,tenant_scope,starts_at,ends_at,exclusive) VALUES($1,$2,'tenant/ci-personal-history',$3,$4,true)", slot, specialistID, at, at.Add(30*time.Minute)); e != nil {
				t.Fatal(e)
			}
			var ok bool
			var reason string
			if e := restarted.db.QueryRowContext(ctx, "SELECT acquired,reason_code FROM apgic_acquire_slot_hold($1::uuid,$2::uuid,$3::uuid,$4,$5)", reservation, slot, intent.ClientIdentityID, now.Add(10*time.Minute), now).Scan(&ok, &reason); e != nil || !ok {
				t.Fatalf("history hold %v %s", e, reason)
			}
			if e := restarted.db.QueryRowContext(ctx, "SELECT created,reason_code FROM apgic_create_booking_from_hold($1::uuid,$2::uuid,$3)", historical, reservation, now).Scan(&ok, &reason); e != nil || !ok {
				t.Fatalf("history booking %v %s", e, reason)
			}
			tx, e := restarted.db.BeginTx(ctx, nil)
			if e != nil {
				t.Fatal(e)
			}
			if _, e = tx.ExecContext(ctx, "SELECT id FROM bookings WHERE id=$1::uuid FOR UPDATE", historical); e != nil {
				tx.Rollback()
				t.Fatal(e)
			}
			if _, e = cancelUnfundedBookingTx(ctx, tx, historical); e != nil {
				tx.Rollback()
				t.Fatal(e)
			}
			if e = tx.Commit(); e != nil {
				t.Fatal(e)
			}
		}
		foreignEntry := httptest.NewRecorder()
		secondAPI.ServeHTTP(foreignEntry, httptest.NewRequest(http.MethodPost, "/v1/help-intents", strings.NewReader(`{"free_text":"synthetic separate owner"}`)))
		if foreignEntry.Code != http.StatusCreated {
			t.Fatalf("foreign fixture entry %d", foreignEntry.Code)
		}
		var foreignCookie *http.Cookie
		for _, cookie := range foreignEntry.Result().Cookies() {
			if cookie.Name == "__Host-apgic_session" {
				foreignCookie = cookie
			}
		}
		if foreignCookie == nil {
			t.Fatal("foreign signed cookie missing")
		}
		server := httptest.NewServer(secondAPI)
		defer server.Close()
		fixture, _ := json.Marshal(map[string]string{"owner": intent.ClientIdentityID, "ownerCookie": sessionCookie.Name + "=" + sessionCookie.Value, "foreignCookie": foreignCookie.Name + "=" + foreignCookie.Value, "booking": hold.BookingID})
		harness, e := filepath.Abs("../../../apps/web/e2e/client-personal-confirmation-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		browserCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(browserCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_PERSONAL_CONFIRMATION_ORIGIN="+server.URL, "APGIC_PERSONAL_CONFIRMATION_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real personal confirmation %v %s", e, output)
		}
		t.Logf("%s", output)
		firstCheckInStatus = http.StatusOK // the browser already committed one signed report; this is its idempotent replay
	}
	if w := report("POST", checkinPath, checkinBody, intent.ClientIdentityID); w.Code != firstCheckInStatus {
		t.Fatalf("signed provider-completed check-in %d %s", w.Code, w.Body.String())
	}
	if w := report("GET", readPath, "", intent.ClientIdentityID); w.Code != 200 || !strings.Contains(w.Body.String(), `"match_satisfaction":4`) {
		t.Fatalf("exact check-in readback %d %s", w.Code, w.Body.String())
	}
	if w := report("POST", checkinPath, checkinBody, intent.ClientIdentityID); w.Code != 200 {
		t.Fatalf("identical check-in replay %d", w.Code)
	}
	if w := report("POST", checkinPath, strings.Replace(checkinBody, `"match_satisfaction":4`, `"match_satisfaction":5`, 1), intent.ClientIdentityID); w.Code != 409 {
		t.Fatalf("conflicting check-in %d", w.Code)
	}
	var reports int
	if err = restarted.db.QueryRowContext(ctx, "SELECT count(*) FROM client_personal_check_ins WHERE booking_id=$1::uuid", hold.BookingID).Scan(&reports); err != nil || reports != 1 {
		t.Fatalf("immutable check-in count %d %v", reports, err)
	}
	outsiderRead := httptest.NewRecorder()
	secondAPI.ServeHTTP(outsiderRead, httptest.NewRequest(http.MethodGet, "/v1/consultations/"+hold.BookingID+"/result", nil))
	if outsiderRead.Code != http.StatusUnauthorized {
		t.Fatalf("unauthenticated read HTTP=%d body=%s", outsiderRead.Code, outsiderRead.Body.String())
	}
}
