SET search_path = app, public;

CREATE TABLE app.proof (
 id bigint DEFAULT nextval('app.object_id_seq') PRIMARY KEY CHECK (id > 0),
 source_id bigint NOT NULL REFERENCES app.source(id) ON DELETE CASCADE,
 content text NOT NULL DEFAULT '' CHECK (length(content) <= 1000),
 created_by bigint REFERENCES app.usr(id),
 creator_name text NOT NULL DEFAULT '',
 created_at bigint DEFAULT app.now_ms()
);
CREATE INDEX proof_source_recent ON app.proof(source_id, id DESC);
