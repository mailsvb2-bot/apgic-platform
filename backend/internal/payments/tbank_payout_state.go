package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"strconv"
)

var ErrTBankPayout = errors.New("tbank payout outcome unverified")

// TBankPayoutState is a readback observation, not ledger or payout evidence.
// A2C_V2 v1.23 sections 2.5 and 3.3. PaymentID is the outgoing payout ID,
// never the incoming acquiring payment ID.
type TBankPayoutState struct {
	PaymentID string
	OrderID   string
	Status    string
	// Amount is optional in provider readback. The original verified Init
	// amount remains authoritative; a present contradictory amount is rejected.
	AmountMinor *int64
	sandboxInit *sandboxPayoutInitReceipt
}

// ReadPayoutState uses the existing approved terminal transport and token
// signer. It never submits a payout or changes any canonical business state.
// Amount is optional in GetState and is not sufficient settlement proof.
func (a *TBankAcquiring) ReadPayoutState(ctx context.Context, orderID, paymentID string, sandbox bool) (TBankPayoutState, error) {
	if a == nil || a.client == nil || ctx == nil || !tbankOrderPattern.MatchString(orderID) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	id, err := strconv.ParseUint(paymentID, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != paymentID {
		return TBankPayoutState{}, ErrTBankPayout
	}
	return a.payoutRequest(ctx, "GetState", orderID, paymentID, 0, map[string]any{"PaymentId": paymentID}, sandbox)
}

// payoutRequest is the single transport for the token-authenticated A2C
// protocol. A response is an observation only. No automatic retries.
func (a *TBankAcquiring) payoutRequest(ctx context.Context, method, orderID, paymentID string, amount int64, fields map[string]any, sandbox bool) (TBankPayoutState, error) {
	fields["TerminalKey"] = a.terminalKey
	token, err := TBankToken(fields, a.password)
	if err != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	fields["Token"] = token
	body, err := json.Marshal(fields)
	if err != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	endpoint := "https://securepay.tinkoff.ru/e2c/v2/" + method + "/"
	if sandbox {
		endpoint = "https://rest-api-test.tinkoff.ru/e2c/v2/" + method + "/"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
	if err != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if err != nil || resp.StatusCode != http.StatusOK || len(raw) > 16384 || !tbankUniqueRootFields(raw) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	// Exact case-sensitive keys: no JSON struct aliasing of bank fields.
	var value map[string]json.RawMessage
	if json.Unmarshal(raw, &value) != nil {
		return TBankPayoutState{}, ErrTBankPayout
	}
	var terminal, order, payment, status, errorCode string
	if json.Unmarshal(value["TerminalKey"], &terminal) != nil ||
		json.Unmarshal(value["OrderId"], &order) != nil ||
		json.Unmarshal(value["PaymentId"], &payment) != nil ||
		json.Unmarshal(value["Status"], &status) != nil ||
		json.Unmarshal(value["ErrorCode"], &errorCode) != nil ||
		(string(value["Success"]) != "true" && string(value["Success"]) != `"true"`) ||
		errorCode != "0" || terminal != a.terminalKey || order != orderID || (paymentID != "" && payment != paymentID) {
		return TBankPayoutState{}, ErrTBankPayout
	}
	id, err := strconv.ParseUint(payment, 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != payment {
		return TBankPayoutState{}, ErrTBankPayout
	}
	var observedAmount *int64
	if rawAmount, present := value["Amount"]; present {
		var got int64
		if json.Unmarshal(rawAmount, &got) != nil || got <= 0 || (amount > 0 && got != amount) {
			return TBankPayoutState{}, ErrTBankPayout
		}
		observedAmount = &got
	} else if amount > 0 {
		return TBankPayoutState{}, ErrTBankPayout
	}
	switch status {
	case "NEW", "CHECKING", "CHECKED", "AUTHORIZING", "AUTHORIZED", "CREDIT_CHECKING", "COMPLETING", "COMPLETED", "REJECTED":
		return TBankPayoutState{PaymentID: payment, OrderID: order, Status: status, AmountMinor: observedAmount}, nil
	default:
		return TBankPayoutState{}, ErrTBankPayout
	}
}
