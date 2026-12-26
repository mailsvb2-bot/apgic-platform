package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"errors"
	"slices"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
)

// Product/offer owners remain canonical. Preparation records do not create an
// order, reserve a consultation slot, grant a service, charge or settle money.
const consultationPackageTermColumns = `t.id::text,t.product_id::text,p.name,t.specialist_offer_id::text,service.name,
 t.revision,t.session_units,t.validity_days,t.amount_minor,t.currency,t.created_at,
 apgic_consultation_package_offer_eligible(t.product_id,t.specialist_offer_id),coalesce(t.planned_unit_amounts_minor::text,'null')`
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
func (c *Checker) ReadConsultationPackageConfiguration(ctx context.Context, actor, org, product string) (commerce.ConsultationPackageConfiguration, error) {
	out := commerce.ConsultationPackageConfiguration{IdentityID: actor, ProductID: product, EligibleOffers: []commerce.ConsultationPackageOffer{}, CheckoutState: commerce.ConsultationPackageCheckoutBlocked}
	tx, err := consultationPackageTx(ctx, c)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = consultationPackageOwner(ctx, tx, actor, org, product); err != nil {
		return out, err
	}
	t, err := scanConsultationPackageTerms(tx.QueryRowContext(ctx, `SELECT `+consultationPackageTermColumns+` FROM consultation_package_terms t `+consultationPackageTermJoin+` WHERE t.product_id=$1::uuid ORDER BY t.revision DESC LIMIT 1`, product))
	if err == nil {
		out.Terms = &t
	} else if !errors.Is(err, sql.ErrNoRows) {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT o.id::text,p.name,o.topic_id FROM specialist_bookable_offers o JOIN products p ON p.id=o.product_id WHERE p.owner_type='ORGANIZATION' AND p.owner_id=$1::uuid AND apgic_consultation_package_offer_eligible($2::uuid,o.id) ORDER BY o.id LIMIT 50`, org, product)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		var v commerce.ConsultationPackageOffer
		if err = rows.Scan(&v.ID, &v.ServiceName, &v.TopicID); err != nil {
			return out, err
		}
		out.EligibleOffers = append(out.EligibleOffers, v)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	return out, tx.Commit()
}

const consultationPackagePrepColumns = `q.id::text,q.buyer_identity_id::text,
 CASE WHEN q.state<>'PREPARED' THEN q.state WHEN q.expires_at<=clock_timestamp() THEN 'EXPIRED'
 WHEN EXISTS(SELECT 1 FROM consultation_package_terms n WHERE n.product_id=t.product_id AND n.revision>t.revision) THEN 'STALE_TERMS'
 WHEN NOT apgic_consultation_package_offer_eligible(t.product_id,t.specialist_offer_id) THEN 'BLOCKED' ELSE q.state END,q.expires_at,` + consultationPackageTermColumns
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
func (c *Checker) ReadConsultationPackages(ctx context.Context, actor string) (commerce.ConsultationPackageView, error) {
	out := commerce.ConsultationPackageView{IdentityID: actor, CheckoutState: commerce.ConsultationPackageCheckoutBlocked, Offers: []commerce.ConsultationPackageTerms{}, Preparations: []commerce.ConsultationPackagePreparation{}}
	tx, err := consultationPackageTx(ctx, c)
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = consultationPackageBuyer(ctx, tx, actor); err != nil {
		return out, err
	}
	rows, err := tx.QueryContext(ctx, `SELECT `+consultationPackageTermColumns+` FROM consultation_package_terms t `+consultationPackageTermJoin+` WHERE offer.specialist_identity_id<>$1::uuid AND NOT EXISTS(SELECT 1 FROM consultation_package_terms newer WHERE newer.product_id=t.product_id AND newer.revision>t.revision) AND apgic_consultation_package_offer_eligible(t.product_id,t.specialist_offer_id) ORDER BY t.created_at DESC,t.id LIMIT 50`, actor)
	if err != nil {
		return out, err
	}
	for rows.Next() {
		v, e := scanConsultationPackageTerms(rows)
		if e != nil {
			rows.Close()
			return out, e
		}
		out.Offers = append(out.Offers, v)
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return out, err
	}
	rows, err = tx.QueryContext(ctx, `SELECT `+consultationPackagePrepColumns+consultationPackagePrepJoin+` WHERE q.buyer_identity_id=$1::uuid ORDER BY q.created_at DESC,q.id LIMIT 50`, actor)
	if err != nil {
		return out, err
	}
	defer rows.Close()
	for rows.Next() {
		v, e := scanConsultationPackagePrep(rows)
		if e != nil {
			return out, e
		}
		out.Preparations = append(out.Preparations, v)
	}
	if err = rows.Err(); err != nil {
		return out, err
	}
	rows.Close()
	return out, tx.Commit()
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
