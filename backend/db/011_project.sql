SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.project (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    status text DEFAULT 'active'::text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    project_set_id bigint NOT NULL,
    created_at bigint DEFAULT app.now_ms() NOT NULL,
    CONSTRAINT project_name_check CHECK (((length(name) >= 1) AND (length(name) <= 200))),
    CONSTRAINT project_status_check CHECK ((status = ANY (ARRAY['active'::text, 'completed'::text, 'archived'::text]))),
    CONSTRAINT project_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.project
    ADD CONSTRAINT project_pkey PRIMARY KEY (id);

CREATE INDEX project_by_set ON app.project USING btree (project_set_id, id);



;
