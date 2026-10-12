SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.project_sets (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    team_id bigint NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    source_language text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    target_language text NOT NULL,
    CONSTRAINT project_sets_name_check CHECK (((length(name) >= 1) AND (length(name) <= 200))),
    CONSTRAINT project_sets_version_check CHECK ((version > 0)),
    CONSTRAINT set_language_pair CHECK ((lower(source_language) <> lower(target_language)))
);

ALTER TABLE ONLY app.project_sets
    ADD CONSTRAINT project_sets_id_team_id_key UNIQUE (id, team_id);

ALTER TABLE ONLY app.project_sets
    ADD CONSTRAINT project_sets_pkey PRIMARY KEY (id);

CREATE TRIGGER series_auto_terms AFTER INSERT ON app.project_sets FOR EACH ROW EXECUTE FUNCTION app.create_hosted_terms();

CREATE TRIGGER work_identity BEFORE UPDATE ON app.project_sets FOR EACH ROW EXECUTE FUNCTION app.protect_work_identity();

CREATE CONSTRAINT TRIGGER work_required_base AFTER INSERT ON app.project_sets DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.require_hosted_term_base();

;
