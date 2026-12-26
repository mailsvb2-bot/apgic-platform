-- An owner-entered price breakdown is planning evidence only, not a transfer,
-- refund rule, service entitlement or settlement instruction. No defaults.
CREATE FUNCTION apgic_consultation_package_plan_valid(plan jsonb, units integer, total bigint)
RETURNS boolean LANGUAGE plpgsql IMMUTABLE AS $$
DECLARE item jsonb; amount bigint; sum_amount bigint:=0;
BEGIN
 IF plan IS NULL THEN RETURN true; END IF;
 IF jsonb_typeof(plan)<>'array' THEN RETURN false; END IF;
 IF jsonb_array_length(plan)<>units THEN RETURN false; END IF;
 FOR item IN SELECT value FROM jsonb_array_elements(plan) LOOP
  IF jsonb_typeof(item)<>'number' OR item::text !~ '^[1-9][0-9]{0,10}$' THEN RETURN false; END IF;
  amount:=item::text::bigint;
  IF amount>total-sum_amount THEN RETURN false; END IF;
  sum_amount:=sum_amount+amount;
 END LOOP;
 RETURN sum_amount=total;
END;
$$;
ALTER TABLE consultation_package_terms ADD COLUMN planned_unit_amounts_minor jsonb;
ALTER TABLE consultation_package_terms ADD CONSTRAINT consultation_package_plan_exact
 CHECK(apgic_consultation_package_plan_valid(planned_unit_amounts_minor,session_units,amount_minor));
-- Existing immutable terms trigger applies to this new field. Revision,
-- actor and idempotency remain solely owned by the existing terms writer.
