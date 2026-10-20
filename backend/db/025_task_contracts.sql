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
 RETURN NEW;
END $$;
CREATE TRIGGER task_identity BEFORE UPDATE ON app.task FOR EACH ROW EXECUTE FUNCTION app.guard_task_identity();

-- A committed task must belong to a work run. Insert without a run is allowed
-- only inside the admission transaction that attaches the run before commit.
CREATE FUNCTION app.check_task_run() RETURNS trigger LANGUAGE plpgsql AS $$
DECLARE
 current_run bigint;
BEGIN
 SELECT run_id INTO current_run FROM app.task WHERE id=NEW.id;
 IF current_run IS NULL THEN
  RAISE EXCEPTION 'task % has no work run', NEW.id USING ERRCODE='23514';
 END IF;
 RETURN NULL;
END $$;
CREATE CONSTRAINT TRIGGER task_run_required AFTER INSERT OR UPDATE OF run_id ON app.task
 DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.check_task_run();
