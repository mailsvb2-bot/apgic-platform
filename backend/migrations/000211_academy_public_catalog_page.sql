-- Additive read-side keyset support for the existing public Academy owner.
-- The partial index does not grant visibility; Commerce access terms, scope,
-- author restrictions, and the published version remain the read predicate.
CREATE INDEX academy_public_catalog_page_idx ON academy_courses(title,id) WHERE state='PUBLISHED';
