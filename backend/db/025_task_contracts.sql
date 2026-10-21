SET search_path = app, public;

-- Shared task identity and terminal state are immutable. Retries are new rows.
CREATE FUNCTION app.guard_task_identity() RETURNS trigger LANGUAGE plpgsql AS $$
BEGIN
 IF (NEW.id,NEW.queued_at)
  IS DISTINCT FROM (OLD.id,OLD.queued_at) THEN
  RAISE EXCEPTION 'task identity is immutable' USING ERRCODE='23514';
 END IF;
 IF OLD.status IN ('succeeded','failed','cancelled') AND
  (NEW.status,NEW.started_at,NEW.finished_at,NEW.storage_bytes) IS DISTINCT FROM
  (OLD.status,OLD.started_at,OLD.finished_at,OLD.storage_bytes) THEN
  RAISE EXCEPTION 'finished task is immutable' USING ERRCODE='23514';
 END IF;
 IF OLD.run_id IS NOT NULL AND
  (NEW.run_id,NEW.ordinal,NEW.project_id,NEW.page_id,NEW.display_name) IS DISTINCT FROM
  (OLD.run_id,OLD.ordinal,OLD.project_id,OLD.page_id,OLD.display_name) THEN
  RAISE EXCEPTION 'task target is immutable' USING ERRCODE='23514';
 END IF;
 RETURN NEW;
END $$;
CREATE TRIGGER task_identity BEFORE UPDATE ON app.task FOR EACH ROW EXECUTE FUNCTION app.guard_task_identity();

-- Target fields may be filled during admission, but no incomplete task can commit.
CREATE FUNCTION app.check_task_run() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 current_task app.task%ROWTYPE;
BEGIN
 SELECT * INTO current_task FROM app.task WHERE id=NEW.id;
 IF FOUND AND (current_task.run_id IS NULL OR current_task.ordinal IS NULL OR current_task.project_id IS NULL) THEN
  RAISE EXCEPTION 'task % has no complete target', NEW.id USING ERRCODE='23514';
 END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER task_run_required AFTER INSERT OR UPDATE OF run_id,ordinal,project_id ON app.task
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.check_task_run();
