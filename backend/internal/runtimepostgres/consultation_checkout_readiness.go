package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// No raw seller refs, terminal IDs, digests, credentials or provider
// certificates are returned. This read-only owner projection cannot create an
// approval, payment, hold or settlement instruction.
func (c *Checker) ReadConsultationCheckoutReadiness(ctx context.Context, actor, after string, limit int) (specialist.ConsultationCheckoutReadiness, error) {
	return c.readConsultationCheckoutReadiness(ctx, actor, after, limit, defaultConsultationCheckoutDeps())
}
func (c *Checker) readConsultationCheckoutReadiness(ctx context.Context, actor, after string, limit int, deps consultationCheckoutDeps) (specialist.ConsultationCheckoutReadiness, error) {
	out := specialist.ConsultationCheckoutReadiness{IdentityID: actor, Items: []specialist.ConsultationCheckoutReadinessItem{}}
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || limit < 1 || limit > 50 {
		return out, specialist.ErrOfferInvalid
	}
	request, stop := context.WithTimeout(ctx, financeTimeout)
	defer stop()
	tx, err := c.db.BeginTx(request, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	var allowed bool
	if err = tx.QueryRowContext(request, `SELECT EXISTS(SELECT 1 FROM identities i WHERE i.id=$1::uuid AND NOT apgic_account_restricted(i.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=i.id AND d.state<>'REQUESTED'))`, actor).Scan(&allowed); err != nil {
		return out, err
	}
	if !allowed {
		return out, specialist.ErrOfferNotAuthorized
	}
	if after != "" {
		var owned bool
		if err = tx.QueryRowContext(request, `SELECT EXISTS(SELECT 1 FROM specialist_bookable_offers WHERE id=$1::uuid AND specialist_identity_id=$2::uuid)`, after, actor).Scan(&owned); err != nil {
			return out, err
		}
		if !owned {
			return out, specialist.ErrOfferNotAuthorized
		}
	}
	out, err = readConsultationReadinessTx(request, tx, actor, after, limit, false, deps)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}

// The same projection is used for authorized platform-admin operations. The
// admin caller has already performed grant/authz audit and cannot mutate via
// this helper. Limit prevents unbounded config work; a revoked/archived offer
// is shown as publication-ineligible without looking at another owner's route.
func readConsultationReadinessTx(ctx context.Context, tx *sql.Tx, actor, after string, limit int, admin bool, deps consultationCheckoutDeps) (specialist.ConsultationCheckoutReadiness, error) {
	out := specialist.ConsultationCheckoutReadiness{IdentityID: actor, Items: []specialist.ConsultationCheckoutReadinessItem{}}
	if err := tx.QueryRowContext(ctx, "SELECT transaction_timestamp()").Scan(&out.ObservedAt); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT offer.id::text,offer.product_id::text,offer.topic_id,offer.price_minor,offer.currency,offer.state,
 apgic_live_offer_valid(offer.id) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=offer.specialist_identity_id AND d.state<>'REQUESTED'),
 lower(p.owner_type)||'/'||p.owner_id::text,p.commercial_owner_ref,p.revenue_beneficiary_ref
 FROM specialist_bookable_offers offer JOIN products p ON p.id=offer.product_id
 WHERE ($1::boolean OR offer.specialist_identity_id=NULLIF($2,'')::uuid) AND (NULLIF($3,'') IS NULL OR offer.id>NULLIF($3,'')::uuid)
 ORDER BY offer.id LIMIT $4`, admin, actor, after, limit+1)
	if err != nil {
		return out, err
	}
	type row struct {
		item                                       specialist.ConsultationCheckoutReadinessItem
		offerState, owner, commercial, beneficiary string
		eligible                                   bool
	}
	var selected []row
	for rows.Next() {
		var r row
		if err = rows.Scan(&r.item.OfferID, &r.item.ProductID, &r.item.TopicID, &r.item.PriceMinor, &r.item.Currency, &r.offerState, &r.eligible, &r.owner, &r.commercial, &r.beneficiary); err != nil {
			rows.Close()
			return out, err
		}
		selected = append(selected, r)
	}
	if err = rows.Err(); err != nil {
		rows.Close()
		return out, err
	}
	rows.Close()
	if len(selected) > limit {
		out.NextCursor = selected[limit-1].item.OfferID
		selected = selected[:limit]
	}
	// Shared organization binding may cover many offers. Never log or put the
	// approved material in any response; cached only inside this one read.
	type binding struct {
		state, route, config, terminal, digest string
		healthAt                               sql.NullTime
	}
	bindings := map[string]binding{}
	type localConfig struct {
		seller academyBankSellerSecret
		err    error
	}
	configs := map[string]localConfig{}
	for _, r := range selected {
		i := r.item
		i.CheckoutEnabled = deps.checkoutEnabled
		i.WebhookEnabled = deps.webhookEnabled
		i.CheckoutState = "BLOCKED"
		i.PayoutState = "NOT_CONFIRMED"
		i.PublicationState = "NOT_ELIGIBLE"
		i.BindingState = "NOT_CHECKED"
		i.RouteState = "NOT_CHECKED"
		i.ConfigurationState = "NOT_CHECKED"
		if r.offerState == "PAUSED" {
			i.PublicationState = "PAUSED"
		}
		if !r.eligible {
			out.Items = append(out.Items, i)
			continue
		}
		i.PublicationState = "ELIGIBLE"
		b, ok := bindings[r.owner]
		if !ok {
			var anyBinding, activeBinding bool
			if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM commerce_bank_seller_bindings WHERE product_owner_ref=$1),EXISTS(SELECT 1 FROM commerce_bank_seller_bindings WHERE product_owner_ref=$1 AND revoked_at IS NULL)`, r.owner).Scan(&anyBinding, &activeBinding); err != nil {
				return out, err
			}
			b = binding{state: "MISSING", route: "NOT_CHECKED"}
			if anyBinding && !activeBinding {
				b.state = "REVOKED"
			}
			if activeBinding {
				b.state = "APPROVED"
				b.route = "ROUTE_UNAVAILABLE"
				var healthy bool
				err = tx.QueryRowContext(ctx, `SELECT cfg.id::text,seller.terminal_key,seller.approved_config_sha256,health.observed_at,
     COALESCE((`+consultationBankHealthPredicate+` AND health.observed_at<=now()),false)
     FROM commerce_bank_seller_bindings seller JOIN payment_provider_config_versions cfg ON cfg.id=seller.provider_config_id AND cfg.credential_version_ref=seller.credential_version_ref
     JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
     LEFT JOIN LATERAL(SELECT health,guardrail_action,observed_at FROM payment_provider_health_snapshots WHERE provider_config_id=cfg.id ORDER BY observed_at DESC,created_at DESC,id DESC LIMIT 1) health ON true
     WHERE seller.product_owner_ref=$1 AND `+consultationBankRoutePredicate, r.owner).Scan(&b.config, &b.terminal, &b.digest, &b.healthAt, &healthy)
				if err != nil && !errors.Is(err, sql.ErrNoRows) {
					return out, err
				}
				if err == nil {
					switch {
					case !b.healthAt.Valid:
						b.route = "HEALTH_MISSING"
					case b.healthAt.Time.Before(out.ObservedAt.Add(-10*time.Minute)) || b.healthAt.Time.After(out.ObservedAt):
						b.route = "HEALTH_STALE"
					case !healthy:
						b.route = "HEALTH_BLOCKED"
					default:
						b.route = "READY"
					}
				}
			}
			bindings[r.owner] = b
		}
		i.BindingState = b.state
		i.RouteState = b.route
		if b.config != "" {
			configKey := b.config + "|" + b.terminal + "|" + b.digest
			cached, ok := configs[configKey]
			if !ok {
				cached.seller, cached.err = deps.loadSeller(b.config, b.terminal, b.digest)
				configs[configKey] = cached
			}
			i.ConfigurationState = "APPROVED_CONFIG_UNAVAILABLE"
			if cached.err == nil {
				i.ConfigurationState = "POLICY_MISMATCH"
				if consultationSellerPolicyMatches(cached.seller, r.commercial, r.beneficiary, i.PriceMinor) {
					_, _, i.ConfigurationState = consultationLocalBankPreflight(cached.seller, b.terminal, i.PriceMinor, deps.loadCA)
				}
			}
		}
		if i.PublicationState == "ELIGIBLE" && i.BindingState == "APPROVED" && i.RouteState == "READY" && i.ConfigurationState == "VERIFIED_LOCAL" && deps.checkoutEnabled && deps.webhookEnabled {
			i.CheckoutState = "CONFIGURATION_READY"
		}
		out.Items = append(out.Items, i)
	}
	return out, nil
}

