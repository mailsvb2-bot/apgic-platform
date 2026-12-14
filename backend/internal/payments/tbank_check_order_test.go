package payments

import "testing"

func TestCheckOrderReferenceRequiresUniqueExactPayment(t *testing.T) {
	const prefix = `{"Success":true,"ErrorCode":"0","TerminalKey":"term","OrderId":"order","Payments":`
	for _, tc := range []struct {
		name, payments string
		want           bool
	}{
		{"exact", `[{"PaymentId":123,"Amount":100,"Status":"NEW"}]`, true},
		{"quoted", `[{"PaymentId":"123","Amount":100,"Status":"CONFIRMED"}]`, true},
		{"wrong amount", `[{"PaymentId":123,"Amount":101,"Status":"NEW"}]`, false},
		{"duplicate", `[{"PaymentId":123,"PaymentId":456,"Amount":100,"Status":"NEW"}]`, false},
		{"multiple", `[{"PaymentId":123,"Amount":100,"Status":"NEW"},{"PaymentId":456,"Amount":100,"Status":"REJECTED"}]`, false},
		{"empty", `[]`, false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			id, err := parseOrderPayment([]byte(prefix+tc.payments+"}"), "term", "order", 100)
			if (err == nil) != tc.want || (tc.want && id != "123") {
				t.Fatalf("unexpected result id=%q err=%v", id, err)
			}
		})
	}
}
