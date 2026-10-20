SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.usr (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    name text NOT NULL,
    email text NOT NULL,
    password_hash text NOT NULL,
    password_scheme text DEFAULT 'pbkdf2_sha256'::text NOT NULL,
    needs_reset boolean DEFAULT false NOT NULL,
    disabled boolean DEFAULT false NOT NULL,
    admin boolean DEFAULT false NOT NULL,
    is_placeholder boolean DEFAULT false NOT NULL,
    CONSTRAINT user_check CHECK (((NOT is_placeholder) OR disabled)),
    CONSTRAINT user_password_scheme_check CHECK (password_scheme IN ('pbkdf2_sha256', 'unknown')),
    CONSTRAINT user_unknown_password_check CHECK (password_scheme <> 'unknown' OR needs_reset),
    CONSTRAINT user_name_check CHECK (((length(name) >= 1) AND (length(name) <= 100)))
);

ALTER TABLE ONLY app.usr
    ADD CONSTRAINT user_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX usr_email_unique ON app.usr USING btree (lower(email));

;
