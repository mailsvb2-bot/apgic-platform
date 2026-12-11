-- Existing policies remain unbound until an operator approves explicit scope.
ALTER TABLE market_cell_production_policies ADD COLUMN source_scope jsonb;
ALTER TABLE market_cell_production_policies ADD CONSTRAINT market_cell_source_scope_check
 CHECK (source_scope IS NULL OR (
   jsonb_typeof(source_scope)='object'
   AND source_scope = jsonb_build_object(
     'jurisdiction','RU','format','ONLINE','age_group','ADULT',
     'language','ru','time_window','ALL','topic',source_scope->>'topic')
   AND (source_scope->>'topic') IN ('anxiety','sleep','relationships','career')
 ) IS TRUE);
