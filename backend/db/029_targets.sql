SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.targets (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    description text DEFAULT ''::text NOT NULL,
    version bigint DEFAULT 1 NOT NULL
);

ALTER TABLE ONLY app.targets
    ADD CONSTRAINT target_one_per_chapter UNIQUE (project_id);

ALTER TABLE ONLY app.targets
    ADD CONSTRAINT targets_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.targets
    ADD CONSTRAINT targets_pkey PRIMARY KEY (id);

;
