SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.project_tags (
    project_id bigint NOT NULL,
    tag text NOT NULL,
    CONSTRAINT project_tags_tag_check CHECK ((btrim(tag) <> ''::text))
);

ALTER TABLE ONLY app.project_tags
    ADD CONSTRAINT project_tags_pkey PRIMARY KEY (project_id, tag);

;
