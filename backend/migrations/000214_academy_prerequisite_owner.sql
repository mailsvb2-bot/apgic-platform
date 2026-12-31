-- Protect the existing educational relationship; no historical rows or
-- learner entitlements are rewritten. The canonical version lock is also
-- held by publication and other draft-content owners.
CREATE FUNCTION academy_prerequisite_draft_guard() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE target uuid; target_state text; target_course uuid; target_author uuid;
        prior_state text; prior_course uuid; prior_author uuid;
        target_kind text; target_owner uuid; target_direction uuid; prior_kind text; prior_owner uuid; prior_direction uuid;
BEGIN
 IF TG_OP='UPDATE' THEN RAISE EXCEPTION 'academy prerequisite relationship cannot be moved'; END IF;
 IF TG_OP='DELETE' THEN target:=OLD.version_id; ELSE target:=NEW.version_id; END IF;
 SELECT v.state,v.course_id,c.author_id,p.owner_type,p.owner_id,p.organization_direction_id INTO target_state,target_course,target_author,target_kind,target_owner,target_direction
 FROM academy_course_versions v JOIN academy_courses c ON c.id=v.course_id JOIN products p ON p.id=c.product_id
 WHERE v.id=target FOR UPDATE OF v;
 IF target_state IS DISTINCT FROM 'DRAFT' THEN
   RAISE EXCEPTION 'academy published prerequisite policy is immutable';
 END IF;
 IF TG_OP='DELETE' THEN RETURN OLD; END IF;
 SELECT v.state,v.course_id,c.author_id,p.owner_type,p.owner_id,p.organization_direction_id INTO prior_state,prior_course,prior_author,prior_kind,prior_owner,prior_direction
 FROM academy_course_versions v JOIN academy_courses c ON c.id=v.course_id JOIN products p ON p.id=c.product_id
 WHERE v.id=NEW.prerequisite_version_id;
 IF prior_state IS DISTINCT FROM 'PUBLISHED' OR prior_author IS DISTINCT FROM target_author
 OR prior_course IS NOT DISTINCT FROM target_course OR prior_kind IS DISTINCT FROM target_kind
 OR prior_owner IS DISTINCT FROM target_owner OR prior_direction IS DISTINCT FROM target_direction THEN
   RAISE EXCEPTION 'academy prerequisite must be another published version of the same author';
 END IF;
 IF EXISTS(WITH RECURSIVE reachable(id) AS (
   SELECT NEW.prerequisite_version_id UNION
   SELECT r.prerequisite_version_id FROM academy_prerequisites r JOIN reachable x ON r.version_id=x.id
 ) SELECT 1 FROM reachable WHERE id=target) THEN
   RAISE EXCEPTION 'academy prerequisite cycle';
 END IF;
 RETURN NEW;
END; $$;
CREATE TRIGGER academy_prerequisite_draft_owner
 BEFORE INSERT OR UPDATE OR DELETE ON academy_prerequisites
 FOR EACH ROW EXECUTE FUNCTION academy_prerequisite_draft_guard();
