SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.asset (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    purpose text NOT NULL,
    name text NOT NULL,
    path text NOT NULL,
    size_bytes bigint,
    content_type text,
    checksum text,
    status text NOT NULL,
    access_state text DEFAULT 'open'::text NOT NULL,
    operation_key text,
    CONSTRAINT asset_access_state_check CHECK ((access_state = ANY (ARRAY['open'::text, 'blocked'::text]))),
    CONSTRAINT asset_name_check CHECK (length(name) BETWEEN 1 AND 255),
    CONSTRAINT asset_path_check CHECK ((length(path) > 0)),
    CONSTRAINT asset_size_bytes_check CHECK ((size_bytes >= 0)),
    CONSTRAINT asset_status_check CHECK ((status = ANY (ARRAY['registered'::text, 'pending'::text, 'ready'::text, 'unavailable'::text, 'archived'::text])))
);

ALTER TABLE ONLY app.asset
    ADD CONSTRAINT asset_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.asset
    ADD CONSTRAINT asset_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX asset_operation_unique ON app.asset USING btree (project_id, operation_key) WHERE (operation_key IS NOT NULL);

;
