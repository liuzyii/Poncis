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

-- analysis and export are the only workflows with a detail row. prefill and
-- terms are fully described by work_run.kind, so an empty detail set is valid.
CREATE FUNCTION app.check_work_run_detail() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE v_run_id bigint; m app.work_run%ROWTYPE; analysis_count integer; export_count integer;
BEGIN
 IF TG_TABLE_NAME='work_run' THEN v_run_id:=NEW.id; ELSE v_run_id:=COALESCE(NEW.run_id,OLD.run_id); END IF;
 SELECT * INTO m FROM app.work_run WHERE id=v_run_id;
 IF NOT FOUND THEN RETURN NULL; END IF;
 SELECT count(*) INTO analysis_count FROM app.analysis_run a WHERE a.run_id=v_run_id;
 SELECT count(*) INTO export_count FROM app.export_run e WHERE e.run_id=v_run_id;
 IF m.kind='analysis' AND (analysis_count<>1 OR export_count<>0) THEN
  RAISE EXCEPTION 'analysis run requires exactly one analysis detail' USING ERRCODE='23514';
 ELSIF m.kind='export' AND (analysis_count<>0 OR export_count<>1) THEN
  RAISE EXCEPTION 'export run requires exactly one export detail' USING ERRCODE='23514';
 ELSIF m.kind IN ('prefill','terms') AND (analysis_count<>0 OR export_count<>0) THEN
  RAISE EXCEPTION 'prefill and terms runs have no detail row' USING ERRCODE='23514';
 END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER work_run_detail_check AFTER INSERT ON app.work_run DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.check_work_run_detail();
CREATE CONSTRAINT TRIGGER analysis_run_detail_check AFTER INSERT OR DELETE ON app.analysis_run DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.check_work_run_detail();
CREATE CONSTRAINT TRIGGER export_run_detail_check AFTER INSERT OR DELETE ON app.export_run DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.check_work_run_detail();
