SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.projects (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    source_title text,
    target_title text,
    status text DEFAULT 'active'::text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    project_set_id bigint NOT NULL,
    term_extract_token text,
    term_extract_started_at timestamp with time zone,
    last_term_extract_hash text DEFAULT ''::text NOT NULL,
    last_term_extract_result jsonb,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT projects_name_check CHECK (((length(name) >= 1) AND (length(name) <= 200))),
    CONSTRAINT projects_status_check CHECK ((status = ANY (ARRAY['active'::text, 'completed'::text, 'archived'::text]))),
    CONSTRAINT projects_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.projects
    ADD CONSTRAINT projects_pkey PRIMARY KEY (id);

CREATE INDEX projects_set ON app.projects USING btree (project_set_id, id);

CREATE TRIGGER chapter_auto_terms AFTER INSERT ON app.projects FOR EACH ROW EXECUTE FUNCTION app.create_hosted_terms();

CREATE TRIGGER project_host BEFORE UPDATE ON app.projects FOR EACH ROW EXECUTE FUNCTION app.protect_work_identity();

;
