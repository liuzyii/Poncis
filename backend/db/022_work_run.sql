SET search_path = app, public;

-- A work run is the durable business operation. It owns execution tasks but
-- carries no execution status, terminal, result or asset.
CREATE TABLE app.work_run (
 id bigint DEFAULT nextval('app.object_id_seq') PRIMARY KEY CHECK (id > 0),
 kind text NOT NULL CHECK (kind IN ('analysis','prefill','export','terms')),
 scope text NOT NULL CHECK (scope IN ('page','project','project_set')),
 project_set_id bigint NOT NULL,
 project_id bigint,
 page_id bigint,
 initiated_by bigint NOT NULL,
 retry_count integer NOT NULL DEFAULT 0 CHECK (retry_count >= 0),
 cancelled boolean NOT NULL DEFAULT false,
 created_at bigint NOT NULL DEFAULT app.now_ms(),
 CHECK (project_set_id > 0),
 CHECK (initiated_by > 0),
 CHECK (page_id IS NULL OR (project_id IS NOT NULL AND page_id > 0)),
 CHECK (
  (kind = 'terms' AND ((scope = 'project_set' AND project_id IS NULL AND page_id IS NULL) OR
      (scope = 'project' AND project_id IS NOT NULL AND page_id IS NULL)))
  OR (kind IN ('analysis','prefill') AND scope IN ('page','project') AND project_id IS NOT NULL AND
      ((scope = 'page' AND page_id IS NOT NULL) OR (scope = 'project' AND page_id IS NULL)))
  OR (kind = 'export' AND scope IN ('page','project') AND project_id IS NOT NULL AND
      ((scope = 'page' AND page_id IS NOT NULL) OR (scope = 'project' AND page_id IS NULL)))
 )
);
CREATE INDEX work_run_set_recent ON app.work_run(project_set_id,id DESC);
CREATE INDEX work_run_project_recent ON app.work_run(project_id,id DESC) WHERE project_id IS NOT NULL;
CREATE INDEX work_run_page_recent ON app.work_run(page_id,id DESC) WHERE page_id IS NOT NULL;
CREATE INDEX work_run_actor_recent ON app.work_run(initiated_by,id DESC);

-- Only exports have durable options and an artifact binding.
CREATE TABLE app.export_run (
 run_id bigint PRIMARY KEY REFERENCES app.work_run(id) ON DELETE CASCADE,
 mode text NOT NULL CHECK (mode IN ('draft','proofread_only')),
 format text NOT NULL CHECK (format IN ('labelplus','zip')),
 output_path text NOT NULL CHECK (length(output_path) > 0),
 artifact_asset_id bigint
);
