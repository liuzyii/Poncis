SET search_path = app, public;

-- Each row is one saved text. The current value is the newest saved record.
CREATE TABLE app.translation (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    source_id bigint NOT NULL REFERENCES app.source(id) ON DELETE CASCADE,
    content text DEFAULT ''::text NOT NULL CHECK (length(content)<=1000),
    created_by bigint,
    creator_name text NOT NULL DEFAULT '',
    created_at bigint DEFAULT app.now_ms()
);

ALTER TABLE ONLY app.translation
    ADD CONSTRAINT translation_pkey PRIMARY KEY (id);

CREATE INDEX translation_source_recent ON app.translation(source_id, id DESC);

;
