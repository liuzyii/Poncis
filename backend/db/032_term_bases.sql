SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.term_bases (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_set_id bigint NOT NULL,
    edit_time timestamp with time zone DEFAULT now() NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT term_bases_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.term_bases
    ADD CONSTRAINT term_bases_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app.term_bases
    ADD CONSTRAINT term_bases_project_set_key UNIQUE (project_set_id);

CREATE CONSTRAINT TRIGGER preserve_hosted_base AFTER DELETE ON app.term_bases DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.require_hosted_term_base();

CREATE TRIGGER term_base_host BEFORE UPDATE ON app.term_bases FOR EACH ROW EXECUTE FUNCTION app.protect_term_host();

;
