SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.terms (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    term_base_id bigint NOT NULL,
    source text NOT NULL,
    target text NOT NULL,
    tip text DEFAULT ''::text NOT NULL,
    origin integer DEFAULT 0 NOT NULL,
    last_editor_name text NOT NULL,
    edit_time timestamp with time zone DEFAULT now() NOT NULL,
    version bigint DEFAULT 1 NOT NULL,
    created_at timestamp with time zone DEFAULT clock_timestamp() NOT NULL,
    CONSTRAINT terms_origin_check CHECK ((origin = ANY (ARRAY[0, 1, 2]))),
    CONSTRAINT terms_source_check1 CHECK ((((char_length(source) >= 1) AND (char_length(source) <= 40)) AND (btrim(source) <> ''::text))),
    CONSTRAINT terms_target_check CHECK ((((char_length(target) >= 1) AND (char_length(target) <= 40)) AND (btrim(target) <> ''::text))),
    CONSTRAINT terms_tip_check CHECK ((char_length(tip) <= 140)),
    CONSTRAINT terms_version_check CHECK ((version > 0))
);

ALTER TABLE ONLY app.terms
    ADD CONSTRAINT terms_pkey1 PRIMARY KEY (id);

ALTER TABLE ONLY app.terms
    ADD CONSTRAINT terms_term_base_id_source_key UNIQUE (term_base_id, source);

CREATE INDEX terms_recent ON app.terms USING btree (term_base_id, created_at DESC, id DESC);

CREATE TRIGGER term_origin_immutable BEFORE UPDATE ON app.terms FOR EACH ROW EXECUTE FUNCTION app.protect_term_origin();

;
