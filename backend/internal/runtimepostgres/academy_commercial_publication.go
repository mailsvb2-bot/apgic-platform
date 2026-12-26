package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"time"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/academy"
)

// AcademyCommercialPublication never silently publishes a paid product from a
// curriculum action or price setting. Readback is signed and scoped to the
// same author and Commerce owner as the explicit publication operation.
func (c *Checker) AcademyCommercialPublication(actor, courseID string) (academy.CommercialPublication, error) {
	return c.academyCommercialPublication(actor, courseID, "", 0, false)
}

func (c *Checker) AcademyPublishCommercialOffer(actor, courseID, versionID string, revision int64) (academy.CommercialPublication, error) {
	if !academyMediaUUID(versionID) || revision <= 0 {
		return academy.CommercialPublication{}, academy.ErrInvalid
	}
	return c.academyCommercialPublication(actor, courseID, versionID, revision, true)
}

func (c *Checker) academyCommercialPublication(actor, courseID, versionID string, revision int64, publish bool) (academy.CommercialPublication, error) {
	var out academy.CommercialPublication
	if !academyMediaUUID(actor) || !academyMediaUUID(courseID) {
		return out, academy.ErrInvalid
	}
	ctx, cancel, tx, err := academyBegin(c)
	defer cancel()
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	// Serialize against platform account restriction's existing identity lock;
	// qualification for marketplace services remains a separate canonical owner.
	if err = academyCommercialIdentity(ctx, tx, actor); err != nil {
		return out, err
	}
	owned, err := academyAuthor(ctx, tx, actor, courseID)
	if err != nil {
		return out, err
	}
	if !owned {
		return out, academy.ErrDenied
	}
	var courseState, ownerKind, ownerID, commercialOwner, beneficiary, mode string
	var rightsReady, deliveryReady, exactAuthors bool
	out.CourseID, out.Currency = courseID, "RUB"
	if err = tx.QueryRowContext(ctx, `SELECT product_id::text FROM academy_courses WHERE id=$1::uuid`, courseID).Scan(&out.ProductID); err != nil {
		return out, err
	}
	allowed, err := academyOwnedProduct(ctx, tx, actor, out.ProductID)
	if err != nil {
		return out, err
	}
	if !allowed {
		return out, academy.ErrDenied
	}
	var activeScope bool
	if err = tx.QueryRowContext(ctx, `SELECT apgic_lock_product_scope($1::uuid)`, out.ProductID).Scan(&activeScope); err != nil {
		return out, err
	}
	if err = academyConfigureLearnerVideoRelease(ctx, tx); err != nil {
		return out, err
	}
	err = tx.QueryRowContext(ctx, `SELECT c.product_id::text,c.state,p.owner_type,p.owner_id::text,p.commercial_owner_ref,p.revenue_beneficiary_ref,p.status,p.author_refs=ARRAY['identity/'||c.author_id::text]::text[],
 COALESCE(v.id::text,''),COALESCE(v.version_no,0),COALESCE(v.rights_ready,false),COALESCE(v.delivery_ready,false),
 COALESCE(t.access_mode,''),COALESCE(t.price_minor,0),COALESCE(t.revision,0)
 FROM academy_courses c JOIN products p ON p.id=c.product_id
 LEFT JOIN LATERAL (SELECT version.id,version.version_no,
 EXISTS(SELECT 1 FROM academy_original_rights r WHERE r.version_id=version.id AND r.author_id=c.author_id
 AND r.curriculum_sha256=academy_curriculum_fingerprint(version.id)) rights_ready,
 academy_video_learner_delivery_ready(version.id) delivery_ready
 FROM academy_course_versions version WHERE version.course_id=c.id AND version.state='PUBLISHED'
 ORDER BY version.version_no DESC LIMIT 1) v ON true
 LEFT JOIN commerce_product_access_terms t ON t.product_id=p.id
 WHERE c.id=$1::uuid FOR UPDATE OF p`, courseID).Scan(&out.ProductID, &courseState, &ownerKind, &ownerID, &commercialOwner, &beneficiary, &out.ProductState, &exactAuthors,
		&out.VersionID, &out.VersionNo, &rightsReady, &deliveryReady, &mode, &out.PriceMinor, &out.OfferRevision)
	if err != nil {
		return out, err
	}
	ownerRef := ownerKind
	if ownerKind == "IDENTITY" {
		ownerRef = "identity/" + ownerID
	} else if ownerKind == "ORGANIZATION" {
		ownerRef = "organization/" + ownerID
	}
	out.SellerApproved, err = academyCommercialSellerApproved(ctx, tx, ownerRef)
	if err != nil {
		return out, err
	}
	switch {
	case !activeScope:
		out.BlockingReason = "PRODUCT_SCOPE_INACTIVE"
	case courseState != "PUBLISHED" || out.VersionID == "" || !rightsReady:
		out.BlockingReason = "CURRICULUM_NOT_READY"
	case mode != "PAID" || out.PriceMinor <= 0 || out.OfferRevision <= 0:
		out.BlockingReason = "PAID_OFFER_REQUIRED"
	case !deliveryReady:
		out.BlockingReason = "DELIVERY_NOT_READY"
	case !out.SellerApproved:
		out.BlockingReason = "SELLER_NOT_APPROVED"
	case out.ProductState == "PUBLISHED": // Existing organization publication remains owned by its own route.
	case ownerKind != "IDENTITY" || ownerID != actor || commercialOwner != ownerRef || beneficiary != ownerRef || !exactAuthors || out.ProductState != "DRAFT":
		out.BlockingReason = "PRODUCT_OWNER_UNSUPPORTED"
	default:
		out.CanPublish = true
	}
	if !publish {
		return out, nil
	}
	if versionID != out.VersionID || revision != out.OfferRevision {
		return academy.CommercialPublication{}, academy.ErrConflict
	}
	if out.ProductState == "PUBLISHED" && out.BlockingReason == "" {
		return out, nil
	}
	if !out.CanPublish {
		return out, academy.ErrState
	}
	// Canonical Commerce update + existing audit owner in the same transaction.
	if err = publishProductStateTx(ctx, tx, actor, ownerID, ownerRef, out.ProductID, out.ProductState, time.Now().UTC()); err != nil {
		return out, err
	}
	if err = tx.Commit(); err != nil {
		return out, err
	}
	out.ProductState = "PUBLISHED"
	out.CanPublish = false
	return out, nil
}

