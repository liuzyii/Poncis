SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.project_user_edits (
    user_id bigint NOT NULL,
    project_id bigint NOT NULL,
    last_edited_at timestamp with time zone NOT NULL
);

ALTER TABLE ONLY app.project_user_edits
    ADD CONSTRAINT project_user_edits_pkey PRIMARY KEY (user_id, project_id);

CREATE INDEX project_user_edits_recent ON app.project_user_edits USING btree (user_id, last_edited_at DESC, project_id DESC);

;
