SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.comment (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    source_id bigint NOT NULL,
    content text NOT NULL,
    user_id bigint,
    created_at bigint DEFAULT app.now_ms() NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT comment_content_check CHECK ((length(content) > 0)),
    CONSTRAINT comment_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.comment
    ADD CONSTRAINT comment_pkey PRIMARY KEY (id);

CREATE INDEX comment_source ON app.comment USING btree (source_id, created_at, id);

;
