SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.translations (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    project_id bigint NOT NULL,
    source_id bigint NOT NULL,
    target_id bigint NOT NULL,
    contributor_id bigint NOT NULL,
    content text DEFAULT ''::text NOT NULL,
    selected boolean DEFAULT false NOT NULL,
    selector_id bigint,
    selected_at timestamp with time zone,
    source_text_version bigint NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    updated_by bigint,
    created_at timestamp with time zone DEFAULT now(),
    updated_at timestamp with time zone DEFAULT now(),
    CONSTRAINT translations_check CHECK (((NOT selected) OR (length(content) > 0))),
    CONSTRAINT translations_source_text_version_check CHECK ((source_text_version > 0)),
    CONSTRAINT translations_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.translations
    ADD CONSTRAINT translations_pkey PRIMARY KEY (id);

ALTER TABLE ONLY app.translations
    ADD CONSTRAINT translations_source_target_key UNIQUE (source_id, target_id);

;
