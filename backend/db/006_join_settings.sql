SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.join_settings (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    team_id bigint NOT NULL,
    policy text NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT join_settings_policy_check CHECK ((policy = ANY (ARRAY['closed'::text, 'approval'::text]))),
    CONSTRAINT join_settings_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.join_settings
    ADD CONSTRAINT join_settings_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX join_settings_team_host ON app.join_settings USING btree (team_id);

;
