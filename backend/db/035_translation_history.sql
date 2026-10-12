SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.translation_history (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    translation_id bigint NOT NULL,
    content text NOT NULL,
    selected boolean,
    translation_version bigint,
    editor_name text NOT NULL,
    occurred_at timestamp with time zone,
    recorded_at timestamp with time zone DEFAULT now() NOT NULL,
    task_id bigint
);

ALTER TABLE ONLY app.translation_history
    ADD CONSTRAINT translation_history_pkey PRIMARY KEY (id);

CREATE INDEX translation_history_order ON app.translation_history (translation_id, id DESC);

;
