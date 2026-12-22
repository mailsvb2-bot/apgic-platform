package payments

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
)

func testAcceptSandboxInit(_ context.Context, _ SandboxPayoutAcceptance) error { return nil }

func TestTBankSandboxPayout(t *testing.T) {
	for _, rail := range []string{"card", "sbp"} {
		t.Run(rail, func(t *testing.T) {
			var calls int
			var paymentSubmitted bool
			var claims []SandboxPayoutClaim
			reserve := func(_ context.Context, claim SandboxPayoutClaim) error {
				claims = append(claims, claim)
				return nil
			}
			client := &http.Client{Transport: payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
				calls++
				var fields map[string]any
				if err := json.NewDecoder(req.Body).Decode(&fields); err != nil {
					t.Fatal(err)
				}
				if req.URL.Host != "rest-api-test.tinkoff.ru" || VerifyTBankNotificationToken(fields, "secret") != nil {
					t.Fatal("wrong endpoint or signature")
				}
				body := `{"Success":true,"ErrorCode":"0","TerminalKey":"terminal","OrderId":"order","PaymentId":"123","Status":"CHECKED","Amount":1000}`
				switch req.URL.Path {
				case "/e2c/v2/Init/":
					if fields["DealId"] != float64(456) || fields["Amount"] != float64(1000) || fields["PaymentRecipientId"] != "recipient" || fields["FinalPayout"] != true {
						t.Fatalf("wrong allocation: %v", fields)
					}
					if rail == "sbp" {
						if fields["SbpMemberId"] != "100000000004" || fields["CardId"] != nil {
							t.Fatal("wrong SBP route")
						}
						body = strings.Replace(body, "CHECKED", "COMPLETING", 1)
					} else if fields["CardId"] != "789" || fields["Phone"] != nil {
						t.Fatal("wrong card route")
					}
				case "/e2c/v2/GetState/":
					if fields["PaymentId"] != "123" {
						t.Fatal("wrong readback identity")
					}
					if paymentSubmitted || rail == "sbp" {
						body = strings.Replace(body, "CHECKED", "COMPLETED", 1)
					}
				case "/e2c/v2/Payment/":
					if rail != "card" || fields["PaymentId"] != "123" {
						t.Fatal("unexpected Payment")
					}
					paymentSubmitted = true
					body = strings.Replace(body, "CHECKED", "COMPLETED", 1)
				default:
					t.Fatalf("unexpected endpoint %s", req.URL.Path)
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}, nil
			})}
			bank, err := NewTBankAcquiring("terminal", "secret", client)
			if err != nil {
				t.Fatal(err)
			}
			p := TBankSandboxPayout{OrderID: "order", DealID: "456", RecipientID: "recipient", AmountMinor: 1000, FinalPayout: true}
			if rail == "card" {
				p.CardID = "789"
			} else {
				p.Phone, p.SBPMemberID = "79990000000", "100000000004"
			}
			state, err := bank.InitSandboxPayout(context.Background(), p, reserve, testAcceptSandboxInit)
			if err != nil {
				t.Fatal(err)
			}
			result, err := bank.CompleteSandboxCardPayout(context.Background(), p, state, reserve)
			if rail == "card" && (err != nil || result.Status != "COMPLETED" || calls != 3) {
				t.Fatalf("card result=%+v err=%v calls=%d", result, err, calls)
			}
			if rail == "sbp" && (err == nil || calls != 1) {
				t.Fatal("SBP must never call Payment")
			}
			final, err := bank.ConfirmSandboxPayout(context.Background(), p, state)
			if err != nil || final.Status != "COMPLETED" {
				t.Fatalf("final readback: %+v %v", final, err)
			}
			wantCalls, wantClaims := 2, 1
			if rail == "card" {
				wantCalls, wantClaims = 4, 2
			}
			if calls != wantCalls || len(claims) != wantClaims || claims[0].Phase != "INIT" ||
				(rail == "card" && (claims[1].Phase != "PAYMENT" || claims[1].OutgoingPaymentID != "123" ||
					claims[1].AllocationSHA256 != claims[0].AllocationSHA256)) {
				t.Fatal("claim or independent readback order changed")
			}
		})
	}
}

