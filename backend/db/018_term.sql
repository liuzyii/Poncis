SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.term (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    term_base_id bigint NOT NULL,
    source text NOT NULL,
    target text NOT NULL,
    tip text DEFAULT ''::text NOT NULL,
    type integer NOT NULL DEFAULT 999 CHECK (type IN (1,2,3,4,5,6,999)),
    source_project_name text DEFAULT '' NOT NULL,
    created_by bigint,
    creator_name text NOT NULL DEFAULT '',
    created_at bigint DEFAULT app.now_ms() NOT NULL,
    CONSTRAINT term_source_check1 CHECK ((((char_length(source) >= 1) AND (char_length(source) <= 40)) AND (btrim(source) <> ''::text))),
    CONSTRAINT term_target_check CHECK (char_length(target) <= 40 AND (target = '' OR btrim(target) <> '')),
    CONSTRAINT term_tip_check CHECK ((char_length(tip) <= 140))
);

ALTER TABLE ONLY app.term
    ADD CONSTRAINT term_pkey1 PRIMARY KEY (id);

CREATE INDEX term_source_recent ON app.term(term_base_id, source, id DESC);
CREATE INDEX term_recent ON app.term(term_base_id, id DESC);

;
