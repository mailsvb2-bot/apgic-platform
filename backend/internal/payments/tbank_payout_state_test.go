package payments

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type payoutReadbackTransport func(*http.Request) (*http.Response, error)

func (f payoutReadbackTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	return f(r)
}

func TestTBankPayoutReadback(t *testing.T) {
	const good = `{"Success":"true","ErrorCode":"0","TerminalKey":"terminal","OrderId":"order","PaymentId":"123","Status":"COMPLETED"}`
	for _, tc := range []struct {
		name string
		body string
		ok   bool
	}{
		{"completed", good, true},
		{"pending", strings.Replace(good, "COMPLETED", "COMPLETING", 1), true},
		{"wrong payout", strings.Replace(good, "123", "124", 1), false},
		{"wrong order", strings.Replace(good, "order", "other", 1), false},
		{"wrong terminal", strings.Replace(good, "terminal", "other", 1), false},
		{"duplicate", strings.Replace(good, `"Status":"COMPLETED"`, `"Status":"NEW","Status":"COMPLETED"`, 1), false},
		{"unknown status", strings.Replace(good, "COMPLETED", "CONFIRMED", 1), false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			client := &http.Client{Transport: payoutReadbackTransport(func(req *http.Request) (*http.Response, error) {
				if req.URL.String() != "https://rest-api-test.tinkoff.ru/e2c/v2/GetState/" || req.Method != http.MethodPost {
					t.Fatalf("unexpected request %s %s", req.Method, req.URL)
				}
				var fields map[string]any
				if err := json.NewDecoder(req.Body).Decode(&fields); err != nil {
					t.Fatal(err)
				}
				if fields["PaymentId"] != "123" || VerifyTBankNotificationToken(fields, "secret") != nil {
					t.Fatal("invalid request signature or payout identity")
				}
				return &http.Response{StatusCode: 200, Body: io.NopCloser(strings.NewReader(tc.body))}, nil
			})}
			bank, err := NewTBankAcquiring("terminal", "secret", client)
			if err != nil {
				t.Fatal(err)
			}
			state, err := bank.ReadPayoutState(context.Background(), "order", "123", true)
			if (err == nil) != tc.ok || (tc.ok && state.PaymentID != "123") {
				t.Fatalf("state=%+v err=%v", state, err)
			}
		})
	}
}
