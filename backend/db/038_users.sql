SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.users (
    id bigint DEFAULT nextval('app.object_id_seq') NOT NULL CHECK (id > 0),
    name text NOT NULL,
    email text NOT NULL,
    password_hash text NOT NULL,
    password_scheme text DEFAULT 'pbkdf2_sha256'::text NOT NULL,
    needs_reset boolean DEFAULT false NOT NULL,
    disabled boolean DEFAULT false NOT NULL,
    admin boolean DEFAULT false NOT NULL,
    is_placeholder boolean DEFAULT false NOT NULL,
    avatar_asset_id bigint,
    created_at timestamp with time zone DEFAULT now() NOT NULL,
    CONSTRAINT users_check CHECK (((NOT is_placeholder) OR disabled)),
    CONSTRAINT users_password_scheme_check CHECK (password_scheme IN ('pbkdf2_sha256', 'unknown')),
    CONSTRAINT users_unknown_password_check CHECK (password_scheme <> 'unknown' OR needs_reset),
    CONSTRAINT users_name_check CHECK (((length(name) >= 1) AND (length(name) <= 100)))
);

ALTER TABLE ONLY app.users
    ADD CONSTRAINT users_pkey PRIMARY KEY (id);

CREATE UNIQUE INDEX users_email_unique ON app.users USING btree (lower(email));

CREATE TRIGGER users_revoke_sessions AFTER UPDATE OF password_hash, password_scheme, needs_reset, disabled, is_placeholder, admin ON app.users FOR EACH ROW EXECUTE FUNCTION app.revoke_account_sessions();

;
