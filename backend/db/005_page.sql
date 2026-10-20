SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.page (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    name text NOT NULL,
    display_name text NOT NULL,
    kind text NOT NULL,
    order_key bigint DEFAULT 0 NOT NULL,
    asset_id bigint,
    CONSTRAINT page_kind_check CHECK ((kind = ANY (ARRAY['image'::text, 'text'::text]))),
    CONSTRAINT page_name_check CHECK (((length(name) >= 1) AND (length(name) <= 255))),
    CONSTRAINT page_display_name_check CHECK (length(display_name) BETWEEN 1 AND 255)
);

ALTER TABLE ONLY app.page
    ADD CONSTRAINT page_pkey PRIMARY KEY (id);

CREATE INDEX page_order ON app.page (project_id, order_key, id);

-- Real filenames are unique within a project; display names remain editable.
CREATE UNIQUE INDEX page_live_name ON app.page (project_id, name);
