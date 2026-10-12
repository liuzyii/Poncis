SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.sources (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    file_version_id bigint NOT NULL,
    project_id bigint NOT NULL,
    order_key bigint DEFAULT 0 NOT NULL,
    content text DEFAULT ''::text NOT NULL,
    x double precision,
    y double precision,
    position_type text,
    line_break_after boolean,
    requirement text DEFAULT 'required'::text NOT NULL,
    archived boolean DEFAULT false NOT NULL,
    text_version bigint DEFAULT 1 NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT sources_check CHECK (((x IS NULL) = (y IS NULL))),
    CONSTRAINT sources_position_type_check CHECK ((position_type = ANY (ARRAY['inside'::text, 'outside'::text]))),
    CONSTRAINT sources_requirement_check CHECK ((requirement = ANY (ARRAY['required'::text, 'separator'::text, 'ignored'::text]))),
    CONSTRAINT sources_text_version_check CHECK ((text_version > 0)),
    CONSTRAINT sources_version_check CHECK ((version > 0)),
    CONSTRAINT sources_x_check CHECK (((x IS NULL) OR ((x >= (0)::double precision) AND (x <= (1)::double precision)))),
    CONSTRAINT sources_y_check CHECK (((y IS NULL) OR ((y >= (0)::double precision) AND (y <= (1)::double precision))))
);

ALTER TABLE ONLY app.sources
    ADD CONSTRAINT sources_id_project_id_key UNIQUE (id, project_id);

ALTER TABLE ONLY app.sources
    ADD CONSTRAINT sources_pkey PRIMARY KEY (id);

CREATE INDEX sources_order ON app.sources USING btree (file_version_id, order_key, id) WHERE (NOT archived);

;
