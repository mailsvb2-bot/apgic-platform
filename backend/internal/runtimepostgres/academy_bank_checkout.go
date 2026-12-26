package runtimepostgres

import (
	"context"
	"encoding/json"
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/payments"
)

// AcademyBankCheckoutResult is a provider-owned payment redirect, not proof
// of payment. Rights are granted only by AcademyCommitBankCapture.
type AcademyBankCheckoutResult struct {
	OrderID    string
	AttemptID  string
	PaymentID  string
	PaymentURL string
	State      string
}

// AcademyRunBankCheckout uses the one canonical checkout execution path:
// persist legal snapshot/order/route/CREATED attempt -> claim SENT once ->
// external PSP Init -> persist PaymentId -> return bank payment URL.
// policy and receipt MUST originate from an approved server-side seller
// configuration, never browser input or invented tax settings.
// A crashed/ambiguous Init remains SENT without PaymentId; replay never
// sends a second bank charge, and reconciliation is required.
func (c *Checker) AcademyRunBankCheckout(
	ctx context.Context, buyer, courseID, requestID string,
	policy AcademyBankLegalPolicy, receipt json.RawMessage, description string,
	notificationURL string, bank *payments.TBankAcquiring,
) (AcademyBankCheckoutResult, error) {
	if ctx == nil || bank == nil || len(receipt) == 0 ||
		description == "" || notificationURL == "" {
		return AcademyBankCheckoutResult{}, academy.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return AcademyBankCheckoutResult{}, err
	}
	prepared, err := c.AcademyPrepareBankAttempt(buyer, courseID, requestID, policy)
	if err != nil {
		return AcademyBankCheckoutResult{}, err
	}
	// Only unclaimed CREATED may continue; the atomic claim prevents duplicate Init.
	if prepared.Replayed && (prepared.State != "CREATED" || prepared.ProviderReference.Valid) {
		return AcademyBankCheckoutResult{OrderID: prepared.OrderID,
			AttemptID: prepared.AttemptID, State: prepared.State}, academy.ErrConflict
	}
	if err = ctx.Err(); err != nil {
		return AcademyBankCheckoutResult{}, err
	}
	// The Bank instance supplied by the server must be authorized for the
	// exact owner of this persisted Order. This check happens BEFORE the
	// one-shot SENT claim and BEFORE any external PSP call.
	if err = c.AcademyBankSellerTerminalAuthorized(ctx, buyer, prepared.OrderID,
		prepared.AttemptID, bank.TerminalKey()); err != nil {
		return AcademyBankCheckoutResult{}, err
	}
	return c.executePreparedBankInit(ctx, buyer, prepared, receipt, description, notificationURL, bank, false)
}

// executePreparedBankInit uses the same durable claim, transport and binding
// for direct purchases and consultations. No caller may retry Init after SENT.
func (c *Checker) executePreparedBankInit(ctx context.Context, buyer string, prepared AcademyBankAttempt,
	receipt json.RawMessage, description, notificationURL string, bank *payments.TBankAcquiring,
	consultation bool,
) (AcademyBankCheckoutResult, error) {
	if ctx == nil || bank == nil || prepared.BuyerID != buyer ||
		prepared.State != "CREATED" || prepared.AmountMinor <= 0 || prepared.Currency != "RUB" ||
		len(receipt) == 0 || description == "" || notificationURL == "" {
		return AcademyBankCheckoutResult{}, academy.ErrInvalid
	}
	if err := ctx.Err(); err != nil {
		return AcademyBankCheckoutResult{}, err
	}
	request := payments.TBankInitRequest{OrderID: prepared.OrderID, AmountMinor: prepared.AmountMinor,
		Description: description, Receipt: receipt, NotificationURL: notificationURL}
	if err := payments.ValidateTBankInitRequest(request); err != nil {
		return AcademyBankCheckoutResult{}, errors.Join(academy.ErrConflict, err)
	}
	if err := c.claimBankInit(buyer, prepared.OrderID, prepared.AttemptID, bank.TerminalKey(), consultation); err != nil {
		return AcademyBankCheckoutResult{}, err
	}
	result, err := bank.Init(ctx, request)
	if err != nil {
		// Don't reset SENT to CREATED: bank may already have accepted Init.
		return AcademyBankCheckoutResult{}, errors.Join(academy.ErrUnavailable, err)
	}
	if err = c.bindBankInit(buyer, prepared.OrderID, prepared.AttemptID,
		bank.TerminalKey(), result.PaymentID, consultation); err != nil {
		// PSP response may be valid even when the DB update times out.
		// Never return a payment URL without a committed provider binding.
		return AcademyBankCheckoutResult{}, err
	}
	return AcademyBankCheckoutResult{
		OrderID: prepared.OrderID, AttemptID: prepared.AttemptID,
		PaymentID: result.PaymentID, PaymentURL: result.PaymentURL, State: "SENT",
	}, nil
}
