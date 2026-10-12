SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.source_history (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    source_id bigint NOT NULL,
    content text NOT NULL,
    x double precision,
    y double precision,
    position_type text,
    line_break_after boolean,
    source_version bigint,
    editor_name text NOT NULL,
    occurred_at timestamp with time zone,
    recorded_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY app.source_history
    ADD CONSTRAINT source_history_pkey PRIMARY KEY (id);

CREATE INDEX source_history_order ON app.source_history (source_id, id DESC);

;
