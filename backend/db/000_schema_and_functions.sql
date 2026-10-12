-- The environment bootstrap owns the schema and the extensions; this set owns the
-- tables, their functions and their foreign keys. Files are applied in name order.
SET search_path = app, public;
CREATE SEQUENCE app.object_id_seq AS bigint START WITH 1;
CREATE OR REPLACE FUNCTION app.validate_file_tree()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
DECLARE parent_kind text; cycle_found boolean;
BEGIN
 IF NEW.parent_id IS NOT NULL THEN
  PERFORM 1 FROM projects WHERE id=NEW.project_id FOR UPDATE;
  SELECT kind INTO parent_kind FROM files WHERE id=NEW.parent_id AND project_id=NEW.project_id;
  IF parent_kind IS DISTINCT FROM 'folder' THEN RAISE EXCEPTION 'parent must be a folder' USING ERRCODE='23514'; END IF;
  WITH RECURSIVE ancestors AS (SELECT id,parent_id FROM files WHERE id=NEW.parent_id UNION SELECT f.id,f.parent_id FROM files f JOIN ancestors a ON f.id=a.parent_id)
  SELECT EXISTS(SELECT 1 FROM ancestors WHERE id=NEW.id) INTO cycle_found;
  IF cycle_found THEN RAISE EXCEPTION 'directory cycle' USING ERRCODE='23514'; END IF;
 END IF;
 RETURN NEW;
END $function$
;
CREATE OR REPLACE FUNCTION app.revoke_account_sessions()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
BEGIN
 IF NEW.password_hash IS DISTINCT FROM OLD.password_hash
 OR NEW.password_scheme IS DISTINCT FROM OLD.password_scheme
 OR NEW.needs_reset IS DISTINCT FROM OLD.needs_reset
 OR NEW.disabled IS DISTINCT FROM OLD.disabled
 OR NEW.is_placeholder IS DISTINCT FROM OLD.is_placeholder
 OR NEW.admin IS DISTINCT FROM OLD.admin THEN
  DELETE FROM sessions WHERE user_id=NEW.id;
 END IF;
 RETURN NEW;
END;
$function$
;
CREATE OR REPLACE FUNCTION app.protect_term_origin()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$ BEGIN
 IF NEW.origin<>OLD.origin OR NEW.created_at<>OLD.created_at THEN
  RAISE EXCEPTION 'Term origin and creation time are immutable' USING ERRCODE='23514';
 END IF; RETURN NEW;
END $function$
;
CREATE OR REPLACE FUNCTION app.protect_term_host()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$ BEGIN
 IF NEW.project_set_id IS DISTINCT FROM OLD.project_set_id THEN
  RAISE EXCEPTION 'Term base host is immutable' USING ERRCODE='23514';
 END IF; RETURN NEW;
END $function$
;
CREATE OR REPLACE FUNCTION app.create_hosted_terms()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$ BEGIN
 IF TG_TABLE_NAME='project_sets' THEN
  INSERT INTO term_bases(id,project_set_id) VALUES(nextval('app.object_id_seq'),NEW.id);
 ELSE
  INSERT INTO targets(id,project_id) VALUES(nextval('app.object_id_seq'),NEW.id);
 END IF; RETURN NEW;
END $function$
;
CREATE OR REPLACE FUNCTION app.require_hosted_term_base()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
DECLARE work_id bigint;
BEGIN
 IF TG_TABLE_NAME='project_sets' THEN work_id=NEW.id;
 ELSE work_id=OLD.project_set_id;
 END IF;
 IF work_id IS NOT NULL AND EXISTS(SELECT 1 FROM project_sets WHERE id=work_id)
    AND NOT EXISTS(SELECT 1 FROM term_bases WHERE project_set_id=work_id) THEN
  RAISE EXCEPTION 'A work requires exactly one term base' USING ERRCODE='23514';
 END IF;
 RETURN NULL;
END $function$
;
CREATE OR REPLACE FUNCTION app.protect_work_identity()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$ BEGIN
 IF TG_TABLE_NAME='projects' THEN
  IF NEW.project_set_id<>OLD.project_set_id THEN RAISE EXCEPTION 'Chapter host is immutable' USING ERRCODE='23514'; END IF;
  IF NEW.created_at IS DISTINCT FROM OLD.created_at THEN RAISE EXCEPTION 'Project creation time is immutable' USING ERRCODE='23514'; END IF;
 ELSE
  IF NEW.team_id<>OLD.team_id THEN RAISE EXCEPTION 'Work team is immutable' USING ERRCODE='23514'; END IF;
  IF (NEW.source_language<>OLD.source_language OR NEW.target_language<>OLD.target_language)
     AND (EXISTS(SELECT 1 FROM projects WHERE project_set_id=OLD.id) OR EXISTS(SELECT 1 FROM terms t JOIN term_bases b ON b.id=t.term_base_id WHERE b.project_set_id=OLD.id)) THEN
   RAISE EXCEPTION 'A populated work language pair is immutable' USING ERRCODE='23514';
  END IF;
 END IF; RETURN NEW;
END $function$
;
CREATE OR REPLACE FUNCTION app.record_project_user_edit()
 RETURNS trigger
 LANGUAGE plpgsql
AS $function$
DECLARE editor bigint;
BEGIN
 IF NEW.kind NOT IN ('project','file','source','translation','comment','target') THEN RETURN NEW; END IF;
 editor := NULLIF(current_setting('app.edit_actor_id',true),'')::bigint;
 IF editor IS NULL THEN RETURN NEW; END IF;
 INSERT INTO project_user_edits(user_id,project_id,last_edited_at)
 VALUES(editor,NEW.project_id,clock_timestamp())
 ON CONFLICT(user_id,project_id) DO UPDATE
 SET last_edited_at=GREATEST(project_user_edits.last_edited_at,EXCLUDED.last_edited_at);
 RETURN NEW;
END $function$
;
