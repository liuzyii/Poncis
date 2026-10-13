SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.files (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    parent_id bigint,
    name text NOT NULL,
    display_name text NOT NULL,
    kind text NOT NULL,
    order_key bigint DEFAULT 0 NOT NULL,
    active_version_id bigint,
    archived boolean DEFAULT false NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT files_check CHECK ((parent_id IS DISTINCT FROM id)),
    CONSTRAINT files_check1 CHECK (((kind <> 'folder'::text) OR (active_version_id IS NULL))),
    CONSTRAINT files_kind_check CHECK ((kind = ANY (ARRAY['folder'::text, 'image'::text, 'text'::text, 'attachment'::text]))),
    CONSTRAINT files_name_check CHECK (((length(name) >= 1) AND (length(name) <= 255))),
    CONSTRAINT files_display_name_check CHECK (length(display_name) BETWEEN 1 AND 255),
    CONSTRAINT files_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.files
    ADD CONSTRAINT files_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.files
    ADD CONSTRAINT files_pkey PRIMARY KEY (id);

CREATE INDEX files_tree ON app.files USING btree (project_id, parent_id, order_key, id);

-- Physical filenames identify live documents across the whole project, including folders.
-- Historical assets and editable display names do not participate in this identity.
CREATE UNIQUE INDEX files_live_name ON app.files (project_id, name)
    WHERE NOT archived AND kind <> 'folder';

CREATE TRIGGER files_tree_check BEFORE INSERT OR UPDATE OF parent_id ON app.files FOR EACH ROW EXECUTE FUNCTION app.validate_file_tree();

;
