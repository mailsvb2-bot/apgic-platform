package payments

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

func TestTBankSandboxPayout(t *testing.T) {
	for _, rail := range []string{"card", "sbp"} {
		t.Run(rail, func(t *testing.T) {
			var calls int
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
				case "/e2c/v2/Payment/":
					if rail != "card" || fields["PaymentId"] != "123" {
						t.Fatal("unexpected Payment")
					}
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
			state, err := bank.InitSandboxPayout(context.Background(), p)
			if err != nil {
				t.Fatal(err)
			}
			result, err := bank.CompleteSandboxCardPayout(context.Background(), p, state)
			if rail == "card" && (err != nil || result.Status != "COMPLETED" || calls != 2) {
				t.Fatalf("card result=%+v err=%v calls=%d", result, err, calls)
			}
			if rail == "sbp" && (err == nil || calls != 1) {
				t.Fatal("SBP must never call Payment")
			}
		})
	}
}
