package runtimepostgres

import (
	"context"
	"database/sql"
	"errors"
	"strings"

	"github.com/mailsvb2-bot/apgic-platform/backend/internal/persistentid"
	"github.com/mailsvb2-bot/apgic-platform/backend/internal/specialist"
)

// Existing immutable Offer ID is the receipt. No new owner or monetary record.
func specialistOfferCommandID(actor, key string) (string, error) {
	if key == "" {
		return persistentid.New()
	}
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(key) {
		return "", specialist.ErrOfferInvalid
	}
	return persistentid.FromRef("specialist/offer-confirmed-owner/"+strings.ToLower(actor), strings.ToLower(key))
}

const specialistOfferReceiptSQL = `SELECT id::text,product_id::text,topic_id,price_minor,currency,state
 FROM specialist_bookable_offers WHERE specialist_identity_id=$1::uuid
 AND NOT apgic_account_restricted($1::uuid)
 AND NOT EXISTS(SELECT 1 FROM delete_account_requests WHERE identity_id=$1::uuid AND state<>'REQUESTED')`

func scanSpecialistOffer(row interface{ Scan(...any) error }) (specialist.BookableOffer, error) {
	var item specialist.BookableOffer
	e := row.Scan(&item.ID, &item.ProductID, &item.TopicID, &item.PriceMinor, &item.Currency, &item.State)
	return item, e
}
func (c *Checker) ReadBookableOfferRequest(actor, key string) (specialist.BookableOffer, error) {
	if key == "" {
		return specialist.BookableOffer{}, specialist.ErrOfferInvalid
	}
	id, e := specialistOfferCommandID(actor, key)
	if e != nil {
		return specialist.BookableOffer{}, e
	}
	return c.ReadBookableOffer(actor, id)
}
func (c *Checker) ReadBookableOffer(actor, id string) (specialist.BookableOffer, error) {
	if !financeUUIDPattern.MatchString(actor) || !financeUUIDPattern.MatchString(id) {
		return specialist.BookableOffer{}, specialist.ErrOfferInvalid
	}
	if c == nil || c.db == nil {
		return specialist.BookableOffer{}, errors.New("PostgreSQL unavailable")
	}
	ctx, cancel := context.WithTimeout(context.Background(), specialistWriteTimeout)
	defer cancel()
	item, e := scanSpecialistOffer(c.db.QueryRowContext(ctx, specialistOfferReceiptSQL+" AND id=$2::uuid", actor, id))
	if errors.Is(e, sql.ErrNoRows) {
		e = specialist.ErrOfferReceiptNotFound
	}
	return item, e
}
