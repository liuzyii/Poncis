SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.project_user_edit (
    user_id bigint NOT NULL,
    project_id bigint NOT NULL,
    last_edited_at bigint NOT NULL
);

ALTER TABLE ONLY app.project_user_edit
    ADD CONSTRAINT project_user_edit_pkey PRIMARY KEY (user_id, project_id);

CREATE INDEX project_user_edit_recent ON app.project_user_edit USING btree (user_id, last_edited_at DESC, project_id DESC);

;
