SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.comments (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    source_id bigint NOT NULL,
    project_id bigint NOT NULL,
    target_id bigint,
    content text NOT NULL,
    user_id bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    updated_at timestamp with time zone DEFAULT now() NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    CONSTRAINT comments_content_check CHECK ((length(content) > 0)),
    CONSTRAINT comments_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.comments
    ADD CONSTRAINT comments_pkey PRIMARY KEY (id);

CREATE INDEX comments_source ON app.comments USING btree (source_id, created_at, id);

;
