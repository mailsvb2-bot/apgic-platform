package runtimepostgres

import (
	"context"
	"database/sql"
	"encoding/json"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/commerce"
)

// Package availability is an observation in a single read-only snapshot, not
// permission to purchase. Both canonical predicate parts are evaluated against
// current persisted owners; only the expensive repeated qualification work is
// eliminated within this request. Mutations still invoke the full SQL owner.
type packageEligibilityPair struct {
	ProductID string `json:"product_id"`
	OfferID   string `json:"offer_id"`
}
type packageReadEligibility struct {
	live   map[string]bool
	scopes map[packageEligibilityPair]bool
}

func (e *packageReadEligibility) observe(ctx context.Context, tx *sql.Tx, terms []*commerce.ConsultationPackageTerms) error {
	offers := make([]string, 0, len(terms))
	seen := map[string]bool{}
	for _, t := range terms {
		if _, known := e.live[t.SpecialistOfferID]; !known && !seen[t.SpecialistOfferID] {
			seen[t.SpecialistOfferID] = true
			offers = append(offers, t.SpecialistOfferID)
		}
	}
	if len(offers) > 0 {
		raw, err := json.Marshal(offers)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT value,apgic_live_offer_valid(value::uuid) FROM jsonb_array_elements_text($1::jsonb)`, string(raw))
		if err != nil {
			return err
		}
		for rows.Next() {
			var id string
			var valid bool
			if err = rows.Scan(&id, &valid); err != nil {
				rows.Close()
				return err
			}
			e.live[id] = valid
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	pairs := make([]packageEligibilityPair, 0, len(terms))
	seenPairs := map[packageEligibilityPair]bool{}
	for _, t := range terms {
		pair := packageEligibilityPair{t.ProductID, t.SpecialistOfferID}
		if _, known := e.scopes[pair]; !known && !seenPairs[pair] && e.live[pair.OfferID] {
			seenPairs[pair] = true
			pairs = append(pairs, pair)
		}
	}
	if len(pairs) > 0 {
		raw, err := json.Marshal(pairs)
		if err != nil {
			return err
		}
		rows, err := tx.QueryContext(ctx, `SELECT product_id,offer_id,apgic_consultation_package_offer_scope_eligible(product_id::uuid,offer_id::uuid) FROM jsonb_to_recordset($1::jsonb) AS pairs(product_id text,offer_id text)`, string(raw))
		if err != nil {
			return err
		}
		for rows.Next() {
			var pair packageEligibilityPair
			var valid bool
			if err = rows.Scan(&pair.ProductID, &pair.OfferID, &valid); err != nil {
				rows.Close()
				return err
			}
			e.scopes[pair] = valid
		}
		err = rows.Err()
		rows.Close()
		if err != nil {
			return err
		}
	}
	for _, t := range terms {
		pair := packageEligibilityPair{t.ProductID, t.SpecialistOfferID}
		t.Eligible = e.live[pair.OfferID] && e.scopes[pair]
	}
	return nil
}

// Read immutable keysets in the current signed account's snapshot. A separate
// current preparation projection for each visible offer prevents older active
// preparations disappearing behind the bounded history page.
func (c *Checker) ReadConsultationPackages(ctx context.Context, actor, offerAfter, prepAfter string) (commerce.ConsultationPackageView, error) {
	out := commerce.ConsultationPackageView{IdentityID: actor, CheckoutState: commerce.ConsultationPackageCheckoutBlocked, Offers: []commerce.ConsultationPackageTerms{}, Preparations: []commerce.ConsultationPackagePreparation{}, CurrentPreparations: []commerce.ConsultationPackagePreparation{}}
	if (offerAfter != "" && !financeUUIDPattern.MatchString(offerAfter)) || (prepAfter != "" && !financeUUIDPattern.MatchString(prepAfter)) {
		return out, commerce.ErrConsultationPackageInvalid
	}
	if c == nil || c.db == nil {
		return out, commerce.ErrConsultationPackageDenied
	}
	tx, err := c.db.BeginTx(ctx, &sql.TxOptions{Isolation: sql.LevelRepeatableRead, ReadOnly: true})
	if err != nil {
		return out, err
	}
	defer tx.Rollback()
	if err = consultationPackageBuyer(ctx, tx, actor); err != nil {
		return out, err
	}
	eligibility := packageReadEligibility{live: map[string]bool{}, scopes: map[packageEligibilityPair]bool{}}
	if offerAfter != "" {
		var cursor commerce.ConsultationPackageTerms
		err = tx.QueryRowContext(ctx, `SELECT t.product_id::text,t.specialist_offer_id::text FROM consultation_package_terms t JOIN specialist_bookable_offers o ON o.id=t.specialist_offer_id WHERE t.id=$2::uuid AND o.specialist_identity_id<>$1::uuid`, actor, offerAfter).Scan(&cursor.ProductID, &cursor.SpecialistOfferID)
		if err == sql.ErrNoRows {
			return out, commerce.ErrConsultationPackageNotFound
		}
		if err != nil {
			return out, err
		}
		if err = eligibility.observe(ctx, tx, []*commerce.ConsultationPackageTerms{&cursor}); err != nil {
			return out, err
		}
		if !cursor.Eligible {
			return out, commerce.ErrConsultationPackageNotFound
		}
	}
	if prepAfter != "" {
		var allowed bool
		if err = tx.QueryRowContext(ctx, `SELECT EXISTS(SELECT 1 FROM consultation_package_preparations q WHERE q.id=$2::uuid AND q.buyer_identity_id=$1::uuid)`, actor, prepAfter).Scan(&allowed); err != nil {
			return out, err
		}
		if !allowed {
			return out, commerce.ErrConsultationPackageNotFound
		}
	}
	const readTermColumns = consultationPackageTermPrefix + `false` + consultationPackageTermSuffix
	// Scan only bounded raw pages until 51 eligible offers are known. Eligibility
	// is populated once per distinct service/pair; never return a raw cursor as a
	// usable offer or lose valid offers after a run of ineligible terms.
	anchor := offerAfter
	for len(out.Offers) < 51 {
		rows, e := tx.QueryContext(ctx, `SELECT `+readTermColumns+` FROM consultation_package_terms t `+consultationPackageTermJoin+` WHERE offer.specialist_identity_id<>$1::uuid AND NOT EXISTS(SELECT 1 FROM consultation_package_terms newer WHERE newer.product_id=t.product_id AND newer.revision>t.revision) AND (NULLIF($2,'') IS NULL OR (t.created_at,t.id)<(SELECT a.created_at,a.id FROM consultation_package_terms a WHERE a.id=NULLIF($2,'')::uuid)) ORDER BY t.created_at DESC,t.id DESC LIMIT 51`, actor, anchor)
		if e != nil {
			return out, e
		}
		batch := make([]commerce.ConsultationPackageTerms, 0, 51)
		for rows.Next() {
			t, e := scanConsultationPackageTerms(rows)
			if e != nil {
				rows.Close()
				return out, e
			}
			batch = append(batch, t)
		}
		e = rows.Err()
		rows.Close()
		if e != nil {
			return out, e
		}
		if len(batch) == 0 {
			break
		}
		refs := make([]*commerce.ConsultationPackageTerms, 0, len(batch))
		for i := range batch {
			refs = append(refs, &batch[i])
		}
		if e = eligibility.observe(ctx, tx, refs); e != nil {
			return out, e
		}
		for _, t := range batch {
			if t.Eligible {
				out.Offers = append(out.Offers, t)
				if len(out.Offers) == 51 {
					break
				}
			}
		}
		anchor = batch[len(batch)-1].ID
		if len(batch) < 51 {
			break
		}
	}
	if len(out.Offers) > 50 {
		out.NextOfferCursor = out.Offers[49].ID
		out.Offers = out.Offers[:50]
	}
	// Keep state precedence (terminal, expiry, stale terms, blocked offer) and
	// evaluate time in the single observation snapshot.
	columns := strings.ReplaceAll(consultationPackagePrepStatePrefix, "clock_timestamp()", "transaction_timestamp()") + ` ELSE q.state END,q.expires_at,` + readTermColumns
	readPreps := func(query string, arg any, target *[]commerce.ConsultationPackagePreparation) error {
		rows, e := tx.QueryContext(ctx, `SELECT `+columns+consultationPackagePrepJoin+query, actor, arg)
		if e != nil {
			return e
		}
		defer rows.Close()
		for rows.Next() {
			v, e := scanConsultationPackagePrep(rows)
			if e != nil {
				return e
			}
			*target = append(*target, v)
		}
		return rows.Err()
	}
	if err = readPreps(` WHERE q.buyer_identity_id=$1::uuid AND (NULLIF($2,'') IS NULL OR (q.created_at,q.id)<(SELECT a.created_at,a.id FROM consultation_package_preparations a WHERE a.id=NULLIF($2,'')::uuid AND a.buyer_identity_id=$1::uuid)) ORDER BY q.created_at DESC,q.id DESC LIMIT 51`, prepAfter, &out.Preparations); err != nil {
		return out, err
	}
	if len(out.Preparations) > 50 {
		out.NextPreparationCursor = out.Preparations[49].ID
		out.Preparations = out.Preparations[:50]
	}
	products := make([]string, 0, len(out.Offers))
	for _, offer := range out.Offers {
		products = append(products, offer.ProductID)
	}
	encoded, err := json.Marshal(products)
	if err != nil {
		return out, err
	}
	if err = readPreps(` WHERE q.buyer_identity_id=$1::uuid AND q.product_id IN(SELECT value::uuid FROM jsonb_array_elements_text($2::jsonb)) AND q.state='PREPARED' AND q.expires_at>transaction_timestamp() ORDER BY q.created_at DESC,q.id DESC`, string(encoded), &out.CurrentPreparations); err != nil {
		return out, err
	}
	refs := make([]*commerce.ConsultationPackageTerms, 0, len(out.Preparations)+len(out.CurrentPreparations))
	for i := range out.Preparations {
		refs = append(refs, &out.Preparations[i].Terms)
	}
	for i := range out.CurrentPreparations {
		refs = append(refs, &out.CurrentPreparations[i].Terms)
	}
	if err = eligibility.observe(ctx, tx, refs); err != nil {
		return out, err
	}
	for _, items := range [][]commerce.ConsultationPackagePreparation{out.Preparations, out.CurrentPreparations} {
		for i := range items {
			if items[i].State == "PREPARED" && !items[i].Terms.Eligible {
				items[i].State = "BLOCKED"
			}
		}
	}
	return out, tx.Commit()
}
