SET search_path = app, public;

CREATE TABLE app.task (
 id bigint DEFAULT nextval('app.object_id_seq') PRIMARY KEY CHECK (id > 0),
 status text NOT NULL DEFAULT 'queued' CHECK (status IN ('queued','running','succeeded','failed','cancelled')),
 storage_bytes bigint NOT NULL DEFAULT 0 CHECK (storage_bytes >= 0),
 queued_at bigint NOT NULL DEFAULT app.now_ms(),
 started_at bigint,
 finished_at bigint,
 run_id bigint NOT NULL,
 ordinal integer NOT NULL CHECK (ordinal >= 0),
 project_id bigint NOT NULL CHECK (project_id > 0),
 page_id bigint CHECK (page_id > 0),
 display_name text NOT NULL DEFAULT '',
 skip_reason text,
 UNIQUE(run_id, ordinal),
 CHECK (started_at IS NULL OR started_at >= queued_at),
 CHECK (finished_at IS NULL OR finished_at >= COALESCE(started_at,queued_at)),
 CHECK ((status IN ('queued','running') AND finished_at IS NULL) OR (status IN ('succeeded','failed','cancelled') AND finished_at IS NOT NULL))
);
CREATE INDEX task_active ON app.task(status,id) WHERE status IN ('queued','running');
CREATE INDEX task_run_status ON app.task(run_id,status,id);
