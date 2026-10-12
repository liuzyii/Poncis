SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.file_versions (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    file_id bigint NOT NULL,
    project_id bigint NOT NULL,
    version_no integer NOT NULL,
    previous_version_id bigint,
    asset_id bigint,
    source_set_version bigint DEFAULT 1 NOT NULL,
    no_text boolean DEFAULT false NOT NULL,
    created_at timestamp with time zone DEFAULT now(),
    CONSTRAINT file_versions_check CHECK ((previous_version_id IS DISTINCT FROM id)),
    CONSTRAINT file_versions_source_set_version_check CHECK ((source_set_version > 0)),
    CONSTRAINT file_versions_version_no_check CHECK ((version_no > 0))
);

ALTER TABLE ONLY app.file_versions
    ADD CONSTRAINT file_versions_file_id_version_no_key UNIQUE (file_id, version_no);

ALTER TABLE ONLY app.file_versions
    ADD CONSTRAINT file_versions_id_file_id_key UNIQUE (id, file_id);

ALTER TABLE ONLY app.file_versions
    ADD CONSTRAINT file_versions_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.file_versions
    ADD CONSTRAINT file_versions_pkey PRIMARY KEY (id);

;
