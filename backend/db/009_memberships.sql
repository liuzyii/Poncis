SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.memberships (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    user_id bigint NOT NULL,
    team_id bigint,
    project_id bigint,
    role_id bigint NOT NULL,
    active boolean DEFAULT true NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT memberships_check CHECK ((num_nonnulls(team_id, project_id) = 1)),
    CONSTRAINT memberships_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.memberships
    ADD CONSTRAINT memberships_pkey PRIMARY KEY (id);

CREATE INDEX memberships_user ON app.memberships USING btree (user_id);

CREATE UNIQUE INDEX project_members ON app.memberships USING btree (project_id, user_id) WHERE (project_id IS NOT NULL);

CREATE UNIQUE INDEX team_members ON app.memberships USING btree (team_id, user_id) WHERE (team_id IS NOT NULL);

;
