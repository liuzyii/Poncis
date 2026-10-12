SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.operation_requests (
    project_id bigint NOT NULL,
    user_id bigint NOT NULL,
    kind text NOT NULL,
    request_key text NOT NULL,
    input_hash text NOT NULL,
    result_json jsonb NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY app.operation_requests
    ADD CONSTRAINT operation_requests_pkey PRIMARY KEY (project_id, user_id, kind, request_key);

;
