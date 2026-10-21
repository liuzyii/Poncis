SET search_path = app, public;

-- A work run is immutable identity plus one optional workflow detail. Its
-- execution state lives on task rows; changing scope or kind would reinterpret
-- already-created tasks, so those columns are immutable.
CREATE FUNCTION app.guard_work_run_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF (NEW.id,NEW.kind,NEW.scope,NEW.project_set_id,NEW.project_id,NEW.page_id,NEW.initiated_by)
  IS DISTINCT FROM (OLD.id,OLD.kind,OLD.scope,OLD.project_set_id,OLD.project_id,OLD.page_id,OLD.initiated_by) THEN
  RAISE EXCEPTION 'work run identity is immutable' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER work_run_identity BEFORE UPDATE ON app.work_run FOR EACH ROW EXECUTE FUNCTION app.guard_work_run_identity();

-- Export options exist exactly for export groups.
CREATE FUNCTION app.check_work_run_detail() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE v_run_id bigint; m app.work_run%ROWTYPE; export_count integer;
BEGIN
 IF TG_TABLE_NAME='work_run' THEN v_run_id:=NEW.id; ELSE v_run_id:=COALESCE(NEW.run_id,OLD.run_id); END IF;
 SELECT * INTO m FROM app.work_run WHERE id=v_run_id;
 IF NOT FOUND THEN RETURN NULL; END IF;
 SELECT count(*) INTO export_count FROM app.export_run e WHERE e.run_id=v_run_id;
 IF export_count <> (CASE WHEN m.kind='export' THEN 1 ELSE 0 END) THEN
  RAISE EXCEPTION 'only export groups require export options' USING ERRCODE='23514';
 END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER work_run_detail_check AFTER INSERT ON app.work_run DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.check_work_run_detail();
CREATE CONSTRAINT TRIGGER export_run_detail_check AFTER INSERT OR DELETE ON app.export_run DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.check_work_run_detail();
