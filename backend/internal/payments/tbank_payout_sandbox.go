package payments

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"strconv"
	"strings"
	"sync/atomic"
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

// SandboxPayoutClaim is a non-secret request to the EXTERNAL provider's
// durable attempt owner. Reserve must persist a one-shot claim before
// returning nil, refusing duplicates/changed allocation/replayed Payment
// even after a crash. APGIC core does not store or execute that provider claim.
type SandboxPayoutClaim struct {
	Phase             string
	OrderID           string
	DealID            string
	AllocationSHA256  string
	OutgoingPaymentID string
}

type SandboxPayoutReserve func(context.Context, SandboxPayoutClaim) error

// SandboxPayoutAcceptance is the authenticated Init response's non-secret
// identity, bound to the exact durable allocation claim. The external
// provider's existing attempt owner must store it immutably before the
// adapter exposes a successful Init result. Never serialize card/phone data.
type SandboxPayoutAcceptance struct {
	Claim       SandboxPayoutClaim
	AmountMinor int64
	InitStatus  string
}

type SandboxPayoutPersistAcceptance func(context.Context, SandboxPayoutAcceptance) error
type SandboxPayoutLoadAcceptance func(context.Context, SandboxPayoutClaim) (SandboxPayoutAcceptance, error)

func sandboxAcceptedStatus(status string) bool {
	switch status {
	case "NEW", "CHECKING", "CHECKED", "AUTHORIZING", "AUTHORIZED", "CREDIT_CHECKING", "COMPLETING", "COMPLETED":
		return true
	default:
		return false
	}
}

// An in-process verified Init receipt is deliberately not reconstructible
// from arbitrary JSON or PaymentId. Lost process state must be reconciled
// by the external owner, never guessed/replayed by this adapter.
type sandboxPayoutInitReceipt struct {
	owner             *TBankAcquiring
	allocation        string
	paymentID         string
	orderID           string
	status            string
	completionClaimed atomic.Bool
}

func (a *TBankAcquiring) sandboxAllocationDigest(p TBankSandboxPayout) string {
	body, _ := json.Marshal(struct {
		Terminal   string
		Allocation TBankSandboxPayout
	}{a.terminalKey, p})
	digest := sha256.Sum256(body)
	return hex.EncodeToString(digest[:])
}

func (a *TBankAcquiring) verifiedSandboxInit(p TBankSandboxPayout, init TBankPayoutState) (*sandboxPayoutInitReceipt, bool) {
	receipt := init.sandboxInit
	if a == nil || receipt == nil || receipt.owner != a || receipt.orderID != p.OrderID || receipt.orderID != init.OrderID ||
		receipt.paymentID != init.PaymentID || receipt.status != init.Status ||
		receipt.allocation != a.sandboxAllocationDigest(p) || init.AmountMinor == nil || *init.AmountMinor != p.AmountMinor {
		return nil, false
	}
	return receipt, true
}

// InitSandboxPayout implements A2C_V2 section 2.3. Production mutation
// remains unavailable pending bank certification and durable runtime wiring.
// SBP Init itself can move money: never follow it with Payment.
func (a *TBankAcquiring) InitSandboxPayout(ctx context.Context, p TBankSandboxPayout, reserve SandboxPayoutReserve, persist SandboxPayoutPersistAcceptance) (TBankPayoutState, error) {
	if a == nil || a.client == nil || ctx == nil || ctx.Err() != nil || reserve == nil || persist == nil ||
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
	allocation := a.sandboxAllocationDigest(p)
	if reserve(ctx, SandboxPayoutClaim{Phase: "INIT", OrderID: p.OrderID, DealID: p.DealID, AllocationSHA256: allocation}) != nil || ctx.Err() != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	state, err := a.payoutRequest(ctx, "Init", p.OrderID, "", p.AmountMinor, fields, true)
	if err != nil {
		return TBankPayoutState{}, err
	}
	// A lost response or failed journal write is ambiguous. The INIT claim
	// remains consumed and must not be retried. Payment cannot proceed until
	// the external attempt owner has durably saved the authenticated identity.
	if !sandboxAcceptedStatus(state.Status) || state.AmountMinor == nil || *state.AmountMinor != p.AmountMinor ||
		persist(ctx, SandboxPayoutAcceptance{
			Claim: SandboxPayoutClaim{Phase: "INIT", OrderID: p.OrderID, DealID: p.DealID,
				AllocationSHA256: allocation, OutgoingPaymentID: state.PaymentID},
			AmountMinor: p.AmountMinor, InitStatus: state.Status,
		}) != nil || ctx.Err() != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	state.sandboxInit = &sandboxPayoutInitReceipt{owner: a, allocation: allocation, paymentID: state.PaymentID, orderID: state.OrderID, status: state.Status}
	return state, nil
}

