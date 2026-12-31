package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"regexp"
	"slices"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Product/offer owners remain canonical. Preparation records do not create an
// order, reserve a consultation slot, grant a service, charge or settle money.
const consultationPackageEligibilityExpression = `apgic_consultation_package_offer_eligible(t.product_id,t.specialist_offer_id)`
const consultationPackageTermPrefix = `t.id::text,t.product_id::text,p.name,t.specialist_offer_id::text,service.name,
 t.revision,t.session_units,t.validity_days,t.amount_minor,t.currency,t.created_at,`
const consultationPackageTermSuffix = `,coalesce(t.planned_unit_amounts_minor::text,'null')`
const consultationPackageTermColumns = consultationPackageTermPrefix + consultationPackageEligibilityExpression + consultationPackageTermSuffix
const consultationPackageTermJoin = ` JOIN products p ON p.id=t.product_id
 JOIN specialist_bookable_offers offer ON offer.id=t.specialist_offer_id
 JOIN products service ON service.id=offer.product_id `

func scanConsultationPackageTerms(row interface{ Scan(...any) error }) (commerce.ConsultationPackageTerms, error) {
	var t commerce.ConsultationPackageTerms
	var plan string
	err := row.Scan(&t.ID, &t.ProductID, &t.ProductName, &t.SpecialistOfferID, &t.ServiceName, &t.Revision, &t.SessionUnits, &t.ValidityDays, &t.AmountMinor, &t.Currency, &t.CreatedAt, &t.Eligible, &plan)
	if err == nil {
		err = json.Unmarshal([]byte(plan), &t.PlannedUnitAmountsMinor)
	}
	return t, err
}
func consultationPackageTx(ctx context.Context, c *Checker) (*sql.Tx, error) {
	if c == nil || c.db == nil {
		return nil, commerce.ErrConsultationPackageDenied
	}
	return c.db.BeginTx(ctx, nil)
}
func consultationPackageOwner(ctx context.Context, tx *sql.Tx, actor, org, product string) error {
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(org) || !financeUUIDPattern.MatchString(product) {
		return commerce.ErrConsultationPackageInvalid
	}
	owned, err := activeOrganizationOwner(ctx, tx, actor, org)
	if err != nil {
		return err
	}
	if !owned {
		return commerce.ErrConsultationPackageDenied
	}
	var found string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM products WHERE id=$1::uuid AND owner_type='ORGANIZATION' AND owner_id=$2::uuid FOR UPDATE`, product, org).Scan(&found)
	if errors.Is(err, sql.ErrNoRows) {
		return commerce.ErrConsultationPackageNotFound
	}
	return err
}
func validConsultationPackagePlan(plan []int64, units int, total int64) bool {
	if plan == nil {
		return true
	}
	if len(plan) != units {
		return false
	}
	var sum int64
	for _, amount := range plan {
		if amount <= 0 || amount > total-sum {
			return false
		}
		sum += amount
	}
	return sum == total
}
func validConsultationPackageTerms(input commerce.ConsultationPackageTermsInput, key string) bool {
	return financeUUIDPattern.MatchString(input.SpecialistOfferID) && input.ExpectedRevision >= 0 && input.ExpectedRevision < (1<<62) && input.SessionUnits >= 1 && input.SessionUnits <= 1000 && input.ValidityDays >= 1 && input.ValidityDays <= 365 && input.AmountMinor > 0 && input.AmountMinor <= 10000000000 && input.Currency == "RUB" && commerce.ValidConsultationPackageKey(key) && validConsultationPackagePlan(input.PlannedUnitAmountsMinor, input.SessionUnits, input.AmountMinor)
}
func (c *Checker) ConfigureConsultationPackage(ctx context.Context, actor, org, product, key string, input commerce.ConsultationPackageTermsInput) (commerce.ConsultationPackageTerms, error) {
	if !validConsultationPackageTerms(input, key) {
		return commerce.ConsultationPackageTerms{}, commerce.ErrConsultationPackageInvalid
	}
	tx, err := consultationPackageTx(ctx, c)
	if err != nil {
		return commerce.ConsultationPackageTerms{}, err
	}
	defer tx.Rollback()
	if err = consultationPackageOwner(ctx, tx, actor, org, product); err != nil {
		return commerce.ConsultationPackageTerms{}, err
	}
	saved, err := scanConsultationPackageTerms(tx.QueryRowContext(ctx, `SELECT `+consultationPackageTermColumns+` FROM consultation_package_terms t `+consultationPackageTermJoin+` WHERE t.product_id=$1::uuid AND t.configured_by=$2::uuid AND t.idempotency_key=$3`, product, actor, key))
	if err == nil {
		if saved.SpecialistOfferID != input.SpecialistOfferID || saved.Revision != input.ExpectedRevision+1 || saved.SessionUnits != input.SessionUnits || saved.ValidityDays != input.ValidityDays || saved.AmountMinor != input.AmountMinor || saved.Currency != input.Currency || !slices.Equal(saved.PlannedUnitAmountsMinor, input.PlannedUnitAmountsMinor) {
			return commerce.ConsultationPackageTerms{}, commerce.ErrConsultationPackageConflict
		}
		return saved, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return commerce.ConsultationPackageTerms{}, err
	}
	var revision int64
	var eligible bool
	err = tx.QueryRowContext(ctx, `SELECT coalesce((SELECT max(revision) FROM consultation_package_terms WHERE product_id=$1::uuid),0),apgic_consultation_package_offer_eligible($1::uuid,$2::uuid)`, product, input.SpecialistOfferID).Scan(&revision, &eligible)
	if err != nil {
		return commerce.ConsultationPackageTerms{}, err
	}
	if !eligible || revision != input.ExpectedRevision {
		return commerce.ConsultationPackageTerms{}, commerce.ErrConsultationPackageConflict
	}
	id, err := persistentid.New()
	if err != nil {
		return commerce.ConsultationPackageTerms{}, err
	}
	var planned any
	if input.PlannedUnitAmountsMinor != nil {
		encoded, e := json.Marshal(input.PlannedUnitAmountsMinor)
		if e != nil {
			return commerce.ConsultationPackageTerms{}, e
		}
		planned = string(encoded)
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO consultation_package_terms(id,product_id,specialist_offer_id,revision,session_units,validity_days,amount_minor,currency,configured_by,idempotency_key,planned_unit_amounts_minor) VALUES($1::uuid,$2::uuid,$3::uuid,$4,$5,$6,$7,$8,$9::uuid,$10,$11::jsonb)`, id, product, input.SpecialistOfferID, revision+1, input.SessionUnits, input.ValidityDays, input.AmountMinor, input.Currency, actor, key, planned)
	if err != nil {
		return commerce.ConsultationPackageTerms{}, err
	}
	saved, err = scanConsultationPackageTerms(tx.QueryRowContext(ctx, `SELECT `+consultationPackageTermColumns+` FROM consultation_package_terms t `+consultationPackageTermJoin+` WHERE t.id=$1::uuid`, id))
	if err != nil {
		return commerce.ConsultationPackageTerms{}, err
	}
	return saved, tx.Commit()
}

