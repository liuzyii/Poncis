SET search_path = app, public;

SET statement_timeout = 0;

CREATE TABLE app.role_permission (
    role_id bigint NOT NULL,
    permission text NOT NULL,
    CONSTRAINT role_permission_permission_check CHECK ((btrim(permission) <> ''::text))
);

ALTER TABLE ONLY app.role_permission
    ADD CONSTRAINT role_permission_pkey PRIMARY KEY (role_id, permission);

;
