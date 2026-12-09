-- Private bounded qualification attachments, never public media or financial evidence.
CREATE TABLE specialist_evidence_documents (
 evidence_id uuid PRIMARY KEY REFERENCES specialist_evidence(id) ON DELETE CASCADE,
 media_type text NOT NULL CHECK (media_type IN ('application/pdf','image/jpeg','image/png')),
 payload bytea NOT NULL CHECK (octet_length(payload) BETWEEN 1 AND 5242880)
);
REVOKE ALL ON specialist_evidence_documents FROM PUBLIC;