// The card mutation must never be reached on a caller-constructed CHECKED
// value. The bank's real outgoing identity has to originate at Init.
func TestSandboxPayoutRejectsForgedCheckedBeforeAnyPayment(t *testing.T) {
	calls := 0
	bank, err := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(`{"Success":true,"ErrorCode":"0","TerminalKey":"terminal","OrderId":"order","PaymentId":"123","Status":"COMPLETED","Amount":1000}`))}, nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	p := TBankSandboxPayout{OrderID: "order", DealID: "456", RecipientID: "recipient", AmountMinor: 1000, CardID: "789", FinalPayout: true}
	_, err = bank.CompleteSandboxCardPayout(context.Background(), p, TBankPayoutState{OrderID: "order", PaymentID: "123", Status: "CHECKED"}, func(context.Context, SandboxPayoutClaim) error { return nil })
	if err == nil || calls != 0 {
		t.Fatalf("forged checked observation reached a bank mutation: calls=%d err=%v", calls, err)
	}
}

const sandboxTestResponse = `{"Success":true,"ErrorCode":"0","TerminalKey":"terminal","OrderId":"order","PaymentId":"123","Status":"CHECKED","Amount":1000}`

func sandboxTestAllocation() TBankSandboxPayout {
	return TBankSandboxPayout{OrderID: "order", DealID: "456", RecipientID: "recipient", AmountMinor: 1000, CardID: "789", FinalPayout: true}
}

func sandboxTestHTTP(body string) *http.Response {
	return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(body))}
}

func TestSandboxPayoutClaimAndExactInitIdentity(t *testing.T) {
	var calls []string
	var claims []SandboxPayoutClaim
	reserve := func(_ context.Context, c SandboxPayoutClaim) error {
		claims = append(claims, c)
		return nil
	}
	transport := payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Host != "rest-api-test.tinkoff.ru" {
			t.Fatal("not sandbox")
		}
		calls = append(calls, req.URL.Path)
		if req.URL.Path == "/e2c/v2/Init/" && (len(claims) == 0 || claims[len(claims)-1].Phase != "INIT") {
			t.Fatal("egress before reservation")
		}
		return sandboxTestHTTP(sandboxTestResponse), nil
	})
	bank, err := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	p := sandboxTestAllocation()
	denied := func(context.Context, SandboxPayoutClaim) error { return errors.New("already claimed") }
	if _, err := bank.InitSandboxPayout(context.Background(), p, nil, testAcceptSandboxInit); err == nil {
		t.Fatal("missing claim accepted")
	}
	if _, err := bank.InitSandboxPayout(context.Background(), p, denied, testAcceptSandboxInit); err == nil {
		t.Fatal("denied claim accepted")
	}
	if len(calls) != 0 {
		t.Fatal("invalid Init reached bank")
	}
	init, err := bank.InitSandboxPayout(context.Background(), p, reserve, testAcceptSandboxInit)
	if err != nil {
		t.Fatal(err)
	}
	for _, mutate := range []func(*TBankSandboxPayout){
		func(x *TBankSandboxPayout) { x.DealID = "457" },
		func(x *TBankSandboxPayout) { x.RecipientID = "other" },
		func(x *TBankSandboxPayout) { x.AmountMinor++ },
		func(x *TBankSandboxPayout) { x.CardID = "790" },
		func(x *TBankSandboxPayout) { x.FinalPayout = false },
		func(x *TBankSandboxPayout) { x.OrderID = "other" },
	} {
		changed := p
		mutate(&changed)
		if _, err := bank.CompleteSandboxCardPayout(context.Background(), changed, init, reserve); err == nil {
			t.Fatal("changed allocation accepted")
		}
		if _, err := bank.ConfirmSandboxPayout(context.Background(), changed, init); err == nil {
			t.Fatal("changed allocation confirmed")
		}
	}
	for _, mutate := range []func(*TBankPayoutState){
		func(x *TBankPayoutState) { x.PaymentID = "999" },
		func(x *TBankPayoutState) { x.OrderID = "other" },
		func(x *TBankPayoutState) { x.Status = "NEW" },
		func(x *TBankPayoutState) { x.AmountMinor = nil },
		func(x *TBankPayoutState) { n := int64(1001); x.AmountMinor = &n },
	} {
		changed := init
		mutate(&changed)
		if _, err := bank.CompleteSandboxCardPayout(context.Background(), p, changed, reserve); err == nil {
			t.Fatal("changed receipt accepted")
		}
	}
	clone, _ := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: transport})
	if _, err := clone.CompleteSandboxCardPayout(context.Background(), p, init, reserve); err == nil {
		t.Fatal("receipt crossed an adapter instance")
	}
	raw, _ := json.Marshal(init)
	var restored TBankPayoutState
	if err := json.Unmarshal(raw, &restored); err != nil {
		t.Fatal(err)
	}
	if _, err := bank.CompleteSandboxCardPayout(context.Background(), p, restored, reserve); err == nil {
		t.Fatal("unverified serialized receipt accepted")
	}
	if len(calls) != 1 || len(claims) != 1 {
		t.Fatalf("forged request reached bank: %v / %v", calls, claims)
	}
}

