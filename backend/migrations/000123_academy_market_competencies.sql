-- An independently approved curriculum mapping, not a qualification grant.
CREATE TABLE academy_market_competencies (
  version_id uuid NOT NULL REFERENCES academy_course_versions(id),
  topic_id text NOT NULL CHECK (topic_id IN ('anxiety','sleep','relationships','career')),
  approval_ref text NOT NULL CHECK (btrim(approval_ref)<>''),
  approved_at timestamptz NOT NULL DEFAULT now(),
  revoked_at timestamptz CHECK (revoked_at>=approved_at),
  PRIMARY KEY(version_id,topic_id)
);
REVOKE ALL ON academy_market_competencies FROM PUBLIC;