// CompleteSandboxCardPayout requires the adapter's own verified Init result,
// an independent current CHECKED GetState for that exact outgoing identity,
// and the external owner's durable Payment claim. The Payment response is
// still only an observation. Never invoke Payment on an SBP allocation.
func (a *TBankAcquiring) CompleteSandboxCardPayout(ctx context.Context, p TBankSandboxPayout, init TBankPayoutState, reserve SandboxPayoutReserve) (TBankPayoutState, error) {
	if a == nil || a.client == nil || ctx == nil || ctx.Err() != nil || reserve == nil ||
		p.CardID == "" || p.Phone != "" || p.SBPMemberID != "" {
		return TBankPayoutState{}, ErrTBankPayout
	}
	receipt, verified := a.verifiedSandboxInit(p, init)
	if !verified || (init.Status != "NEW" && init.Status != "CHECKING" && init.Status != "CHECKED") || receipt.completionClaimed.Load() {
		return TBankPayoutState{}, ErrTBankPayout
	}
	checked, err := a.ReadPayoutState(ctx, p.OrderID, init.PaymentID, true)
	if err != nil || checked.Status != "CHECKED" || (checked.AmountMinor != nil && *checked.AmountMinor != p.AmountMinor) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	if !receipt.completionClaimed.CompareAndSwap(false, true) || reserve(ctx, SandboxPayoutClaim{
		Phase: "PAYMENT", OrderID: p.OrderID, DealID: p.DealID, AllocationSHA256: receipt.allocation, OutgoingPaymentID: init.PaymentID,
	}) != nil || ctx.Err() != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	// A transport failure here is ambiguous. The claim is never released;
	// only ConfirmSandboxPayout can reconcile the exact original payout.
	state, err := a.payoutRequest(ctx, "Payment", p.OrderID, init.PaymentID, 0, map[string]any{"PaymentId": init.PaymentID}, true)
	if err != nil || (state.AmountMinor != nil && *state.AmountMinor != p.AmountMinor) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	return state, nil
}

// ConfirmSandboxPayout is read-only and accepts only COMPLETED/REJECTED from
// fresh GetState on the same Init identity. Init or Payment's reply alone
// never proves finality. No canonical APGIC ledger state is changed here.
func (a *TBankAcquiring) ConfirmSandboxPayout(ctx context.Context, p TBankSandboxPayout, init TBankPayoutState) (TBankPayoutState, error) {
	if a == nil || a.client == nil || ctx == nil || ctx.Err() != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	if _, verified := a.verifiedSandboxInit(p, init); !verified {
		return TBankPayoutState{}, ErrTBankPayout
	}
	return a.confirmSandboxPayoutIdentity(ctx, p, init.PaymentID)
}

// RecoverSandboxPayout is the restart-safe READ-ONLY path. Load is the trusted
// external attempt owner's immutable journal lookup, not a caller-supplied
// receipt or an APGIC ledger writer. Match every allocation field before any
// bank request. This never reconstructs an in-process Init capability and
// cannot authorize Payment. Unknown/missing acceptance remains unresolved.
func (a *TBankAcquiring) RecoverSandboxPayout(ctx context.Context, p TBankSandboxPayout, load SandboxPayoutLoadAcceptance) (TBankPayoutState, error) {
	if a == nil || a.client == nil || ctx == nil || ctx.Err() != nil || load == nil ||
		!tbankOrderPattern.MatchString(p.OrderID) || !positivePayoutID(p.DealID) || p.AmountMinor <= 0 ||
		p.AmountMinor > 10000000000 {
		return TBankPayoutState{}, ErrTBankPayout
	}
	key := SandboxPayoutClaim{Phase: "INIT", OrderID: p.OrderID, DealID: p.DealID, AllocationSHA256: a.sandboxAllocationDigest(p)}
	accepted, err := load(ctx, key)
	if err != nil || ctx.Err() != nil || accepted.Claim.Phase != key.Phase ||
		accepted.Claim.OrderID != key.OrderID || accepted.Claim.DealID != key.DealID ||
		accepted.Claim.AllocationSHA256 != key.AllocationSHA256 || !positivePayoutID(accepted.Claim.OutgoingPaymentID) ||
		accepted.AmountMinor != p.AmountMinor || !sandboxAcceptedStatus(accepted.InitStatus) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	return a.confirmSandboxPayoutIdentity(ctx, p, accepted.Claim.OutgoingPaymentID)
}

func (a *TBankAcquiring) confirmSandboxPayoutIdentity(ctx context.Context, p TBankSandboxPayout, outgoingID string) (TBankPayoutState, error) {
	state, err := a.ReadPayoutState(ctx, p.OrderID, outgoingID, true)
	if err != nil || (state.Status != "COMPLETED" && state.Status != "REJECTED") || (state.AmountMinor != nil && *state.AmountMinor != p.AmountMinor) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	return state, nil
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
