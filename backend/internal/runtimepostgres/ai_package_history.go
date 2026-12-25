package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
)

func (c *Checker) ReadAIPackageHistory(ctx context.Context, owner, after string, limit int) (commerce.AIPackageHistory, error) {
	if ctx == nil || !financeUUIDPattern.MatchString(owner) || limit < 1 || limit > 50 || (after != "" && !financeUUIDPattern.MatchString(after)) {
		return commerce.AIPackageHistory{}, commerce.ErrAIPackageHistoryInvalid
	}
	if c == nil || c.db == nil {
		return commerce.AIPackageHistory{}, errors.New("postgres checker unavailable")
	}
	request, cancel := context.WithTimeout(ctx, financeTimeout)
	defer cancel()
	tx, err := c.db.BeginTx(request, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return commerce.AIPackageHistory{}, err
	}
	defer tx.Rollback()
	out, err := readAIPackageHistoryTx(request, tx, owner, after, limit)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return commerce.AIPackageHistory{}, err
	}
	return out, nil
}
func readAIPackageHistoryTx(ctx context.Context, tx *sql.Tx, owner, after string, limit int) (commerce.AIPackageHistory, error) {
	out := commerce.AIPackageHistory{Scope: "VERIFIED_AI_SESSION_PACKAGES", IdentityID: owner, CheckoutState: commerce.AIPackageCheckoutUnavailable, Items: []commerce.AIPackageItem{}}
	if after != "" {
		var exists bool
		if err := tx.QueryRowContext(ctx, "SELECT EXISTS(SELECT 1 FROM noncash_ai_package_purchases WHERE entitlement_id=$1::uuid AND identity_id=$2::uuid)", after, owner).Scan(&exists); err != nil {
			return out, err
		}
		if !exists {
			return out, commerce.ErrAIPackageHistoryCursor
		}
	}
	if err := tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT p.entitlement_id::text,p.product_id::text,p.captured_at,p.valid_until,p.access_state,p.session_units,
 apgic_noncash_ai_package_used(p.entitlement_id),apgic_noncash_ai_package_reserved(p.entitlement_id),
 o.id::text,o.amount_minor,o.currency,terms.method_code,v.verified_at
 FROM noncash_ai_package_purchases p
 JOIN orders o ON o.id=p.order_id AND o.product_id=p.product_id
 JOIN noncash_ai_package_terms terms ON terms.id=p.terms_id AND terms.product_id=p.product_id
 JOIN store_transaction_verifications v ON v.id=p.verification_id AND v.identity_id=p.identity_id AND v.order_id=o.id
 WHERE p.identity_id=$1::uuid AND (NULLIF($2,'') IS NULL OR p.entitlement_id>NULLIF($2,'')::uuid)
 ORDER BY p.entitlement_id LIMIT $3`, owner, after, limit+1)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var item commerce.AIPackageItem
		if err = rows.Scan(&item.EntitlementID, &item.ProductID, &item.CapturedAt, &item.ValidUntil, &item.State, &item.PurchasedUnits, &item.ConsumedUnits, &item.ReservedUnits, &item.OrderID, &item.AmountMinor, &item.Currency, &item.StoreMethod, &item.VerifiedAt); err != nil {
			return out, err
		}
		if item.PurchasedUnits < 1 || item.PurchasedUnits > 10000 || item.ConsumedUnits < 0 || item.ReservedUnits < 0 || item.ConsumedUnits > item.PurchasedUnits || item.ReservedUnits > item.PurchasedUnits-item.ConsumedUnits {
			return commerce.AIPackageHistory{}, errors.New("inconsistent package units")
		}
		// Do not return incoherent or non-representable price evidence.
		if item.AmountMinor <= 0 || item.AmountMinor > 9007199254740991 || len(item.Currency) != 3 || (item.StoreMethod != "APPLE_IAP" && item.StoreMethod != "GOOGLE_PLAY_BILLING") || item.VerifiedAt.Before(item.CapturedAt) || item.VerifiedAt.After(out.ObservedAt) {
			return commerce.AIPackageHistory{}, errors.New("inconsistent immutable package purchase")
		}
		for _, char := range item.Currency {
			if char < 'A' || char > 'Z' {
				return commerce.AIPackageHistory{}, errors.New("invalid package currency")
			}
		}
		if item.State == "ACTIVE" {
			item.AvailableUnits = item.PurchasedUnits - item.ConsumedUnits - item.ReservedUnits
		}
		out.Items = append(out.Items, item)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	if len(out.Items) > limit {
		out.NextCursor = out.Items[limit-1].EntitlementID
		out.Items = out.Items[:limit]
	}
	return out, nil
}