var consultationPackageOffersRevision = regexp.MustCompile(`^[a-f0-9]{64}$`)

func (c *Checker) ReadConsultationPackageConfiguration(ctx context.Context, actor, org, product, cursor, revision string) (commerce.ConsultationPackageConfiguration, error) {
	out := commerce.ConsultationPackageConfiguration{IdentityID: actor, ProductID: product, EligibleOffers: []commerce.ConsultationPackageOffer{}, CheckoutState: commerce.ConsultationPackageCheckoutBlocked}
	if (cursor == "") != (revision == "") || (cursor != "" && (!financeUUIDPattern.MatchString(cursor) || !consultationPackageOffersRevision.MatchString(revision))) {
		return out, commerce.ErrConsultationPackageInvalid
	}
	if c == nil || c.db == nil {
		return out, commerce.ErrConsultationPackageDenied
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = consultationPackageOwner(ctx, tx, actor, org, product); err != nil {
		return out, err
	}
	t, err := scanConsultationPackageTerms(tx.QueryRowContext(ctx, `SELECT `+consultationPackageTermColumns+` FROM consultation_package_terms t `+consultationPackageTermJoin+` WHERE t.product_id=$1::uuid ORDER BY t.revision DESC LIMIT 1`, product))
	var termID, configuredID string
	if err == nil {
		out.Terms = &t
		termID = t.ID
		configuredID = t.SpecialistOfferID
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	// The same eligible projection determines the revision, continuation,
	// bounded page and exact configured selection; a revoked or renamed
	// offer invalidates old cursors rather than silently skipping entries.
	const query = `WITH eligible AS MATERIALIZED (
		SELECT o.id,p.name AS service_name,o.topic_id FROM specialist_bookable_offers o
		JOIN products p ON p.id=o.product_id WHERE p.owner_type='ORGANIZATION' AND p.owner_id=$1::uuid
		AND apgic_consultation_package_offer_eligible($2::uuid,o.id)
	), page AS (
		SELECT * FROM eligible WHERE nullif($6,'')::uuid IS NULL OR id>nullif($6,'')::uuid ORDER BY id LIMIT 51
	)
	SELECT encode(sha256(convert_to(jsonb_build_array($1::text,$2::text,$3::text,$4::text,
		coalesce((SELECT jsonb_agg(jsonb_build_array(id,service_name,topic_id) ORDER BY id) FROM eligible),'[]'::jsonb))::text,'UTF8')),'hex'),
		(nullif($6,'')::uuid IS NULL OR EXISTS (SELECT 1 FROM eligible WHERE id=nullif($6,'')::uuid)),
		coalesce((SELECT jsonb_agg(to_jsonb(page) ORDER BY id) FROM page),'[]'::jsonb)::text,
		coalesce((SELECT to_jsonb(e) FROM eligible e WHERE id=nullif($5,'')::uuid),'null'::jsonb)::text`
	var anchor bool
	var page, selected string
	err = tx.QueryRowContext(ctx, query, org, product, actor, termID, configuredID, cursor).Scan(&out.OffersRevision, &anchor, &page, &selected)
	if err != nil {
		return out, err
	}
	if !anchor || (revision != "" && revision != out.OffersRevision) {
		return out, commerce.ErrConsultationPackageConflict
	}
	if err = json.Unmarshal([]byte(page), &out.EligibleOffers); err != nil {
		return out, err
	}
	if err = json.Unmarshal([]byte(selected), &out.ConfiguredOffer); err != nil {
		return out, err
	}
	if len(out.EligibleOffers) > 50 {
		out.EligibleOffers = out.EligibleOffers[:50]
		out.NextOfferCursor = out.EligibleOffers[49].ID
	}
	return out, tx.Commit()
}

const consultationPackagePrepStatePrefix = `q.id::text,q.buyer_identity_id::text,
 CASE WHEN q.state<>'PREPARED' THEN q.state WHEN q.expires_at<=clock_timestamp() THEN 'EXPIRED'
 WHEN EXISTS(SELECT 1 FROM consultation_package_terms n WHERE n.product_id=t.product_id AND n.revision>t.revision) THEN 'STALE_TERMS'`
const consultationPackagePrepColumns = consultationPackagePrepStatePrefix + ` WHEN NOT ` + consultationPackageEligibilityExpression + ` THEN 'BLOCKED' ELSE q.state END,q.expires_at,` + consultationPackageTermColumns
const consultationPackagePrepJoin = ` FROM consultation_package_preparations q JOIN consultation_package_terms t ON t.id=q.terms_id ` + consultationPackageTermJoin

func scanConsultationPackagePrep(row interface{ Scan(...any) error }) (commerce.ConsultationPackagePreparation, error) {
	out := commerce.ConsultationPackagePreparation{CheckoutState: commerce.ConsultationPackageCheckoutBlocked}
	t := &out.Terms
	var plan string
	err := row.Scan(&out.ID, &out.BuyerIdentityID, &out.State, &out.ExpiresAt, &t.ID, &t.ProductID, &t.ProductName, &t.SpecialistOfferID, &t.ServiceName, &t.Revision, &t.SessionUnits, &t.ValidityDays, &t.AmountMinor, &t.Currency, &t.CreatedAt, &t.Eligible, &plan)
	if err == nil {
		err = json.Unmarshal([]byte(plan), &t.PlannedUnitAmountsMinor)
	}
	return out, err
}
func consultationPackageBuyer(ctx context.Context, tx *sql.Tx, actor string) error {
	if !financeUUIDPattern.MatchString(actor) {
		return commerce.ErrConsultationPackageInvalid
	}
	var eligible bool
	err := tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM identities WHERE id=$1::uuid) AND NOT apgic_account_restricted($1::uuid) AND NOT EXISTS(SELECT 1 FROM delete_account_requests d WHERE d.identity_id=$1::uuid AND d.state<>'REQUESTED')`, actor).Scan(&eligible)
	if err != nil {
		return err
	}
	if !eligible {
		return commerce.ErrConsultationPackageDenied
	}
	return nil
}

func (c *Checker) PrepareConsultationPackage(ctx context.Context, actor, product, terms, key string) (commerce.ConsultationPackagePreparation, error) {
	empty := commerce.ConsultationPackagePreparation{}
	if !financeUUIDPattern.MatchString(product) || !financeUUIDPattern.MatchString(terms) || !commerce.ValidConsultationPackageKey(key) {
		return empty, commerce.ErrConsultationPackageInvalid
	}
	tx, err := consultationPackageTx(ctx, c)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if err = consultationPackageBuyer(ctx, tx, actor); err != nil {
		return empty, err
	}
	var scope bool
	err = tx.QueryRowContext(ctx, `SELECT apgic_lock_product_scope($1::uuid)`, product).Scan(&scope)
	if err != nil {
		return empty, err
	}
	var locked string
	err = tx.QueryRowContext(ctx, `SELECT id::text FROM products WHERE id=$1::uuid FOR UPDATE`, product).Scan(&locked)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, commerce.ErrConsultationPackageNotFound
	}
	if err != nil {
		return empty, err
	}
	saved, err := scanConsultationPackagePrep(tx.QueryRowContext(ctx, `SELECT `+consultationPackagePrepColumns+consultationPackagePrepJoin+` WHERE q.buyer_identity_id=$1::uuid AND q.product_id=$2::uuid AND q.idempotency_key=$3`, actor, product, key))
	if err == nil {
		if saved.Terms.ID != terms {
			return empty, commerce.ErrConsultationPackageConflict
		}
		return saved, tx.Commit()
	}
	if !errors.Is(err, sql.ErrNoRows) {
		return empty, err
	}
	if !scope {
		return empty, commerce.ErrConsultationPackageConflict
	}
	var eligible bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM consultation_package_terms t JOIN specialist_bookable_offers o ON o.id=t.specialist_offer_id WHERE t.id=$1::uuid AND t.product_id=$2::uuid AND o.specialist_identity_id<>$3::uuid AND NOT EXISTS(SELECT 1 FROM consultation_package_terms n WHERE n.product_id=t.product_id AND n.revision>t.revision) AND apgic_consultation_package_offer_eligible(t.product_id,t.specialist_offer_id))`, terms, product, actor).Scan(&eligible)
	if err != nil {
		return empty, err
	}
	if !eligible {
		return empty, commerce.ErrConsultationPackageConflict
	}
	if _, err = tx.ExecContext(ctx, `UPDATE consultation_package_preparations SET state='EXPIRED' WHERE product_id=$1::uuid AND buyer_identity_id=$2::uuid AND state='PREPARED' AND expires_at<=clock_timestamp()`, product, actor); err != nil {
		return empty, err
	}
	var active bool
	err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM consultation_package_preparations WHERE product_id=$1::uuid AND buyer_identity_id=$2::uuid AND state='PREPARED')`, product, actor).Scan(&active)
	if err != nil {
		return empty, err
	}
	if active {
		return empty, commerce.ErrConsultationPackageConflict
	}
	id, err := persistentid.New()
	if err != nil {
		return empty, err
	}
	_, err = tx.ExecContext(ctx, `INSERT INTO consultation_package_preparations(id,terms_id,product_id,buyer_identity_id,idempotency_key,state,created_at,expires_at,updated_at) VALUES($1::uuid,$2::uuid,$3::uuid,$4::uuid,$5,'PREPARED',clock_timestamp(),clock_timestamp()+interval '10 minutes',clock_timestamp())`, id, terms, product, actor, key)
	if err != nil {
		return empty, err
	}
	saved, err = scanConsultationPackagePrep(tx.QueryRowContext(ctx, `SELECT `+consultationPackagePrepColumns+consultationPackagePrepJoin+` WHERE q.id=$1::uuid`, id))
	if err != nil {
		return empty, err
	}
	return saved, tx.Commit()
}
func (c *Checker) CancelConsultationPackagePreparation(ctx context.Context, actor, id string) (commerce.ConsultationPackagePreparation, error) {
	empty := commerce.ConsultationPackagePreparation{}
	if !financeUUIDPattern.MatchString(id) {
		return empty, commerce.ErrConsultationPackageInvalid
	}
	tx, err := consultationPackageTx(ctx, c)
	if err != nil {
		return empty, err
	}
	defer tx.Rollback()
	if err = consultationPackageBuyer(ctx, tx, actor); err != nil {
		return empty, err
	}
	var product string
	err = tx.QueryRowContext(ctx, `SELECT product_id::text FROM consultation_package_preparations WHERE id=$1::uuid AND buyer_identity_id=$2::uuid`, id, actor).Scan(&product)
	if errors.Is(err, sql.ErrNoRows) {
		return empty, commerce.ErrConsultationPackageNotFound
	}
	if err != nil {
		return empty, err
	}
	if _, err = tx.ExecContext(ctx, `SELECT id FROM products WHERE id=$1::uuid FOR UPDATE`, product); err != nil {
		return empty, err
	}
	if _, err = tx.ExecContext(ctx, `UPDATE consultation_package_preparations SET state=CASE WHEN expires_at<=clock_timestamp() THEN 'EXPIRED' ELSE 'CANCELLED' END WHERE id=$1::uuid AND buyer_identity_id=$2::uuid AND state='PREPARED'`, id, actor); err != nil {
		return empty, err
	}
	saved, err := scanConsultationPackagePrep(tx.QueryRowContext(ctx, `SELECT `+consultationPackagePrepColumns+consultationPackagePrepJoin+` WHERE q.id=$1::uuid AND q.buyer_identity_id=$2::uuid`, id, actor))
	if err != nil {
		return empty, err
	}
	return saved, tx.Commit()
}
