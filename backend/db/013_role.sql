SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.role (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    team_id bigint,
    project_id bigint,
    template_code text,
    name text NOT NULL,
    management_level integer NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT role_owner_check CHECK (num_nonnulls(team_id, project_id) = 1),
    CONSTRAINT role_management_level_check CHECK ((management_level >= 0)),
    CONSTRAINT role_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.role
    ADD CONSTRAINT role_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.role
    ADD CONSTRAINT role_id_team_id_key UNIQUE (id, team_id);

ALTER TABLE ONLY app.role
    ADD CONSTRAINT role_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX project_role_templates ON app.role USING btree (project_id, template_code) WHERE (template_code IS NOT NULL);

CREATE UNIQUE INDEX team_role_templates ON app.role USING btree (team_id, template_code) WHERE (template_code IS NOT NULL);

;
