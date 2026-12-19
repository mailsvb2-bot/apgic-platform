package payments

import (
	"context"
	"encoding/json"
	"strconv"
	"strings"
)

// TBankSandboxPayout is an approved test deal allocation. The destination
// is a bank-issued CardId or an SBP destination, never raw card data.
// The runtime must persist its own claim BEFORE calling either mutation.
type TBankSandboxPayout struct {
	OrderID     string
	DealID      string
	RecipientID string
	AmountMinor int64
	FinalPayout bool
	CardID      string
	Phone       string
	SBPMemberID string
}

// InitSandboxPayout implements A2C_V2 section 2.3. Production mutation
// remains unavailable pending bank certification and durable runtime wiring.
// SBP Init itself can move money: never follow it with Payment.
func (a *TBankAcquiring) InitSandboxPayout(ctx context.Context, p TBankSandboxPayout) (TBankPayoutState, error) {
	if a == nil || a.client == nil || ctx == nil || ctx.Err() != nil ||
		!tbankOrderPattern.MatchString(p.OrderID) || !positivePayoutID(p.DealID) ||
		p.RecipientID == "" || len(p.RecipientID) > 128 ||
		strings.TrimSpace(p.RecipientID) != p.RecipientID ||
		strings.ContainsAny(p.RecipientID, "\r\n") ||
		p.AmountMinor <= 0 || p.AmountMinor > 10000000000 {
		return TBankPayoutState{}, ErrTBankPayout
	}
	fields := map[string]any{
		"OrderId": p.OrderID, "DealId": json.Number(p.DealID),
		"PaymentRecipientId": p.RecipientID, "Amount": p.AmountMinor,
		"FinalPayout": p.FinalPayout,
	}
	if p.CardID != "" {
		if !positivePayoutID(p.CardID) || p.Phone != "" || p.SBPMemberID != "" {
			return TBankPayoutState{}, ErrTBankPayout
		}
		fields["CardId"] = p.CardID
	} else {
		if len(p.Phone) != 11 || !strings.HasPrefix(p.Phone, "7") || !positivePayoutID(p.Phone) ||
			len(p.SBPMemberID) != 12 || !decimalPayoutDigits(p.SBPMemberID) {
			return TBankPayoutState{}, ErrTBankPayout
		}
		fields["Phone"] = p.Phone
		fields["SbpMemberId"] = p.SBPMemberID
	}
	return a.payoutRequest(ctx, "Init", p.OrderID, "", p.AmountMinor, fields, true)
}

// CompleteSandboxCardPayout implements section 2.4 for a card payout.
// The caller must pass the original persisted card request and the bank's
// checked payout observation. Never invoke on an SBP allocation.
func (a *TBankAcquiring) CompleteSandboxCardPayout(ctx context.Context, p TBankSandboxPayout, checked TBankPayoutState) (TBankPayoutState, error) {
	if a == nil || a.client == nil || ctx == nil || ctx.Err() != nil ||
		!tbankOrderPattern.MatchString(p.OrderID) || p.CardID == "" ||
		!positivePayoutID(p.CardID) || p.Phone != "" || p.SBPMemberID != "" ||
		checked.OrderID != p.OrderID || checked.Status != "CHECKED" ||
		!positivePayoutID(checked.PaymentID) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	return a.payoutRequest(ctx, "Payment", p.OrderID, checked.PaymentID, 0,
		map[string]any{"PaymentId": checked.PaymentID}, true)
}

func positivePayoutID(v string) bool {
	n, err := strconv.ParseUint(v, 10, 64)
	return err == nil && n > 0 && strconv.FormatUint(n, 10) == v
}

func decimalPayoutDigits(v string) bool {
	if v == "" {
		return false
	}
	for _, c := range v {
		if c < '0' || c > '9' {
			return false
		}
	}
	return true
}
