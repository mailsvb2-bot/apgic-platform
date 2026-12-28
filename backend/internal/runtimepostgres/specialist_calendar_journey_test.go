package runtimepostgres

import (
	"context"
	"crypto/hmac"
	"crypto/sha256"
	"encoding/base64"
	"encoding/json"
	"errors"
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
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/demand"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/httpapi"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Existing live specialist owners and real signed API, never payment/provider.
func TestSpecialistCalendarOwnerZoneJourneyPostgres(t *testing.T) {
	if os.Getenv("APGIC_RUN_SPECIALIST_CALENDAR") != "1" {
		t.Skip("explicit isolated specialist calendar fixture required")
	}
	databaseURL := os.Getenv("APGIC_SPECIALIST_TEST_DATABASE_URL")
	dsn, err := url.Parse(databaseURL)
	if err != nil || dsn.Hostname() != "127.0.0.1" || !(strings.Contains(dsn.Path, "test") || strings.Contains(dsn.Path, "proof")) {
		t.Fatal("only isolated loopback test/proof PostgreSQL is permitted")
	}
	ctx := context.Background()
	store, err := Open(ctx, databaseURL)
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	newID := func() string {
		id, e := persistentid.New()
		if e != nil {
			t.Fatal(e)
		}
		return id
	}
	owner, client := newID(), newID()
	created, err := store.UpsertProfile(owner, "Календарь проверенного специалиста", "PSYCHOLOGIST")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.DeclareCapability(owner, "anxiety"); err != nil {
		t.Fatal(err)
	}
	profile, err := store.SubmitEvidence(owner, "anxiety", "DIPLOMA", "synthetic-calendar-proof")
	if err != nil || len(profile.Evidence) == 0 {
		t.Fatalf("evidence: %v", err)
	}
	if err = store.ReviewEvidence(profile.Evidence[0].ID, true, "reviewer:calendar-proof"); err != nil {
		t.Fatal(err)
	}
	if err = store.ReviewProfile(owner, true, "reviewer:calendar-proof"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.SavePublicDetails(ctx, owner, specialist.PublicDetails{Languages: []string{"ru"}}); err != nil {
		t.Fatal(err)
	}
	if err = store.ReviewProfile(owner, true, "reviewer:calendar-proof"); err != nil {
		t.Fatal(err)
	}
	if result, e := store.Publish(owner, "anxiety"); e != nil || !result.Allowed {
		t.Fatalf("publication: %v", e)
	}
	org, err := store.CreateOrganization(owner, "Synthetic calendar organization")
	if err != nil {
		t.Fatal(err)
	}
	org, err = store.CreateOrganizationDirection(owner, org.ID, "Consultations", "CONSULTATION")
	if err != nil || len(org.Directions) == 0 {
		t.Fatalf("direction: %v", err)
	}
	product, err := store.CreateOrganizationProduct(owner, org.ID, commerce.OrganizationProductDraft{
		Name: "Calendar consultation", DirectionID: org.Directions[0].ID, CommercialOwnerRef: "organization/" + org.ID,
		AuthorRefs: []string{"identity/" + owner}, RevenueBeneficiaryRef: "identity/" + owner,
	})
	if err != nil {
		t.Fatal(err)
	}
	if _, err = store.PublishOrganizationProduct(owner, org.ID, product.ID, time.Now().UTC()); err != nil {
		t.Fatal(err)
	}
	offer, err := store.CreateBookableOffer(owner, product.ID, "anxiety", 190000)
	if err != nil {
		t.Fatal(err)
	}
	service, err := demand.NewLiveServiceWithStoresAndSpecialists(nil, store, store, store)
	if err != nil {
		t.Fatal(err)
	}
	key := []byte("isolated-specialist-calendar-journey-session-key-0001")
	sign := func(actor string) *http.Cookie {
		payload := "v2." + base64.RawURLEncoding.EncodeToString([]byte(fmt.Sprintf("%s|%s|%d", actor, newID(), time.Now().Add(time.Hour).Unix())))
		mac := hmac.New(sha256.New, key)
		mac.Write([]byte(payload))
		return &http.Cookie{Name: "__Host-apgic_session", Value: payload + "." + base64.RawURLEncoding.EncodeToString(mac.Sum(nil))}
	}
	ownerCookie, foreignCookie := sign(owner), sign(client)
	api := httpapi.New(httpapi.Options{Demand: service, Specialists: store, ClientPersonal: store, MobileWorkspaces: store, AccountDeletionIntake: store, ClientSessionKey: key})
	call := func(method, path string, body any, cookie *http.Cookie, expected string) *httptest.ResponseRecorder {
		t.Helper()
		var encoded []byte
		if body != nil {
			encoded, err = json.Marshal(body)
			if err != nil {
				t.Fatal(err)
			}
		}
		r := httptest.NewRequest(method, path, strings.NewReader(string(encoded)))
		if cookie != nil {
			r.AddCookie(cookie)
		}
		r.Header.Set("Content-Type", "application/json")
		if expected != "" {
			if strings.HasPrefix(path, "/v1/specialist/workspace?") {
				r.Header.Set("X-Specialist-Workspace-Identity", expected)
			} else {
				r.Header.Set("X-Specialist-Schedule-Identity", expected)
			}
		}
		w := httptest.NewRecorder()
		api.ServeHTTP(w, r)
		return w
	}
	moscow, err := time.LoadLocation("Europe/Moscow")
	if err != nil {
		t.Fatal(err)
	}
	base := time.Now().In(moscow).AddDate(0, 0, 2)
	local := func(days, hour, minute int) time.Time {
		d := base.AddDate(0, 0, days)
		return time.Date(d.Year(), d.Month(), d.Day(), hour, minute, 0, 0, moscow).UTC()
	}
	policy := specialist.SchedulePolicy{Timezone: "Europe/Moscow", WorkingDays: 127, StartMinute: 540, EndMinute: 1080, MaxMeetings: 6}
	if w := call("PUT", "/v1/specialist/schedule-policy", policy, ownerCookie, owner); w.Code != 204 {
		t.Fatalf("save policy: %d %s", w.Code, w.Body.String())
	}
	if w := call("PUT", "/v1/specialist/schedule-policy", policy, foreignCookie, owner); w.Code != 403 {
		t.Fatalf("cross-session policy accepted: %d", w.Code)
	}
	readPolicy := call("GET", "/v1/specialist/schedule-policy", nil, ownerCookie, owner)
	var p struct {
		IdentityID string                     `json:"identity_id"`
		Policy     *specialist.SchedulePolicy `json:"policy"`
	}
	if readPolicy.Code != 200 || json.Unmarshal(readPolicy.Body.Bytes(), &p) != nil || p.IdentityID != owner || p.Policy == nil || *p.Policy != policy {
		t.Fatalf("owner policy readback: %d %s", readPolicy.Code, readPolicy.Body.String())
	}
	workspace := func(at time.Time) []specialist.WorkspaceEntry {
		t.Helper()
		query := url.Values{"from": {at.Add(-time.Second).Format(time.RFC3339)}, "until": {at.Add(time.Second).Format(time.RFC3339)}}.Encode()
		w := call("GET", "/v1/specialist/workspace?"+query, nil, ownerCookie, owner)
		var out struct {
			IdentityID string                      `json:"identity_id"`
			From       time.Time                   `json:"from"`
			Until      time.Time                   `json:"until"`
			Entries    []specialist.WorkspaceEntry `json:"entries"`
		}
		if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &out) != nil || out.IdentityID != owner || !out.From.Equal(at.Add(-time.Second)) || !out.Until.Equal(at.Add(time.Second)) {
			t.Fatalf("workspace owner: %d %s", w.Code, w.Body.String())
		}
		return out.Entries
	}
	bounds := func(at time.Time) map[string]string {
		return map[string]string{"starts_at": at.Format(time.RFC3339), "ends_at": at.Add(40 * time.Minute).Format(time.RFC3339)}
	}
	createPath := "/v1/specialist/offers/" + offer.ID + "/slots"
	at := local(0, 10, 42)
	if w := call("POST", createPath, bounds(at), ownerCookie, owner); w.Code != 201 {
		t.Fatalf("create: %d %s", w.Code, w.Body.String())
	}
	rows := workspace(at)
	if len(rows) != 1 || rows[0].OfferID != offer.ID || !rows[0].StartsAt.Equal(at) || !rows[0].Editable || !rows[0].Bookable {
		t.Fatalf("canonical zoned slot %#v", rows)
	}
	old := rows[0].SlotID
	wrongRange := url.Values{"from": {at.Add(-time.Second).Format(time.RFC3339)}, "until": {at.Add(time.Second).Format(time.RFC3339)}}.Encode()
	if w := call("GET", "/v1/specialist/workspace?"+wrongRange, nil, foreignCookie, owner); w.Code != 403 {
		t.Fatalf("foreign expected workspace %d", w.Code)
	}
	// A repeated exact create cannot create duplicate availability; exact
	// owner-scoped readback recovers the existing slot without inventing ACK.
	if w := call("POST", createPath, bounds(at), ownerCookie, owner); w.Code != 409 {
		t.Fatalf("duplicate unexpectedly accepted %d", w.Code)
	}
	if same := workspace(at); len(same) != 1 || same[0].SlotID != old {
		t.Fatalf("duplicate slot %#v", same)
	}
	if public, e := store.PublicOffers(ctx, created.ID); e != nil || len(public) != 1 || len(public[0].Slots) != 1 || !public[0].Slots[0].StartsAt.Equal(at) {
		t.Fatalf("public supply mismatch %#v %v", public, e)
	}
	if w := call("PATCH", "/v1/specialist/slots/"+old, bounds(local(0, 11, 12)), foreignCookie, owner); w.Code != 403 {
		t.Fatalf("foreign view mutation %d", w.Code)
	}
	moved := local(0, 11, 12)
	if w := call("PATCH", "/v1/specialist/slots/"+old, bounds(moved), ownerCookie, owner); w.Code != 204 {
		t.Fatalf("move %d %s", w.Code, w.Body.String())
	}
	rows = workspace(moved)
	if len(workspace(at)) != 0 || len(rows) != 1 || rows[0].SlotID == old || rows[0].OfferID != offer.ID {
		t.Fatalf("move readback %#v", rows)
	}
	if public, e := store.PublicOffers(ctx, created.ID); e != nil || len(public) != 1 || len(public[0].Slots) != 1 || !public[0].Slots[0].StartsAt.Equal(moved) {
		t.Fatalf("public moved slot %#v %v", public, e)
	}
	if w := call("DELETE", "/v1/specialist/slots/"+rows[0].SlotID, nil, ownerCookie, owner); w.Code != 204 || len(workspace(moved)) != 0 {
		t.Fatalf("remove %d", w.Code)
	}
	if public, e := store.PublicOffers(ctx, created.ID); e != nil || len(public) != 0 {
		t.Fatalf("removed slot public %#v %v", public, e)
	}
	// Two devices with the same full policy expectation cannot overwrite
	// each other. Restore the original policy for the independent hold proof.
	policyA, policyB := policy, policy
	policyA.MaxMeetings, policyB.MaxMeetings = 8, 9
	policyResults := make(chan error, 2)
	go func() { policyResults <- store.SaveSchedulePolicyExpected(ctx, owner, &policy, policyA) }()
	go func() { policyResults <- store.SaveSchedulePolicyExpected(ctx, owner, &policy, policyB) }()
	first, second := <-policyResults, <-policyResults
	if !((first == nil && errors.Is(second, specialist.ErrScheduleChanged)) || (second == nil && errors.Is(first, specialist.ErrScheduleChanged))) {
		t.Fatalf("concurrent policy expectations: %v / %v", first, second)
	}
	actualPolicy, err := store.ReadSchedulePolicy(ctx, owner)
	if err != nil || actualPolicy == nil || (*actualPolicy != policyA && *actualPolicy != policyB) {
		t.Fatalf("current policy: %#v %v", actualPolicy, err)
	}
	strictPolicy := "/v1/specialist/schedule-policy/confirmed-owner"
	if w := call("PUT", strictPolicy, map[string]any{"expected_policy": policy, "policy": policy}, ownerCookie, owner); w.Code != 409 {
		t.Fatalf("stale policy status %d %s", w.Code, w.Body.String())
	}
	if w := call("PUT", strictPolicy, map[string]any{"policy": policy}, ownerCookie, owner); w.Code != 400 {
		t.Fatalf("omitted expectation %d", w.Code)
	}
	if w := call("PUT", strictPolicy, map[string]any{"expected_policy": actualPolicy, "policy": policy}, ownerCookie, ""); w.Code != 403 {
		t.Fatalf("absent expected owner %d", w.Code)
	}
	if w := call("PUT", strictPolicy, map[string]any{"expected_policy": actualPolicy, "policy": policy}, ownerCookie, owner); w.Code != 204 {
		t.Fatalf("restore policy %d %s", w.Code, w.Body.String())
	}
	// Exact same-start replacement reuses the slot UUID but not the old
	// creation timestamp. Even an ABA with equal bounds must not admit stale UI.
	strictCreate := createPath + "/confirmed-owner"
	casAt := local(0, 12, 0)
	createBody := map[string]any{"expected_policy": policy, "starts_at": casAt, "ends_at": casAt.Add(40 * time.Minute)}
	if w := call("POST", strictCreate, createBody, ownerCookie, ""); w.Code != 403 {
		t.Fatalf("unsigned expected context %d", w.Code)
	}
	if w := call("POST", strictCreate, map[string]any{"expected_policy": policyA, "starts_at": casAt, "ends_at": casAt.Add(40 * time.Minute)}, ownerCookie, owner); w.Code != 409 {
		t.Fatalf("stale create policy %d", w.Code)
	}
	if w := call("POST", strictCreate, createBody, ownerCookie, owner); w.Code != 201 {
		t.Fatalf("strict create %d %s", w.Code, w.Body.String())
	}
	incarnation := func(entry specialist.WorkspaceEntry) specialist.ScheduleSlotIncarnation {
		t.Helper()
		if entry.SlotCreatedAt == nil {
			t.Fatal("missing canonical slot incarnation")
		}
		return specialist.ScheduleSlotIncarnation{OfferID: entry.OfferID, StartsAt: entry.StartsAt, EndsAt: entry.EndsAt, CreatedAt: *entry.SlotCreatedAt}
	}
	createdSlot := workspace(casAt)
	if len(createdSlot) != 1 {
		t.Fatalf("strict created count %d", len(createdSlot))
	}
	orig := incarnation(createdSlot[0])
	changePath := "/v1/specialist/slots/" + createdSlot[0].SlotID + "/change-unused"
	replace := func(observed specialist.ScheduleSlotIncarnation, end time.Time) map[string]any {
		return map[string]any{"action": "REPLACE", "expected_slot": observed, "expected_policy": policy, "starts_at": casAt, "ends_at": end}
	}
	remove := func(observed specialist.ScheduleSlotIncarnation) map[string]any {
		return map[string]any{"action": "REMOVE", "expected_slot": observed, "expected_policy": policy}
	}
	if w := call("POST", changePath, replace(orig, casAt.Add(50*time.Minute)), ownerCookie, owner); w.Code != 204 {
		t.Fatalf("replace same id %d %s", w.Code, w.Body.String())
	}
	changed := workspace(casAt)
	if len(changed) != 1 || changed[0].SlotID != createdSlot[0].SlotID || incarnation(changed[0]).CreatedAt.Equal(orig.CreatedAt) {
		t.Fatalf("slot incarnation not changed %#v", changed)
	}
	if w := call("POST", changePath, remove(orig), ownerCookie, owner); w.Code != 409 {
		t.Fatalf("stale remove %d", w.Code)
	}
	if w := call("POST", changePath, replace(incarnation(changed[0]), orig.EndsAt), ownerCookie, owner); w.Code != 204 {
		t.Fatalf("ABA restore bounds %d %s", w.Code, w.Body.String())
	}
	restored := workspace(casAt)
	if len(restored) != 1 || !restored[0].EndsAt.Equal(orig.EndsAt) || incarnation(restored[0]).CreatedAt.Equal(orig.CreatedAt) {
		t.Fatal("ABA identity not distinguished")
	}
	if w := call("POST", changePath, remove(orig), ownerCookie, owner); w.Code != 409 {
		t.Fatalf("ABA stale remove %d", w.Code)
	}
	if w := call("POST", changePath, remove(incarnation(restored[0])), foreignCookie, owner); w.Code != 403 {
		t.Fatalf("foreign strict remove %d", w.Code)
	}
	if w := call("POST", changePath, remove(incarnation(restored[0])), ownerCookie, owner); w.Code != 204 || len(workspace(casAt)) != 0 {
		t.Fatalf("current remove %d %s", w.Code, w.Body.String())
	}
	// Deterministically model Hold's initial slot lock. A concurrent change
	// must be blocked there without already owning the offer; otherwise the
	// same live Hold cannot take its canonical shared offer lock.
	lockAt := local(0, 12, 0)
	if _, err = store.AddBookableSlotExpected(owner, offer.ID, &policy, lockAt, lockAt.Add(40*time.Minute)); err != nil {
		t.Fatal(err)
	}
	lockRows := workspace(lockAt)
	if len(lockRows) != 1 {
		t.Fatal("missing lock-order fixture")
	}
	lockSlot := lockRows[0].SlotID
	lockExpected := incarnation(lockRows[0])
	func() {
		lockCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
		defer cancel()
		holdTx, e := store.db.BeginTx(lockCtx, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer holdTx.Rollback()
		if _, e = holdTx.ExecContext(lockCtx, "SELECT id FROM booking_slots WHERE id=$1::uuid FOR UPDATE", lockSlot); e != nil {
			t.Fatal(e)
		}
		changeTx, e := store.db.BeginTx(lockCtx, nil)
		if e != nil {
			t.Fatal(e)
		}
		defer changeTx.Rollback()
		var pid int
		if e = changeTx.QueryRowContext(lockCtx, "SELECT pg_backend_pid()").Scan(&pid); e != nil {
			t.Fatal(e)
		}
		changedResult := make(chan error, 1)
		newEnd := lockAt.Add(45 * time.Minute)
		go func() {
			e := changeUnusedSlotCheckedTx(lockCtx, changeTx, owner, lockSlot, &lockExpected, &policy, &lockAt, &newEnd)
			if e == nil {
				e = changeTx.Commit()
			}
			changedResult <- e
		}()
		wait := time.NewTicker(10 * time.Millisecond)
		defer wait.Stop()
		for {
			var blocked bool
			if e = store.db.QueryRowContext(lockCtx, "SELECT cardinality(pg_blocking_pids($1)) > 0", pid).Scan(&blocked); e != nil {
				t.Fatal(e)
			}
			if blocked {
				break
			}
			select {
			case premature := <-changedResult:
				t.Fatalf("change did not wait for locked slot: %v", premature)
			case <-lockCtx.Done():
				t.Fatal(lockCtx.Err())
			case <-wait.C:
			}
		}
		// The pre-existing Hold guard uses this offer row lock after the
		// slot. NOWAIT makes the old inversion fail immediately, not flakily
		// depend on the PostgreSQL deadlock detector or a shorter timeout.
		if _, e = holdTx.ExecContext(lockCtx, "SELECT id FROM specialist_bookable_offers WHERE id=$1::uuid FOR SHARE NOWAIT", offer.ID); e != nil {
			t.Fatalf("slot-first hold cannot take offer lock: %v", e)
		}
		if e = holdTx.Rollback(); e != nil {
			t.Fatal(e)
		}
		select {
		case e = <-changedResult:
			if e != nil {
				t.Fatalf("unblocked change: %v", e)
			}
		case <-lockCtx.Done():
			t.Fatal(lockCtx.Err())
		}
	}()
	lockRows = workspace(lockAt)
	if len(lockRows) != 1 || !lockRows[0].EndsAt.Equal(lockAt.Add(45*time.Minute)) || incarnation(lockRows[0]).CreatedAt.Equal(lockExpected.CreatedAt) {
		t.Fatalf("lock-order replacement not committed: %#v", lockRows)
	}
	if err = store.ChangeUnusedSlotExpected(ctx, owner, lockSlot, incarnation(lockRows[0]), &policy, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Hold only, no payment. Its immutable history must never be movable/deleted.
	heldAt := local(0, 14, 0)
	held, err := store.AddBookableSlot(owner, offer.ID, heldAt, heldAt.Add(40*time.Minute))
	if err != nil {
		t.Fatal(err)
	}
	intent, err := service.CreateIntentForIdentity(client, "мне тревожно")
	if err != nil {
		t.Fatal(err)
	}
	if _, err = service.ConfirmIntent(intent.ID, []string{"anxiety"}, nil, nil); err != nil {
		t.Fatal(err)
	}
	// Real canonical owners run independently: Hold, strict create, strict
	// change and policy save compete in the same specialist schedule.
	raceAt, newAt := local(0, 13, 0), local(0, 16, 0)
	if _, err = store.AddBookableSlotExpected(owner, offer.ID, &policy, raceAt, raceAt.Add(30*time.Minute)); err != nil {
		t.Fatal(err)
	}
	raceRows := workspace(raceAt)
	if len(raceRows) != 1 {
		t.Fatal("missing concurrent change fixture")
	}
	raceSlot, raceExpected := raceRows[0].SlotID, incarnation(raceRows[0])
	raceEnd := raceAt.Add(35 * time.Minute)
	raceCtx, raceCancel := context.WithTimeout(ctx, 10*time.Second)
	defer raceCancel()
	type raceResult struct {
		name string
		err  error
	}
	startRace := make(chan struct{})
	raceResults := make(chan raceResult, 4)
	go func() {
		<-startRace
		_, e := service.AcquireHold(intent.ID, held.ID, client)
		raceResults <- raceResult{"hold", e}
	}()
	go func() {
		<-startRace
		_, e := store.AddBookableSlotExpected(owner, offer.ID, &policy, newAt, newAt.Add(40*time.Minute))
		raceResults <- raceResult{"create", e}
	}()
	go func() {
		<-startRace
		raceResults <- raceResult{"change", store.ChangeUnusedSlotExpected(raceCtx, owner, raceSlot, raceExpected, &policy, &raceAt, &raceEnd)}
	}()
	go func() {
		<-startRace
		raceResults <- raceResult{"policy", store.SaveSchedulePolicyExpected(raceCtx, owner, &policy, policyA)}
	}()
	close(startRace)
	outcomes := map[string]error{}
	for i := 0; i < 4; i++ {
		select {
		case result := <-raceResults:
			outcomes[result.name] = result.err
		case <-raceCtx.Done():
			t.Fatal("canonical schedule owners did not complete:", raceCtx.Err())
		}
	}
	if outcomes["hold"] != nil || outcomes["policy"] != nil {
		t.Fatalf("concurrent hold or policy failed: %#v", outcomes)
	}
	for _, name := range []string{"create", "change"} {
		if e := outcomes[name]; e != nil && !errors.Is(e, specialist.ErrScheduleChanged) {
			t.Fatalf("concurrent %s unexpected failure: %v", name, e)
		}
	}
	if saved, e := store.ReadSchedulePolicy(ctx, owner); e != nil || saved == nil || *saved != policyA {
		t.Fatalf("concurrent saved policy %#v %v", saved, e)
	}
	raceRows = workspace(raceAt)
	if len(raceRows) != 1 {
		t.Fatal("concurrent change lost original slot")
	}
	if outcomes["change"] == nil {
		if !raceRows[0].EndsAt.Equal(raceEnd) || incarnation(raceRows[0]).CreatedAt.Equal(raceExpected.CreatedAt) {
			t.Fatal("successful change has wrong incarnation")
		}
	} else if incarnation(raceRows[0]) != raceExpected {
		t.Fatal("rejected change modified original incarnation")
	}
	if err = store.ChangeUnusedSlotExpected(ctx, owner, raceSlot, incarnation(raceRows[0]), &policyA, nil, nil); err != nil {
		t.Fatal(err)
	}
	newRows := workspace(newAt)
	if outcomes["create"] == nil {
		if len(newRows) != 1 || !newRows[0].StartsAt.Equal(newAt) {
			t.Fatalf("successful create absent: %#v", newRows)
		}
		if err = store.ChangeUnusedSlotExpected(ctx, owner, newRows[0].SlotID, incarnation(newRows[0]), &policyA, nil, nil); err != nil {
			t.Fatal(err)
		}
	} else if len(newRows) != 0 {
		t.Fatal("rejected create inserted a slot")
	}
	if err = store.SaveSchedulePolicyExpected(ctx, owner, &policyA, policy); err != nil {
		t.Fatal(err)
	}
	heldRows := workspace(heldAt)
	if len(heldRows) != 1 || heldRows[0].Editable || heldRows[0].Bookable {
		t.Fatalf("held workspace %#v", heldRows)
	}
	for _, method := range []string{"PATCH", "DELETE"} {
		var body any
		if method == "PATCH" {
			body = bounds(local(0, 15, 0))
		}
		if w := call(method, "/v1/specialist/slots/"+heldRows[0].SlotID, body, ownerCookie, owner); w.Code != 409 {
			t.Fatalf("held %s %d", method, w.Code)
		}
	}
	if w := call("POST", "/v1/specialist/slots/"+heldRows[0].SlotID+"/change-unused",
		map[string]any{"action": "REMOVE", "expected_policy": policy, "expected_slot": incarnation(heldRows[0])}, ownerCookie, owner); w.Code != 409 {
		t.Fatalf("strict held slot removed: %d %s", w.Code, w.Body.String())
	}
	if len(workspace(heldAt)) != 1 {
		t.Fatal("held history removed")
	}
	if os.Getenv("APGIC_RUN_SPECIALIST_CALENDAR_BROWSER") == "1" {
		server := httptest.NewServer(api)
		defer server.Close()
		cookieText := func(c *http.Cookie) string { return c.Name + "=" + c.Value }
		fixture, _ := json.Marshal(map[string]string{"owner": cookieText(ownerCookie), "foreign": cookieText(foreignCookie), "ownerID": owner, "foreignID": client, "offer": offer.ID, "profile": created.ID,
			"nativeStart": local(1, 10, 0).Format(time.RFC3339), "webDesktopStart": local(2, 10, 0).In(moscow).Format("2006-01-02T15:04"), "webMobileStart": local(3, 10, 0).In(moscow).Format("2006-01-02T15:04")})
		harness, e := filepath.Abs("../../../apps/web/e2e/specialist-calendar-real.mjs")
		if e != nil {
			t.Fatal(e)
		}
		browserCtx, cancel := context.WithTimeout(ctx, 2*time.Minute)
		defer cancel()
		cmd := exec.CommandContext(browserCtx, "node", harness)
		cmd.Env = append(os.Environ(), "APGIC_SPECIALIST_CALENDAR_ORIGIN="+server.URL, "APGIC_SPECIALIST_CALENDAR_FIXTURE="+string(fixture))
		output, e := cmd.CombinedOutput()
		if e != nil {
			t.Fatalf("real calendar client journey %v %s", e, output)
		}
		t.Logf("%s", output)
	}
	// Current private policy owner is denied once independently restricted or
	// identity reconfirmed for deletion. No production data is involved.
	if _, err = store.UpsertProfile(client, "Synthetic restricted specialist", "PSYCHOLOGIST"); err != nil {
		t.Fatal(err)
	}
	if err = store.SaveSchedulePolicy(ctx, client, policy); err != nil {
		t.Fatal(err)
	}
	if _, err = store.db.ExecContext(ctx, "INSERT INTO platform_account_restrictions(identity_id,restricted_by) VALUES($1::uuid,$2::uuid)", client, owner); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReadSchedulePolicy(ctx, client); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("restricted read %v", err)
	}
	if err = store.SaveSchedulePolicyExpected(ctx, client, &policy, policyA); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("restricted write %v", err)
	}
	if _, err = store.SubmitAccountDeletionRequest(ctx, owner, "WEB"); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ConfirmAccountDeletionFromSession(ctx, owner, "session:"+newID()); err != nil {
		t.Fatal(err)
	}
	if _, err = store.ReadSchedulePolicy(ctx, owner); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("deleting read %v", err)
	}
	if err = store.SaveSchedulePolicyExpected(ctx, owner, &policy, policyA); !errors.Is(err, specialist.ErrOfferNotAuthorized) {
		t.Fatalf("deleting write %v", err)
	}
	t.Log("SPECIALIST_SCHEDULE_CANONICAL_OWNER_ZONE_AND_STALE_WRITE_OK")
}
