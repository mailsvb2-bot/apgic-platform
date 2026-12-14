-- The original table is already product-owner scoped, not course scoped.
-- Rename the canonical relation in place; preserve rows, indexes, triggers,
-- foreign keys and grants. Historical operator scripts retain a writable
-- compatibility view over the same relation, not a second store.
ALTER TABLE academy_bank_seller_bindings RENAME TO commerce_bank_seller_bindings;
CREATE VIEW academy_bank_seller_bindings WITH (security_invoker=true) AS
 SELECT * FROM commerce_bank_seller_bindings;
REVOKE ALL ON academy_bank_seller_bindings FROM PUBLIC;
