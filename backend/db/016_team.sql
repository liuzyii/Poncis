SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.team (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    name text NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    join_policy text NOT NULL DEFAULT 'approval' CHECK (join_policy IN ('closed','approval','open')),
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT team_name_check CHECK (((length(name) >= 1) AND (length(name) <= 200))),
    CONSTRAINT team_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.team
    ADD CONSTRAINT team_pkey PRIMARY KEY (id);

;
