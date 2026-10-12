SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.sessions (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    token_hash bytea NOT NULL UNIQUE CHECK (octet_length(token_hash) = 32),
    user_id bigint NOT NULL,
    expires_at timestamp with time zone NOT NULL,
    created_at timestamp with time zone DEFAULT now() NOT NULL
);

ALTER TABLE ONLY app.sessions
    ADD CONSTRAINT sessions_pkey PRIMARY KEY (id);

CREATE INDEX sessions_expiry ON app.sessions USING btree (expires_at);

CREATE INDEX sessions_user ON app.sessions USING btree (user_id);

;