// Account restriction and confirmed deletion never authorize new commercial
// work. Existing purchase reconciliation and fulfillment are not modified.
func academyCommercialIdentity(ctx context.Context, tx *sql.Tx, actor string) error {
	var id string
	if err := tx.QueryRowContext(ctx, `SELECT id::text FROM identities WHERE id=$1::uuid FOR SHARE`, actor).Scan(&id); err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return academy.ErrDenied
		}
		return err
	}
	var active bool
	err := tx.QueryRowContext(ctx, `SELECT NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`, actor).Scan(&active)
	if err != nil {
		return err
	}
	if !active {
		return academy.ErrDenied
	}
	return nil
}

// Match the existing moderator identity-lock ordering when both buyer and
// course author are involved in admitting a new payment.
func academyCommercialParties(ctx context.Context, tx *sql.Tx, buyer, author string) error {
	first, second := buyer, author
	if first > second {
		first, second = second, first
	}
	if err := academyCommercialIdentity(ctx, tx, first); err != nil {
		return err
	}
	if second != first {
		return academyCommercialIdentity(ctx, tx, second)
	}
	return nil
}

// This is read-only operator approval, not a PSP connection claim. The actual
// checkout owner independently verifies secret digest, live provider health,
// exact economics and a one-shot payment claim before any bank operation.
func academyCommercialSellerApproved(ctx context.Context, tx *sql.Tx, ownerRef string) (bool, error) {
	var id string
	err := tx.QueryRowContext(ctx, `SELECT seller.id::text FROM commerce_bank_seller_bindings seller
 JOIN payment_provider_config_versions cfg ON cfg.id=seller.provider_config_id
 JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
 WHERE seller.product_owner_ref=$1 AND seller.revoked_at IS NULL
 AND seller.credential_version_ref=cfg.credential_version_ref
 AND cfg.status='ACTIVE' AND cfg.effective_from<=now() AND ci.status='ACTIVE'
 AND ci.provider_kind='TBANK' AND ci.capability_class='PAYMENT_PROVIDER'
 AND 'RU'=ANY(cfg.jurisdiction_codes) AND 'RUB'=ANY(cfg.currencies)
 AND 'BANK_CARD'=ANY(cfg.method_codes) AND 'APGIC_PAYMENT_PROVIDER'=ANY(cfg.rail_codes)
 FOR SHARE OF seller,cfg,ci`, ownerRef).Scan(&id)
	if errors.Is(err, sql.ErrNoRows) {
		return false, nil
	}
	return err == nil, err
}