func TestSandboxPayoutRequiresFreshIndependentChecked(t *testing.T) {
	for _, tc := range []struct{ name, readback string }{
		{"different ID", strings.Replace(sandboxTestResponse, `"123"`, `"456"`, 1)},
		{"different order", strings.Replace(sandboxTestResponse, `"order"`, `"other"`, 1)},
		{"different amount", strings.Replace(sandboxTestResponse, `"Amount":1000`, `"Amount":1001`, 1)},
		{"null amount", strings.Replace(sandboxTestResponse, `"Amount":1000`, `"Amount":null`, 1)},
		{"already completed", strings.Replace(sandboxTestResponse, "CHECKED", "COMPLETED", 1)},
		{"already rejected", strings.Replace(sandboxTestResponse, "CHECKED", "REJECTED", 1)},
		{"pending", strings.Replace(sandboxTestResponse, "CHECKED", "CREDIT_CHECKING", 1)},
	} {
		t.Run(tc.name, func(t *testing.T) {
			var calls []string
			claims := 0
			reserve := func(context.Context, SandboxPayoutClaim) error { claims++; return nil }
			bank, err := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
				calls = append(calls, req.URL.Path)
				if strings.HasSuffix(req.URL.Path, "/Init/") {
					return sandboxTestHTTP(sandboxTestResponse), nil
				}
				if strings.HasSuffix(req.URL.Path, "/GetState/") {
					return sandboxTestHTTP(tc.readback), nil
				}
				t.Fatal("unexpected mutation")
				return nil, nil
			})})
			if err != nil {
				t.Fatal(err)
			}
			p := sandboxTestAllocation()
			init, err := bank.InitSandboxPayout(context.Background(), p, reserve, testAcceptSandboxInit)
			if err != nil {
				t.Fatal(err)
			}
			if _, err := bank.CompleteSandboxCardPayout(context.Background(), p, init, reserve); err == nil {
				t.Fatal("invalid readback accepted")
			}
			if len(calls) != 2 || claims != 1 {
				t.Fatalf("unexpected call/claim count %v/%d", calls, claims)
			}
		})
	}
}

// This file-backed claimant is deliberately only a test provider. It shows
// both operations pass through the external durable reserve port even if the
// caller restarts, while APGIC does not invent a second money ledger.
func testSandboxDurableReserve(root string) SandboxPayoutReserve {
	return func(ctx context.Context, claim SandboxPayoutClaim) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		path := filepath.Join(root, claim.OrderID+"-"+claim.Phase)
		f, err := os.OpenFile(path, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer f.Close()
		if err = json.NewEncoder(f).Encode(claim); err != nil {
			return err
		}
		return f.Sync()
	}
}

