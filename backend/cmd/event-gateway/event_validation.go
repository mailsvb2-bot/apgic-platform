package main

import (
	"encoding/json"
	"io"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Accept only the persistently recorded event families that this gateway
// can verify against the canonical outbox table in the same transaction.
// This is a durable receipt endpoint, not an independent Academy event owner.
func validGatewayEnvelope(e event) bool {
	if e.EventID == "" || e.IdempotencyKey == "" || e.AggregateRef == "" ||
		e.AggregateVersion == 0 || len(e.Payload) == 0 || !json.Valid(e.Payload) {
		return false
	}
	if e.EventType == "booking.ledger_committed" {
		if e.SchemaVersion != "1" || e.AggregateVersion != 1 || e.Producer != "booking-ledger" {
			return false
		}
		var p payload
		dec := json.NewDecoder(strings.NewReader(string(e.Payload)))
		dec.DisallowUnknownFields()
		if dec.Decode(&p) != nil || p.BookingID == "" || p.LedgerEntryID == "" ||
			p.EconomicEventRef == "" || e.AggregateRef != "booking/"+p.BookingID ||
			e.IdempotencyKey != "booking-ledger:"+p.EconomicEventRef {
			return false
		}
		var trailing any
		return dec.Decode(&trailing) == io.EOF
	}
	if strings.HasPrefix(e.EventType, "finance.") {
		return validFinanceGatewayEnvelope(e)
	}
	// Academy events are emitted exclusively by academyEvent() in the
	// existing transaction. Reject forged envelope metadata before the
	// canonical SQL row and full payload comparison in consume().
	if !strings.HasPrefix(e.EventType, "academy.") ||
		e.SchemaVersion != "academy-event-v1" || e.Producer != "apgic-academy" ||
		!strings.HasPrefix(e.AggregateRef, "academy/") ||
		e.CorrelationID != e.EventID ||
		e.IdempotencyKey != e.EventType+"/"+e.AggregateRef+"/"+e.EventID {
		return false
	}
	var object map[string]json.RawMessage
	if err := json.Unmarshal(e.Payload, &object); err != nil || len(object) == 0 {
		return false
	}
	return true
}

// Finance receipts acknowledge transport to this gateway only, not bank
// execution. The original owner and its signed provider evidence remain
// authoritative. Match the same scope/ref convention as financeOutboxEvent.
func validFinanceGatewayEnvelope(e event) bool {
	if e.Producer != "finance-r4" || e.SchemaVersion != "1" || e.AggregateVersion != 1 {
		return false
	}
	var scope string
	switch e.EventType {
	case "finance.settlement_instruction.requested":
		scope = "finance-settlement-requested"
	case "finance.payout_instruction.requested":
		scope = "finance-payout-requested"
	case "finance.dispute_effect.recorded":
		scope = "finance-dispute-recorded"
	case "finance.reconciliation_discrepancy.opened":
		scope = "finance-discrepancy-opened"
	case "finance.reconciliation_discrepancy.resolved":
		scope = "finance-discrepancy-resolved"
	default:
		return false
	}
	var p struct {
		SettlementInstructionID string `json:"settlement_instruction_id"`
		DiscrepancyID            string `json:"discrepancy_id"`
	}
	if json.Unmarshal(e.Payload, &p) != nil || p.SettlementInstructionID == "" ||
		e.AggregateRef != "settlement/"+p.SettlementInstructionID || e.CausationID == "" {
		return false
	}
	ref, ok := strings.CutPrefix(e.CorrelationID, "finance/")
	if !ok || ref == "" || e.IdempotencyKey != scope+":"+ref {
		return false
	}
	switch e.EventType {
	case "finance.settlement_instruction.requested", "finance.payout_instruction.requested":
		if ref != p.SettlementInstructionID {
			return false
		}
	case "finance.reconciliation_discrepancy.opened", "finance.reconciliation_discrepancy.resolved":
		if ref != p.DiscrepancyID {
			return false
		}
	}
	id, err := persistentid.FromRef("outbox-"+scope, ref)
	return err == nil && id == e.EventID
}
