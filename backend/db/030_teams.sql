SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.teams (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    avatar_asset_id bigint,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT teams_name_check CHECK (((length(name) >= 1) AND (length(name) <= 200))),
    CONSTRAINT teams_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.teams
    ADD CONSTRAINT teams_pkey PRIMARY KEY (id);

;
