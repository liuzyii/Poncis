SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.analysis_tasks (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    file_id bigint NOT NULL,
    file_version_id bigint NOT NULL,
    initiated_by bigint NOT NULL,
    arguments jsonb NOT NULL,
    input_json jsonb NOT NULL,
    result_json jsonb,
    applied_items jsonb DEFAULT '{}'::jsonb NOT NULL,
    model_request_metadata jsonb,
    status text DEFAULT 'queued'::text NOT NULL,
    filled_count integer DEFAULT 0 NOT NULL,
    skipped_count integer DEFAULT 0 NOT NULL,
    error text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT analysis_tasks_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'awaiting_save'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text])))
);

ALTER TABLE ONLY app.analysis_tasks
    ADD CONSTRAINT analysis_tasks_pkey PRIMARY KEY (id);

CREATE INDEX analysis_tasks_project ON app.analysis_tasks USING btree (project_id, id);

;
