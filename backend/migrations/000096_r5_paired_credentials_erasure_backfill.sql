-- Existing local erasure receipts and terminal revocations authorize only
-- credential cleanup, not new deletion requests or rewritten evidence.
DELETE FROM account_device_pairings p
WHERE EXISTS (SELECT 1 FROM deletion_revoked_identities d WHERE d.identity_id=p.identity_id)
   OR EXISTS (SELECT 1 FROM delete_account_requests r
              JOIN deletion_local_erasure_receipts e ON e.request_id=r.id
              WHERE r.identity_id=p.identity_id);

UPDATE account_paired_sessions s SET revoked_at=now()
WHERE s.revoked_at IS NULL AND (
  EXISTS (SELECT 1 FROM deletion_revoked_identities d WHERE d.identity_id=s.identity_id)
  OR EXISTS (SELECT 1 FROM delete_account_requests r
             JOIN deletion_local_erasure_receipts e ON e.request_id=r.id
             WHERE r.identity_id=s.identity_id)
);
