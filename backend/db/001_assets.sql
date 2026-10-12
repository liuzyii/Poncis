SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.assets (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint,
    team_id bigint,
    user_id bigint,
    purpose text NOT NULL,
    name text NOT NULL,
    display_name text NOT NULL,
    oss_region text NOT NULL,
    oss_bucket text NOT NULL,
    oss_key text NOT NULL,
    oss_version_id text,
    size_bytes bigint,
    content_type text,
    width integer,
    height integer,
    checksum text,
    status text NOT NULL,
    access_state text DEFAULT 'open'::text NOT NULL,
    unavailable_reason text,
    retention text DEFAULT 'normal'::text NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    operation_key text,
    CONSTRAINT assets_access_state_check CHECK ((access_state = ANY (ARRAY['open'::text, 'blocked'::text]))),
    CONSTRAINT assets_check CHECK ((num_nonnulls(project_id, team_id, user_id) = 1)),
    CONSTRAINT assets_height_check CHECK ((height > 0)),
    CONSTRAINT assets_name_check CHECK (length(name) BETWEEN 1 AND 255),
    CONSTRAINT assets_display_name_check CHECK (length(display_name) BETWEEN 1 AND 255),
    CONSTRAINT assets_oss_key_check CHECK ((length(oss_key) > 0)),
    CONSTRAINT assets_retention_check CHECK ((retention = ANY (ARRAY['normal'::text, 'protected'::text]))),
    CONSTRAINT assets_size_bytes_check CHECK ((size_bytes >= 0)),
    CONSTRAINT assets_status_check CHECK ((status = ANY (ARRAY['registered'::text, 'pending'::text, 'ready'::text, 'unavailable'::text, 'archived'::text]))),
    CONSTRAINT assets_width_check CHECK ((width > 0))
);

ALTER TABLE ONLY app.assets
    ADD CONSTRAINT assets_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.assets
    ADD CONSTRAINT assets_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX asset_operation_unique ON app.assets USING btree (project_id, operation_key) WHERE (operation_key IS NOT NULL);

;