func TestSandboxPayoutAmbiguousCompletionIsNeverRetried(t *testing.T) {
	dir := t.TempDir()
	reserve := testSandboxDurableReserve(dir)
	var initCalls, paymentCalls, readCalls atomic.Int32
	var status atomic.Value
	status.Store("CHECKED")
	transport := payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
		switch req.URL.Path {
		case "/e2c/v2/Init/":
			initCalls.Add(1)
			if _, err := os.Stat(filepath.Join(dir, "order-INIT")); err != nil {
				return nil, err
			}
			return sandboxTestHTTP(sandboxTestResponse), nil
		case "/e2c/v2/GetState/":
			readCalls.Add(1)
			// The documented readback amount can be absent; Init's amount
			// has already been checked exactly against the allocation.
			return sandboxTestHTTP(strings.Replace(strings.Replace(sandboxTestResponse, "CHECKED", status.Load().(string), 1), `,"Amount":1000`, "", 1)), nil
		case "/e2c/v2/Payment/":
			paymentCalls.Add(1)
			if _, err := os.Stat(filepath.Join(dir, "order-PAYMENT")); err != nil {
				return nil, err
			}
			return nil, errors.New("response lost after send")
		default:
			return nil, errors.New("unexpected call")
		}
	})
	bank, err := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: transport})
	if err != nil {
		t.Fatal(err)
	}
	p := sandboxTestAllocation()
	init, err := bank.InitSandboxPayout(context.Background(), p, reserve, testSandboxDurableAcceptance(dir))
	if err != nil {
		t.Fatal(err)
	}
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			if _, err := bank.CompleteSandboxCardPayout(context.Background(), p, init, reserve); err == nil {
				t.Error("ambiguous response cannot succeed")
			}
		}()
	}
	wg.Wait()
	if paymentCalls.Load() != 1 {
		t.Fatalf("duplicate payment: %d", paymentCalls.Load())
	}
	// A restart uses the same durable claimant; the lost receipt cannot be
	// turned into another Init or Payment. It can only be matched to the
	// external provider's recovered authenticated evidence later.
	restarted, _ := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: transport})
	if _, err := restarted.InitSandboxPayout(context.Background(), p, testSandboxDurableReserve(dir), testSandboxDurableAcceptance(dir)); err == nil {
		t.Fatal("durable Init claim bypassed")
	}
	if initCalls.Load() != 1 {
		t.Fatal("duplicate Init")
	}
	status.Store("COMPLETING")
	if _, err := bank.ConfirmSandboxPayout(context.Background(), p, init); err == nil {
		t.Fatal("intermediate readback confirmed")
	}
	status.Store("COMPLETED")
	final, err := restarted.RecoverSandboxPayout(context.Background(), p, testSandboxLoadAcceptance(dir))
	if err != nil || final.Status != "COMPLETED" || final.PaymentID != "123" {
		t.Fatalf("final readback: %+v %v", final, err)
	}
	if paymentCalls.Load() != 1 || readCalls.Load() < 2 {
		t.Fatal("readback must not replay Payment")
	}
}