// Separate admin projection uses the same canonical source without placing
// per-offer local checks on the already expensive main operations dashboard.
func (c *Checker) ReadAdminConsultationCheckoutReadiness(ctx context.Context, actor, after string, limit int) (specialist.ConsultationCheckoutReadiness, error) {
	return c.readAdminConsultationCheckoutReadiness(ctx, actor, after, limit, defaultConsultationCheckoutDeps())
}
func (c *Checker) readAdminConsultationCheckoutReadiness(ctx context.Context, actor, after string, limit int, deps consultationCheckoutDeps) (specialist.ConsultationCheckoutReadiness, error) {
	out := specialist.ConsultationCheckoutReadiness{}
	if c == nil || c.db == nil || ctx == nil || !academyMediaUUID(actor) || (after != "" && !academyMediaUUID(after)) || limit < 1 || limit > 50 {
		return out, specialist.ErrOfferInvalid
	}
	request, stop := context.WithTimeout(ctx, financeTimeout)
	defer stop()
	tx, err := c.db.BeginTx(request, nil)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = authorizePlatformAdminRead(request, tx, actor, "consultation-checkout-readiness"); err != nil {
		return out, err
	}
	if after != "" {
		var exists bool
		if err = tx.QueryRowContext(request, `SELECT EXISTS(SELECT 1 FROM specialist_bookable_offers WHERE id=$1::uuid)`, after).Scan(&exists); err != nil {
			return out, err
		}
		if !exists {
			return out, specialist.ErrOfferInvalid
		}
	}
	out, err = readConsultationReadinessTx(request, tx, actor, after, limit, true, deps)
	if err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	return out, nil
}
