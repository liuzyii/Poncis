SET search_path = app, public;

CREATE TABLE app.term_history (
    id bigint DEFAULT nextval('app.object_id_seq') PRIMARY KEY CHECK (id > 0),
    term_id bigint NOT NULL REFERENCES app.terms(id) ON DELETE CASCADE,
    source text NOT NULL,
    target text NOT NULL,
    tip text NOT NULL,
    editor_name text NOT NULL,
    term_version bigint NOT NULL CHECK (term_version > 0),
    recorded_at timestamptz DEFAULT now() NOT NULL
);

CREATE INDEX term_history_order ON app.term_history (term_id, id DESC);
