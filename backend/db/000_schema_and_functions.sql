-- The environment bootstrap owns the schema and the extensions; this set owns the
-- tables, their functions and their foreign keys. Files are applied in name order.
SET search_path = app, public;
CREATE SEQUENCE app.object_id_seq AS bigint START WITH 1;
CREATE FUNCTION app.now_ms() RETURNS bigint LANGUAGE sql VOLATILE AS $$
 SELECT floor(extract(epoch FROM clock_timestamp()) * 1000)::bigint
$$;
CREATE OR REPLACE FUNCTION app.protect_term_host()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$ BEGIN
 IF NEW.project_set_id IS DISTINCT FROM OLD.project_set_id THEN
  RAISE EXCEPTION 'Term base host is immutable' USING ERRCODE='23514';
 END IF; RETURN NEW;
END $function$
;
CREATE OR REPLACE FUNCTION app.require_hosted_term_base()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
DECLARE work_id bigint;
BEGIN
 IF TG_TABLE_NAME='project_set' THEN work_id=NEW.id;
 ELSE work_id=OLD.project_set_id;
 END IF;
 IF work_id IS NOT NULL AND EXISTS(SELECT 1 FROM project_set WHERE id=work_id)
    AND NOT EXISTS(SELECT 1 FROM term_base WHERE project_set_id=work_id) THEN
  RAISE EXCEPTION 'A work requires exactly one term base' USING ERRCODE='23514';
 END IF;
 RETURN NULL;
END $function$
;
