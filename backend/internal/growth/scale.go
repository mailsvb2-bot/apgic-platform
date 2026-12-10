package growth

import (
	"errors"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/marketcell"
)

var ErrPaidScaleDenied = errors.New("paid growth scale admission denied")

// RequirePaidScale admits only an exact-cell decision from the canonical
// MarketCell evaluator. Organic distribution is deliberately unaffected.
// This is an admission check, not an authorization to charge or send ads.
func RequirePaidScale(cellID string, decision marketcell.ScaleDecision) error {
	if cellID == "" || decision.MarketCellID != cellID ||
		!decision.Eligible || decision.ReasonCode != marketcell.ReasonScaleReady ||
		decision.PolicyVersion == "" || decision.EvidenceID == "" || len(decision.Breaches) != 0 {
		return ErrPaidScaleDenied
	}
	return nil
}
