SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.project_set (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    team_id bigint NOT NULL,
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    source_language text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    target_language text NOT NULL,
    CONSTRAINT project_set_name_check CHECK (((length(name) >= 1) AND (length(name) <= 200))),
    CONSTRAINT project_set_version_check CHECK ((version > 0)),
    CONSTRAINT set_language_pair CHECK ((lower(source_language) <> lower(target_language)))
);

ALTER TABLE ONLY app.project_set
    ADD CONSTRAINT project_set_id_team_id_key UNIQUE (id, team_id);

ALTER TABLE ONLY app.project_set
    ADD CONSTRAINT project_set_pkey PRIMARY KEY (id);



CREATE CONSTRAINT TRIGGER work_required_base AFTER INSERT ON app.project_set DEFERRABLE INITIALLY DEFERRED FOR EACH ROW EXECUTE FUNCTION app.require_hosted_term_base();

;
