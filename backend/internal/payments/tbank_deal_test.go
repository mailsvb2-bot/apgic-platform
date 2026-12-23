package payments

import "testing"

func TestTBankSignedDealID(t *testing.T) {
	for _, tc := range []struct {
		raw  string
		want string
		ok   bool
	}{
		{`{"Status":"CONFIRMED"}`, "", true},
		{`{"SpAccumulationId":"12345678901234567890"}`, "12345678901234567890", true},
		{`{"SpAccumulationId":"0"}`, "", false},
		{`{"SpAccumulationId":"1","SpAccumulationId":"2"}`, "", false},
		{`{"SpAccumulationId":{"id":"1"}}`, "", false},
	} {
		got, err := TBankSignedDealID([]byte(tc.raw))
		if (err == nil) != tc.ok || got != tc.want {
			t.Fatalf("deal=%q err=%v for %s", got, err, tc.raw)
		}
	}
}
