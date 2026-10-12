SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.prefill_tasks (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    file_version_id bigint NOT NULL,
    target_id bigint NOT NULL,
    initiated_by bigint NOT NULL,
    status text DEFAULT 'queued'::text NOT NULL,
    input_json jsonb NOT NULL,
    result_json jsonb,
    applied_items jsonb DEFAULT '{}'::jsonb NOT NULL,
    filled_count integer DEFAULT 0 NOT NULL,
    skipped_count integer DEFAULT 0 NOT NULL,
    request_key text NOT NULL,
    attempt integer DEFAULT 0 NOT NULL,
    model_request_metadata jsonb,
    error text,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT prefill_tasks_status_check CHECK ((status = ANY (ARRAY['queued'::text, 'running'::text, 'awaiting_save'::text, 'succeeded'::text, 'failed'::text, 'cancelled'::text])))
);

ALTER TABLE ONLY app.prefill_tasks
    ADD CONSTRAINT prefill_tasks_pkey PRIMARY KEY (id);
-- One request can create one task per page and target. The chapter-wide operation receipt
-- owns replay; task uniqueness must not forbid its second page.

ALTER TABLE ONLY app.prefill_tasks
    ADD CONSTRAINT prefill_tasks_page_request_key UNIQUE (project_id, file_version_id, target_id, initiated_by, request_key);

;
