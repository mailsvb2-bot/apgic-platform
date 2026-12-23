-- An authenticated capture may identify a bank-owned safe deal.
-- No balance, recipient allocation or payout authority is created here.
CREATE TABLE bank_deal_bindings (
 payment_attempt_id uuid PRIMARY KEY REFERENCES payment_attempts(id),
 provider_config_id uuid NOT NULL REFERENCES payment_provider_config_versions(id),
 deal_id text NOT NULL CHECK (deal_id ~ '^[0-9]{1,32}$' AND deal_id !~ '^0+$'),
 observed_at timestamptz NOT NULL DEFAULT clock_timestamp()
);
CREATE FUNCTION apgic_bank_deal_binding_guard() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF TG_OP <> 'INSERT' THEN RAISE EXCEPTION 'bank deal binding is immutable'; END IF;
 IF NOT EXISTS (
  SELECT 1 FROM payment_attempts p
  JOIN payment_routing_decisions r ON r.id=p.routing_decision_id
  JOIN payment_provider_config_versions cfg ON cfg.id=r.provider_config_id
  JOIN connector_instances ci ON ci.id=cfg.provider_instance_id
  WHERE p.id=NEW.payment_attempt_id AND cfg.id=NEW.provider_config_id
  AND ci.provider_kind='TBANK' AND p.state IN ('SENT','PENDING','AMBIGUOUS','SUCCEEDED')
  AND p.provider_reference LIKE 'tbank/%'
 ) THEN RAISE EXCEPTION 'bank deal binding requires original bank attempt'; END IF;
 RETURN NEW;
END;
$$;
CREATE TRIGGER bank_deal_binding_guard BEFORE INSERT OR UPDATE OR DELETE ON bank_deal_bindings
 FOR EACH ROW EXECUTE FUNCTION apgic_bank_deal_binding_guard();
REVOKE ALL ON bank_deal_bindings FROM PUBLIC;
