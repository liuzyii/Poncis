SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.roles (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    scope text NOT NULL,
    team_id bigint,
    project_id bigint,
    template_code text,
    name text NOT NULL,
    management_level integer NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT roles_check CHECK ((((scope = 'team'::text) AND (team_id IS NOT NULL) AND (project_id IS NULL)) OR ((scope = 'project'::text) AND (project_id IS NOT NULL) AND (team_id IS NULL)))),
    CONSTRAINT roles_management_level_check CHECK ((management_level >= 0)),
    CONSTRAINT roles_scope_check CHECK ((scope = ANY (ARRAY['team'::text, 'project'::text]))),
    CONSTRAINT roles_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.roles
    ADD CONSTRAINT roles_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.roles
    ADD CONSTRAINT roles_id_team_id_key UNIQUE (id, team_id);

ALTER TABLE ONLY app.roles
    ADD CONSTRAINT roles_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX project_role_templates ON app.roles USING btree (project_id, template_code) WHERE (template_code IS NOT NULL);

CREATE UNIQUE INDEX team_role_templates ON app.roles USING btree (team_id, template_code) WHERE (template_code IS NOT NULL);

;
