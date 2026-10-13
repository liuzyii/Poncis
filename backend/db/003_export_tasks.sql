SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.export_tasks (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    target_id bigint NOT NULL,
    scope_file_id bigint,
    mode text NOT NULL,
    format text NOT NULL,
    input_snapshot_json jsonb NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    artifact_asset_id bigint,
    created_by bigint NOT NULL,
    error text,
    request_key text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT export_tasks_format_check CHECK ((format = ANY (ARRAY['labelplus'::text, 'zip'::text]))),
    CONSTRAINT export_tasks_mode_check CHECK ((mode = ANY (ARRAY['draft'::text, 'selected_only'::text]))),
    CONSTRAINT export_tasks_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text])))
);

ALTER TABLE ONLY app.export_tasks
    ADD CONSTRAINT export_tasks_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app.export_tasks
    ADD CONSTRAINT export_tasks_project_id_created_by_request_key_key UNIQUE (project_id, created_by, request_key);

-- Waiting and running work share one slot per project and output format.
CREATE UNIQUE INDEX export_tasks_active_format ON app.export_tasks (project_id, format)
    WHERE status IN ('queued', 'running');

;