// File storage models the external provider's durable attempt journal, not
// APGIC production storage. The original one-shot claim must already exist.
func testSandboxDurableAcceptance(root string) SandboxPayoutPersistAcceptance {
	return func(ctx context.Context, acceptance SandboxPayoutAcceptance) error {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		claimRaw, err := os.ReadFile(filepath.Join(root, acceptance.Claim.OrderID+"-INIT"))
		if err != nil {
			return err
		}
		var original SandboxPayoutClaim
		if json.Unmarshal(claimRaw, &original) != nil {
			return errors.New("invalid original claim")
		}
		expected := acceptance.Claim
		expected.OutgoingPaymentID = ""
		if expected != original {
			return errors.New("acceptance does not match original claim")
		}
		f, err := os.OpenFile(filepath.Join(root, original.OrderID+"-ACCEPTANCE"), os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
		if err != nil {
			return err
		}
		defer f.Close()
		if err = json.NewEncoder(f).Encode(acceptance); err != nil {
			return err
		}
		return f.Sync()
	}
}

func testSandboxLoadAcceptance(root string) SandboxPayoutLoadAcceptance {
	return func(ctx context.Context, key SandboxPayoutClaim) (SandboxPayoutAcceptance, error) {
		if ctx.Err() != nil {
			return SandboxPayoutAcceptance{}, ctx.Err()
		}
		var acceptance SandboxPayoutAcceptance
		raw, err := os.ReadFile(filepath.Join(root, key.OrderID+"-ACCEPTANCE"))
		if err != nil {
			return acceptance, err
		}
		if err = json.Unmarshal(raw, &acceptance); err != nil {
			return acceptance, err
		}
		original := acceptance.Claim
		original.OutgoingPaymentID = ""
		if original != key {
			return SandboxPayoutAcceptance{}, errors.New("foreign acceptance")
		}
		return acceptance, nil
	}
}

func TestSandboxPayoutCannotContinueIfAcceptanceNotDurable(t *testing.T) {
	var calls []string
	bank, err := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
		calls = append(calls, req.URL.Path)
		return sandboxTestHTTP(sandboxTestResponse), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	p := sandboxTestAllocation()
	dir := t.TempDir()
	reserve := testSandboxDurableReserve(dir)
	if _, err := bank.InitSandboxPayout(context.Background(), p, reserve, nil); err == nil || len(calls) != 0 {
		t.Fatal("missing acceptance journal reached bank")
	}
	persistFailure := func(context.Context, SandboxPayoutAcceptance) error { return errors.New("storage unavailable") }
	init, err := bank.InitSandboxPayout(context.Background(), p, reserve, persistFailure)
	if err == nil || init.PaymentID != "" || len(calls) != 1 {
		t.Fatal("unpersisted acceptance exposed", init, err, calls)
	}
	if _, err := bank.CompleteSandboxCardPayout(context.Background(), p, init, reserve); err == nil {
		t.Fatal("payment allowed with missing acceptance")
	}
	if _, err := bank.InitSandboxPayout(context.Background(), p, reserve, testSandboxDurableAcceptance(dir)); err == nil || len(calls) != 1 {
		t.Fatal("ambiguous init retried", calls)
	}
	if _, err := bank.RecoverSandboxPayout(context.Background(), p, testSandboxLoadAcceptance(dir)); err == nil || len(calls) != 1 {
		t.Fatal("missing acceptance used for readback", calls)
	}
}

func TestSandboxPayoutRestartReadbackMatchesExactAllocation(t *testing.T) {
	dir := t.TempDir()
	p := sandboxTestAllocation()
	// An authenticated Init has been persisted by an earlier adapter instance.
	bank, err := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
		if req.URL.Path != "/e2c/v2/Init/" {
			t.Fatal("unexpected old process operation")
		}
		return sandboxTestHTTP(sandboxTestResponse), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	if _, err := bank.InitSandboxPayout(context.Background(), p, testSandboxDurableReserve(dir), testSandboxDurableAcceptance(dir)); err != nil {
		t.Fatal(err)
	}
	var calls int
	status := "COMPLETING"
	response := func() string { return strings.Replace(sandboxTestResponse, "CHECKED", status, 1) }
	restarted, err := NewTBankAcquiring("terminal", "secret", &http.Client{Transport: payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
		calls++
		if req.URL.Host != "rest-api-test.tinkoff.ru" || req.URL.Path != "/e2c/v2/GetState/" {
			t.Fatal("recovery attempted mutation", req.URL)
		}
		return sandboxTestHTTP(response()), nil
	})})
	if err != nil {
		t.Fatal(err)
	}
	load := testSandboxLoadAcceptance(dir)
	for _, mutate := range []func(*SandboxPayoutAcceptance){
		func(a *SandboxPayoutAcceptance) { a.Claim.OrderID = "other" },
		func(a *SandboxPayoutAcceptance) { a.Claim.DealID = "457" },
		func(a *SandboxPayoutAcceptance) { a.Claim.AllocationSHA256 = "other" },
		func(a *SandboxPayoutAcceptance) { a.Claim.Phase = "PAYMENT" },
		func(a *SandboxPayoutAcceptance) { a.Claim.OutgoingPaymentID = "0123" },
		func(a *SandboxPayoutAcceptance) { a.AmountMinor++ },
		func(a *SandboxPayoutAcceptance) { a.InitStatus = "REJECTED" },
	} {
		corrupted := func(ctx context.Context, key SandboxPayoutClaim) (SandboxPayoutAcceptance, error) {
			a, err := load(ctx, key)
			mutate(&a)
			return a, err
		}
		if _, err := restarted.RecoverSandboxPayout(context.Background(), p, corrupted); err == nil {
			t.Fatal("corrupt durable acceptance confirmed")
		}
	}
	changed := p
	changed.RecipientID = "different"
	if _, err := restarted.RecoverSandboxPayout(context.Background(), changed, load); err == nil || calls != 0 {
		t.Fatal("foreign allocation reached bank")
	}
	if _, err := restarted.RecoverSandboxPayout(context.Background(), p, load); err == nil {
		t.Fatal("pending is not final")
	}
	status = "REJECTED"
	rejected, err := restarted.RecoverSandboxPayout(context.Background(), p, load)
	if err != nil || rejected.Status != "REJECTED" || rejected.PaymentID != "123" {
		t.Fatal(rejected, err)
	}
	status = "COMPLETED"
	final, err := restarted.RecoverSandboxPayout(context.Background(), p, load)
	if err != nil || final.Status != "COMPLETED" || final.PaymentID != "123" || calls != 3 {
		t.Fatal(final, err, calls)
	}
	if _, err := restarted.CompleteSandboxCardPayout(context.Background(), p, final, testSandboxDurableReserve(dir)); err == nil || calls != 3 {
		t.Fatal("readback upgraded to write capability")
	}
}
