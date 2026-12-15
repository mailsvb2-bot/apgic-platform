package payments

import (
	"bytes"
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
)

// FindOrderPayment recovers a reference only. Neither CheckOrder nor this
// result authorizes a capture, entitlement or another Init.
func (a *TBankAcquiring) FindOrderPayment(ctx context.Context, orderID string, amount int64) (string, error) {
	if a == nil || a.client == nil || ctx == nil || !tbankOrderPattern.MatchString(orderID) || amount <= 0 {
		return "", ErrTBankCapture
	}
	fields := map[string]any{"TerminalKey": a.terminalKey, "OrderId": orderID}
	token, err := TBankToken(fields, a.password)
	if err != nil {
		return "", err
	}
	fields["Token"] = token
	payload, err := json.Marshal(fields)
	if err != nil {
		return "", err
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "https://securepay.tinkoff.ru/v2/CheckOrder", bytes.NewReader(payload))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Accept", "application/json")
	resp, err := a.client.Do(req)
	if err != nil {
		return "", err
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, 16385))
	if err != nil || resp.StatusCode != http.StatusOK || len(raw) > 16384 {
		return "", ErrTBankCapture
	}
	return parseOrderPayment(raw, a.terminalKey, orderID, amount)
}

func parseOrderPayment(raw []byte, terminal, orderID string, amount int64) (string, error) {
	var result struct {
		Terminal string            `json:"TerminalKey"`
		Order    string            `json:"OrderId"`
		Success  bool              `json:"Success"`
		Code     string            `json:"ErrorCode"`
		Payments []json.RawMessage `json:"Payments"`
	}
	if !tbankUniqueRootFields(raw) || json.Unmarshal(raw, &result) != nil ||
		!result.Success || result.Code != "0" || result.Terminal != terminal || result.Order != orderID ||
		len(result.Payments) != 1 {
		return "", ErrTBankCapture
	}
	// Multiple transactions are an explicit reconciliation conflict, even
	// when exactly one happens to match the amount.
	var payment struct {
		ID     json.Number `json:"PaymentId"`
		Amount json.Number `json:"Amount"`
		Status string      `json:"Status"`
	}
	if !tbankUniqueRootFields(result.Payments[0]) || json.Unmarshal(result.Payments[0], &payment) != nil {
		return "", ErrTBankCapture
	}
	value, err := payment.Amount.Int64()
	if err != nil || value != amount || payment.Status == "" {
		return "", ErrTBankCapture
	}
	id, err := strconv.ParseUint(string(payment.ID), 10, 64)
	if err != nil || id == 0 || strconv.FormatUint(id, 10) != string(payment.ID) {
		return "", ErrTBankCapture
	}
	return string(payment.ID), nil
}
