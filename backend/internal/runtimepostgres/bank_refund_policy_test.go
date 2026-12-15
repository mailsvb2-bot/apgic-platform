package runtimepostgres

import "testing"

func TestBankRefundExecutionPolicySeparatesProducts(t *testing.T) {
	t.Setenv("APGIC_ACADEMY_TBANK_REFUND_ENABLED", "true")
	t.Setenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED", "false")
	t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "true")
	a, c := BankRefundExecutionPolicy()
	if a || !c {
		t.Fatalf("academy=%v consultation=%v", a, c)
	}
	t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "false")
	a, c = BankRefundExecutionPolicy()
	if a || c {
		t.Fatal("explicit disable must override legacy")
	}
	t.Setenv("APGIC_TBANK_ACADEMY_REFUND_ENABLED", "")
	t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "")
	a, c = BankRefundExecutionPolicy()
	if !a || c {
		t.Fatal("legacy Academy switch must not enable consultation refunds")
	}
	t.Setenv("APGIC_ACADEMY_TBANK_REFUND_ENABLED", "false")
	t.Setenv("APGIC_TBANK_CONSULTATION_REFUND_ENABLED", "true")
	a, c = BankRefundExecutionPolicy()
	if a || !c {
		t.Fatal("consultation opt-in must not enable Academy refunds")
	}
}
